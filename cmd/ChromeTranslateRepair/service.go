package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

const (
	activeMarkerName = "active.json"
	translationPort  = "443"
)

type activeService struct {
	server  *http.Server
	address string
	ip      string
	bundle  *certificateBundle
	dataDir string

	failureMu    sync.Mutex
	serveFailure error
}

func (s *activeService) setFailure(err error) {
	if s == nil || err == nil {
		return
	}
	s.failureMu.Lock()
	if s.serveFailure == nil {
		s.serveFailure = err
	}
	s.failureMu.Unlock()
}

func (s *activeService) failure() error {
	if s == nil {
		return nil
	}
	s.failureMu.Lock()
	defer s.failureMu.Unlock()
	return s.serveFailure
}

type activeMarker struct {
	IP      string `json:"ip"`
	Address string `json:"address"`
}

type runtimePhase string

const (
	phaseIdle      runtimePhase = "idle"
	phaseRecover   runtimePhase = "recovering"
	phaseEnabling  runtimePhase = "enabling"
	phaseEnabled   runtimePhase = "enabled"
	phaseDisabling runtimePhase = "disabling"
	phaseDisabled  runtimePhase = "disabled"
	phaseFaulted   runtimePhase = "faulted"
	phaseClosed    runtimePhase = "closed"
	phaseExternal  runtimePhase = "external"
	phaseUnknown   runtimePhase = "unknown"
)

type runtimeSnapshot struct {
	Phase      runtimePhase
	Address    string
	IP         string
	Failure    error
	CleanupErr error
	Closing    bool
}

// runtimeController is the single owner of machine-wide translation state.
// UI, headless, SCM, and watchdog recovery all cross this same seam.
type runtimeController struct {
	mu            sync.Mutex
	dataDir       string
	current       *activeService
	phase         runtimePhase
	cleanupErr    error
	closing       atomic.Bool
	recovered     bool
	sessionEnding atomic.Bool
	snapshot      atomic.Pointer[runtimeSnapshot]
	active        atomic.Pointer[activeService]
}

var defaultController *runtimeController

func newRuntimeController(dataDir string) *runtimeController {
	controller := &runtimeController{dataDir: dataDir, phase: phaseIdle}
	controller.publishSnapshotLocked()
	return controller
}

func (c *runtimeController) publishSnapshotLocked() {
	snapshot := runtimeSnapshot{Phase: c.phase, CleanupErr: c.cleanupErr, Closing: c.closing.Load()}
	if active := c.active.Load(); active != nil {
		snapshot.Address = active.address
		snapshot.IP = active.ip
		snapshot.Failure = active.failure()
	}
	c.snapshot.Store(&snapshot)
}

func (c *runtimeController) Snapshot() runtimeSnapshot {
	if snapshot := c.snapshot.Load(); snapshot != nil {
		value := *snapshot
		value.Closing = c.closing.Load()
		if active := c.active.Load(); active != nil {
			value.Failure = active.failure()
		}
		return value
	}
	return runtimeSnapshot{Phase: phaseIdle}
}

func (c *runtimeController) PrepareShutdown() {
	c.sessionEnding.Store(true)
}

func (c *runtimeController) CancelShutdown() {
	if !c.closing.Load() {
		c.sessionEnding.Store(false)
	}
}

func contextError(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}

func (c *runtimeController) lockContext(ctx context.Context) error {
	for {
		if c.mu.TryLock() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func listenTranslation() (net.Listener, string, error) {
	type candidate struct {
		network string
		address string
		ip      string
	}
	candidates := make([]candidate, 0, 3)
	if ownedAliasOnLoopback() {
		candidates = append(candidates, candidate{"tcp4", net.JoinHostPort(localAliasIP, translationPort), localAliasIP})
	}
	candidates = append(candidates,
		candidate{"tcp4", net.JoinHostPort("127.0.233.233", translationPort), "127.0.233.233"},
		candidate{"tcp6", net.JoinHostPort("::1", translationPort), "::1"},
	)
	var failures []error
	for _, candidate := range candidates {
		listener, err := net.Listen(candidate.network, candidate.address)
		if err == nil {
			log.Printf("监听成功：%s（hosts 使用 %s）", candidate.address, candidate.ip)
			return listener, candidate.ip, nil
		}
		log.Printf("监听 %s 失败：%v", candidate.address, err)
		failures = append(failures, fmt.Errorf("%s: %w", candidate.address, err))
	}
	return nil, "", fmt.Errorf("无法监听 443 端口；请关闭独占 443 的程序后重试：%w", errors.Join(failures...))
}

func writeMarker(dataDir string, service *activeService) error {
	data, err := json.Marshal(activeMarker{IP: service.ip, Address: service.address})
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dataDir, activeMarkerName), data, 0600)
}

func (c *runtimeController) Enable(ctx context.Context) (service *activeService, err error) {
	if err := c.lockContext(ctx); err != nil {
		return nil, err
	}
	defer c.mu.Unlock()
	defer c.publishSnapshotLocked()
	if c.closing.Load() {
		return nil, errors.New("程序正在关闭")
	}
	if !c.recovered {
		return nil, errors.New("请先完成启动残留清理再开启翻译")
	}
	if c.current != nil {
		return nil, errors.New("翻译已经开启，请先关闭")
	}
	if c.sessionEnding.Load() {
		return nil, errors.New("系统正在关闭，已取消开启翻译")
	}
	if err := contextError(ctx); err != nil {
		return nil, err
	}

	c.phase = phaseEnabling
	c.publishSnapshotLocked()
	log.Printf("开始开启翻译，数据目录：%s", c.dataDir)
	if err = os.MkdirAll(c.dataDir, 0700); err != nil {
		c.phase = phaseFaulted
		return nil, err
	}

	var (
		bundle               *certificateBundle
		certificateInstalled bool
		server               *http.Server
	)
	success := false
	defer func() {
		if success {
			return
		}
		// Restore hosts first so a partial enable never leaves Chrome pointed
		// at a listener that this rollback is about to close.
		if hostsErr := updateHosts(c.dataDir, false, ""); hostsErr != nil {
			log.Printf("回滚 hosts 失败：%v", hostsErr)
		}
		if server != nil {
			_ = server.Close()
		}
		if certificateInstalled && bundle != nil {
			if removeErr := removeRootCertificate(bundle); removeErr != nil {
				log.Printf("回滚证书信任失败：%v", removeErr)
			}
		}
		removeCertificateFiles(certPaths(c.dataDir))
		if removeErr := removeLocalAlias(); removeErr != nil {
			log.Printf("回滚回环别名失败：%v", removeErr)
		}
		translatedSegments.clear()
		edgeHTTPClient.CloseIdleConnections()
		c.phase = phaseFaulted
		service = nil
	}()
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("开启翻译时内部错误：%v\n%s", recovered, debug.Stack())
			service = nil
			err = fmt.Errorf("开启翻译时内部错误：%v", recovered)
		}
	}()

	if err = ensureWatchdog(c.dataDir, currentDataDirID()); err != nil {
		return nil, fmt.Errorf("无法启动退出清理监控进程，已取消开启：%w", err)
	}
	if _, aliasErr := ensureLocalAlias(); aliasErr != nil {
		log.Printf("警告：无法添加公网空间回环别名 %s，将回退到 127.0.233.233：%v", localAliasIP, aliasErr)
	}
	if err = removeAllAppRootCertificates(); err != nil {
		return nil, err
	}
	bundle, err = PrepareCertificates(c.dataDir)
	if err != nil {
		return nil, err
	}
	if err = installRootCertificate(bundle); err != nil {
		return nil, err
	}
	certificateInstalled = true
	log.Printf("本地证书已加入系统信任（thumbprint=%s）", bundle.Thumbprint())

	listener, ip, err := listenTranslation()
	if err != nil {
		return nil, err
	}
	server = &http.Server{
		Handler:           newHTTPHandler(),
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       45 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          log.Default(),
	}
	tlsListener := tls.NewListener(listener, &tls.Config{
		Certificates: []tls.Certificate{bundle.Leaf},
		MinVersion:   tls.VersionTLS12,
		NextProtos:   []string{"http/1.1"},
	})
	service = &activeService{
		server:  server,
		address: listener.Addr().String(),
		ip:      ip,
		bundle:  bundle,
		dataDir: c.dataDir,
	}
	serveResult := make(chan error, 1)
	go func(active *activeService, srv *http.Server, tlsListener net.Listener) {
		serveErr := srv.Serve(tlsListener)
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			log.Printf("HTTPS 服务退出：%v", serveErr)
			active.setFailure(serveErr)
		}
		serveResult <- serveErr
	}(service, server, tlsListener)

	select {
	case serveErr := <-serveResult:
		if serveErr == nil {
			serveErr = errors.New("HTTPS 服务立即退出")
		} else if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = errors.New("HTTPS 服务意外关闭")
		}
		return nil, fmt.Errorf("启动 HTTPS 服务失败：%w", serveErr)
	case <-time.After(100 * time.Millisecond):
	}
	if serveFailure := service.failure(); serveFailure != nil {
		return nil, fmt.Errorf("启动 HTTPS 服务失败：%w", serveFailure)
	}
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	if c.sessionEnding.Load() {
		return nil, errors.New("系统正在关闭，已取消开启翻译")
	}
	// This check and the hosts write are serialized with Close by c.mu.
	if err = updateHosts(c.dataDir, true, ip); err != nil {
		return nil, err
	}
	log.Printf("hosts 已指向 %s", ip)
	if err = writeMarker(c.dataDir, service); err != nil {
		log.Printf("写入状态标记失败（忽略）：%v", err)
	}
	success = true
	c.current = service
	c.active.Store(service)
	c.phase = phaseEnabled
	c.cleanupErr = nil
	log.Printf("翻译已开启：https://translate.googleapis.com -> %s", service.address)
	return service, nil
}

func (c *runtimeController) disableLocked(ctx context.Context, s *activeService) (disabled bool, err error) {
	if s == nil {
		return false, nil
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("关闭翻译时内部错误：%v\n%s", recovered, debug.Stack())
			err = fmt.Errorf("关闭翻译时内部错误：%v", recovered)
		}
	}()

	c.phase = phaseDisabling
	c.publishSnapshotLocked()
	log.Printf("开始关闭翻译")
	// Restore hosts first. If this fails, keep the HTTPS service and its
	// certificate alive so Chrome does not point at a dead listener.
	if hostsErr := updateHosts(s.dataDir, false, ""); hostsErr != nil {
		c.phase = phaseEnabled
		c.cleanupErr = fmt.Errorf("恢复 hosts 失败，翻译服务保持开启：%w", hostsErr)
		return false, c.cleanupErr
	}
	disabled = true
	if c.current == s {
		c.current = nil
		c.active.Store(nil)
	}

	var errs []error
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if shutdownErr := s.server.Shutdown(shutdownCtx); shutdownErr != nil && !errors.Is(shutdownErr, http.ErrServerClosed) {
		errs = append(errs, fmt.Errorf("停止 HTTPS 服务：%w", shutdownErr))
		_ = s.server.Close()
	}
	if removeErr := removeRootCertificate(s.bundle); removeErr != nil {
		errs = append(errs, removeErr)
	}
	removeCertificateFiles(s.bundle.Paths)
	if removeErr := removeLocalAlias(); removeErr != nil {
		errs = append(errs, fmt.Errorf("移除回环别名：%w", removeErr))
	}
	if removeErr := os.Remove(filepath.Join(s.dataDir, activeMarkerName)); removeErr != nil && !os.IsNotExist(removeErr) {
		log.Printf("移除状态标记失败（忽略）：%v", removeErr)
	}
	translatedSegments.clear()
	edgeHTTPClient.CloseIdleConnections()
	joined := errors.Join(errs...)
	c.cleanupErr = joined
	if joined != nil {
		c.phase = phaseDisabled
		log.Printf("翻译已关闭，但残留清理失败（退出清理监控会重试）：%v", joined)
		return true, joined
	}
	stopWatchdog()
	c.phase = phaseDisabled
	log.Printf("翻译已关闭，hosts 和证书已还原")
	return true, nil
}

func (c *runtimeController) Disable(ctx context.Context) (bool, error) {
	if err := c.lockContext(ctx); err != nil {
		return false, err
	}
	defer c.mu.Unlock()
	defer c.publishSnapshotLocked()
	if err := contextError(ctx); err != nil {
		return false, err
	}
	return c.disableLocked(ctx, c.current)
}

func (c *runtimeController) cleanupLocked(ctx context.Context) error {
	if c.current != nil {
		return errors.New("翻译正在运行，跳过残留清理")
	}
	c.phase = phaseRecover
	c.publishSnapshotLocked()
	var errs []error
	needsCleanup, err := hostsNeedsCleanup(hostsPath())
	if err != nil {
		errs = append(errs, err)
	} else if needsCleanup {
		if err := updateHosts(c.dataDir, false, ""); err != nil {
			errs = append(errs, err)
		}
	}
	if err := removeAllAppRootCertificates(); err != nil {
		errs = append(errs, err)
	}
	removeCertificateFiles(certPaths(c.dataDir))
	if err := removeLocalAlias(); err != nil {
		errs = append(errs, fmt.Errorf("移除回环别名：%w", err))
	}
	if err := os.Remove(filepath.Join(c.dataDir, activeMarkerName)); err != nil && !os.IsNotExist(err) {
		log.Printf("移除状态标记失败（忽略）：%v", err)
	}
	translatedSegments.clear()
	edgeHTTPClient.CloseIdleConnections()
	joined := errors.Join(errs...)
	c.cleanupErr = joined
	if joined == nil {
		c.recovered = true
		c.phase = phaseDisabled
		log.Printf("残留清理完成：未发现遗留的 hosts/证书")
	} else {
		c.recovered = false
		c.phase = phaseFaulted
	}
	return joined
}

func (c *runtimeController) Recover(ctx context.Context) error {
	if err := c.lockContext(ctx); err != nil {
		return err
	}
	defer c.mu.Unlock()
	defer c.publishSnapshotLocked()
	if c.closing.Load() {
		return errors.New("程序正在关闭")
	}
	return c.cleanupLocked(ctx)
}

func (c *runtimeController) Close(ctx context.Context) error {
	wasSessionEnding := c.sessionEnding.Load()
	c.sessionEnding.Store(true)
	c.closing.Store(true)
	if err := c.lockContext(ctx); err != nil {
		c.closing.Store(false)
		if !wasSessionEnding {
			c.sessionEnding.Store(false)
		}
		return err
	}
	defer c.mu.Unlock()
	defer c.publishSnapshotLocked()
	var err error
	if c.current != nil {
		_, err = c.disableLocked(ctx, c.current)
	} else {
		err = c.cleanupLocked(ctx)
	}
	if err == nil {
		c.phase = phaseClosed
		return nil
	}
	c.cleanupErr = err
	c.closing.Store(false)
	if !wasSessionEnding {
		c.sessionEnding.Store(false)
	}
	return err
}

func cleanupStale(dataDir string) error {
	controller := newRuntimeController(dataDir)
	return controller.Recover(context.Background())
}
