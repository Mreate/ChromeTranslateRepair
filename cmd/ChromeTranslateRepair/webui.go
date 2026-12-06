package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"chrometranslaterepair/internal/assets"
)

type controllerAPI interface {
	Snapshot() runtimeSnapshot
	Enable(context.Context) (*activeService, error)
	Disable(context.Context) (bool, error)
	Recover(context.Context) error
}

type webUI struct {
	controller controllerAPI
	autostart  autostartControl
	logs       func() string
	quit       func()
	token      string
	busy       atomic.Bool
	errorMu    sync.Mutex
	lastError  string
}

func newWebUI(controller controllerAPI, autostart autostartControl, logs func() string, quit func()) *webUI {
	return &webUI{controller: controller, autostart: autostart, logs: logs, quit: quit, token: randomToken()}
}

func randomToken() string {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		panic(fmt.Sprintf("generate UI token: %v", err))
	}
	return base64.RawURLEncoding.EncodeToString(data)
}

func (u *webUI) setLastError(err error) {
	u.errorMu.Lock()
	u.lastError = ""
	if err != nil {
		u.lastError = err.Error()
	}
	u.errorMu.Unlock()
}

func (u *webUI) errorText() string {
	u.errorMu.Lock()
	defer u.errorMu.Unlock()
	return u.lastError
}

func (u *webUI) authorized(r *http.Request) bool {
	value := r.Header.Get("Authorization")
	if !strings.HasPrefix(value, "Bearer ") {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(value, "Bearer ")), []byte(u.token)) == 1
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (u *webUI) status() map[string]any {
	snapshot := u.controller.Snapshot()
	mode := "local"
	if provider, ok := u.controller.(interface{ Mode() string }); ok {
		mode = provider.Mode()
	}
	portable := false
	if provider, ok := u.controller.(interface{ Portable() bool }); ok {
		portable = provider.Portable()
	}
	autostart := autostartStatus{}
	if u.autostart != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		autostart = u.autostart.Status(ctx)
		cancel()
	}
	busy := u.busy.Load()
	return map[string]any{
		"version":       appVersion,
		"phase":         snapshot.Phase,
		"address":       snapshot.Address,
		"ip":            snapshot.IP,
		"failure":       errorText(snapshot.Failure),
		"cleanup_error": errorText(snapshot.CleanupErr),
		"last_error":    u.errorText(),
		"busy":          busy,
		"mode":          mode,
		"portable":      portable,
		"autostart":     autostart,
		"capabilities": map[string]bool{
			"toggle":    !busy,
			"recover":   !busy && mode == "local",
			"autostart": !busy && autostart.Supported,
		},
	}
}

func (u *webUI) startAction(kind string) bool {
	if !u.busy.CompareAndSwap(false, true) {
		return false
	}
	go func() {
		defer u.busy.Store(false)
		u.setLastError(nil)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		switch kind {
		case "enable":
			_, err := u.controller.Enable(ctx)
			u.setLastError(err)
		case "disable":
			_, err := u.controller.Disable(ctx)
			u.setLastError(err)
		case "recover":
			u.setLastError(u.controller.Recover(ctx))
		default:
			if action, ok := strings.CutPrefix(kind, "autostart:"); ok && u.autostart != nil {
				u.setLastError(u.autostart.Set(ctx, action == "enable"))
			}
		}
	}()
	return true
}

func (u *webUI) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		data, err := assets.UI.ReadFile("ui/index.html")
		if err != nil {
			http.Error(w, "UI unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/ui/app.js", func(w http.ResponseWriter, r *http.Request) {
		data, err := assets.UI.ReadFile("ui/app.js")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/ui/styles.css", func(w http.ResponseWriter, r *http.Request) {
		data, err := assets.UI.ReadFile("ui/styles.css")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if !u.authorized(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		switch r.URL.Path {
		case "/api/status":
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", http.MethodGet)
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
				return
			}
			writeJSON(w, http.StatusOK, u.status())
		case "/api/logs":
			if r.Method != http.MethodGet {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
				return
			}
			logs := ""
			if u.logs != nil {
				logs = u.logs()
			}
			writeJSON(w, http.StatusOK, map[string]string{"logs": logs})
		case "/api/enable", "/api/disable", "/api/recover":
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
				return
			}
			kind := strings.TrimPrefix(r.URL.Path, "/api/")
			if u.busy.Load() {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "另一个操作正在进行"})
				return
			}
			if !u.startAction(kind) {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "另一个操作正在进行"})
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]string{"status": "accepted"})
		case "/api/autostart/enable", "/api/autostart/disable":
			if u.autostart == nil {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "autostart unavailable"})
				return
			}
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", http.MethodPost)
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
				return
			}
			action := strings.TrimPrefix(r.URL.Path, "/api/autostart/")
			if u.busy.Load() || !u.startAction("autostart:"+action) {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "另一个操作正在进行"})
				return
			}
			writeJSON(w, http.StatusAccepted, map[string]string{"status": "accepted"})
		case "/api/quit":
			if r.Method != http.MethodPost {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
				return
			}
			if u.quit == nil {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "quit unavailable"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]string{"status": "closing"})
			go u.quit()
		default:
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		}
	})
	return mux
}

type desktopWebServer struct {
	server   *http.Server
	listener net.Listener
	url      string
}

func startDesktopWebServer(ui *webUI) (*desktopWebServer, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	server := &http.Server{Handler: ui.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("本地 Web UI 退出：%v", err)
		}
	}()
	address := listener.Addr().(*net.TCPAddr)
	return &desktopWebServer{server: server, listener: listener, url: fmt.Sprintf("http://127.0.0.1:%d/#t=%s", address.Port, url.QueryEscape(ui.token))}, nil
}

func (s *desktopWebServer) Close() {
	if s == nil || s.server == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = s.server.Shutdown(ctx)
}
