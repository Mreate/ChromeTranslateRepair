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

type activeMarker struct {
	IP      string `json:"ip"`
	Address string `json:"address"`
}

// serviceMu serializes enable/disable/cleanup so a double click, a late
// watchdog and the startup cleanup can never replace each other's certificate
// or listener.
var (
	serviceMu      sync.Mutex
	currentService *activeService
	// sessionEnding is set when Windows asks whether the session may end. It
	// stops enableService from installing hosts while the session is going
	// away; WM_ENDSESSION with wparam == 0 clears it if the shutdown was
	// canceled.
	sessionEnding atomic.Bool
)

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

func listenTranslation() (net.Listener, string, error) {
	type candidate struct {
		network string
		address string
		ip      string
	}
	candidates := make([]candidate, 0, 3)
	if aliasPresent() {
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
	return os.WriteFile(filepath.Join(dataDir, activeMarkerName), data, 0600)
}

func enableService(dataDir string) (service *activeService, err error) {
	serviceMu.Lock()
	defer serviceMu.Unlock()
	if currentService != nil {
		return nil, errors.New("翻译已经开启，请先关闭")
	}
	if sessionEnding.Load() {
		return nil, errors.New("系统正在关闭，已取消开启翻译")
	}

	log.Printf("开始开启翻译，数据目录：%s", dataDir)
	if err = os.MkdirAll(dataDir, 0700); err != nil {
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
		if hostsErr := updateHosts(dataDir, false, ""); hostsErr != nil {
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
		removeCertificateFiles(certPaths(dataDir))
		// On a failed enable no running service can own the alias, so remove it
		// even when this attempt did not create it (it may be left over from an
		// earlier crash). This is the dedicated 198.18.0.233 address.
		if removeErr := removeLocalAlias(); removeErr != nil {
			log.Printf("回滚回环别名失败：%v", removeErr)
		}
		// The watchdog is deliberately kept alive. If any rollback step above
		// failed, it retries once this process exits.
		service = nil
	}()
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("开启翻译时内部错误：%v\n%s", recovered, debug.Stack())
			service = nil
			err = fmt.Errorf("开启翻译时内部错误：%v", recovered)
		}
	}()

	// Start the exit cleaner before changing any machine-wide state. Without it
	// a crash or forced kill between this point and the UI thread's cleanup can
	// leave hosts pointing at a dead listener. Refuse to enable if it cannot be
	// started, because that is exactly the residue this program must avoid.
	if err = ensureWatchdog(dataDir); err != nil {
		return nil, fmt.Errorf("无法启动退出清理监控进程，已取消开启：%w", err)
	}

	if _, aliasErr := ensureLocalAlias(); aliasErr != nil {
		log.Printf("警告：无法添加公网空间回环别名 %s，将回退到 127.0.233.233：%v", localAliasIP, aliasErr)
	}

	// Remove certificates left by an earlier crash or by a moved data
	// directory before installing the new ephemeral one.
	if err = removeAllAppRootCertificates(); err != nil {
		return nil, err
	}
	bundle, err = PrepareCertificates(dataDir)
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
		dataDir: dataDir,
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

	// With the certificate already loaded in memory there is no slow file
	// loading to race against. This short wait only catches an immediate accept
	// failure.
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
	if sessionEnding.Load() {
		return nil, errors.New("系统正在关闭，已取消开启翻译")
	}

	if err = updateHosts(dataDir, true, ip); err != nil {
		return nil, err
	}
	log.Printf("hosts 已指向 %s", ip)
	if err = writeMarker(dataDir, service); err != nil {
		// The marker is diagnostic only; do not tear down a working service.
		log.Printf("写入状态标记失败（忽略）：%v", err)
	}
	success = true
	currentService = service
	log.Printf("翻译已开启：https://translate.googleapis.com -> %s", service.address)
	return service, nil
}

func (s *activeService) disable() (disabled bool, err error) {
	serviceMu.Lock()
	defer serviceMu.Unlock()
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("关闭翻译时内部错误：%v\n%s", recovered, debug.Stack())
			err = fmt.Errorf("关闭翻译时内部错误：%v", recovered)
		}
	}()

	log.Printf("开始关闭翻译")
	// Restore hosts first. If this fails, keep the HTTPS service and its
	// certificate alive so Chrome does not end up pointing at a dead listener.
	if hostsErr := updateHosts(s.dataDir, false, ""); hostsErr != nil {
		return false, fmt.Errorf("恢复 hosts 失败，翻译服务保持开启：%w", hostsErr)
	}
	disabled = true
	if currentService == s {
		currentService = nil
	}

	var errs []error
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if shutdownErr := s.server.Shutdown(ctx); shutdownErr != nil && !errors.Is(shutdownErr, http.ErrServerClosed) {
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
		// The marker is diagnostic only; a locked marker must not make the UI
		// believe the service is still enabled.
		log.Printf("移除状态标记失败（忽略）：%v", removeErr)
	}
	if len(errs) > 0 {
		joined := errors.Join(errs...)
		log.Printf("翻译已关闭，但残留清理失败（退出清理监控会重试）：%v", joined)
		return true, joined
	}
	stopWatchdog()
	log.Printf("翻译已关闭，hosts 和证书已还原")
	return true, nil
}

// cleanupStale restores state left behind if the process was killed while the
// translation was enabled. It is safe to call from the watchdog process too.
func cleanupStale(dataDir string) error {
	serviceMu.Lock()
	defer serviceMu.Unlock()
	if currentService != nil {
		return errors.New("翻译正在运行，跳过残留清理")
	}

	var errs []error
	needsCleanup, err := hostsNeedsCleanup(hostsPath())
	if err != nil {
		errs = append(errs, err)
	} else if needsCleanup {
		if err := updateHosts(dataDir, false, ""); err != nil {
			errs = append(errs, err)
		}
	}
	// Match by subject so certificates from moved/deleted data directories are
	// cleaned up too. This is also why no CA private key is kept on disk.
	if err := removeAllAppRootCertificates(); err != nil {
		errs = append(errs, err)
	}
	removeCertificateFiles(certPaths(dataDir))
	if err := removeLocalAlias(); err != nil {
		errs = append(errs, fmt.Errorf("移除回环别名：%w", err))
	}
	if err := os.Remove(filepath.Join(dataDir, activeMarkerName)); err != nil && !os.IsNotExist(err) {
		log.Printf("移除状态标记失败（忽略）：%v", err)
	}
	if len(errs) == 0 {
		log.Printf("残留清理完成：未发现遗留的 hosts/证书")
	}
	return errors.Join(errs...)
}
