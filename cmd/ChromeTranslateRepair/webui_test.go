package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeController struct {
	snapshot  runtimeSnapshot
	enabled   atomic.Int32
	disabled  atomic.Int32
	recovered atomic.Int32
	enableErr error
}

type fakeAutostart struct {
	status  autostartStatus
	calls   atomic.Int32
	enabled atomic.Bool
}

func (f *fakeAutostart) Status(context.Context) autostartStatus {
	return f.status
}

func (f *fakeAutostart) Set(_ context.Context, enabled bool) error {
	f.calls.Add(1)
	f.enabled.Store(enabled)
	return nil
}

func (f *fakeController) Snapshot() runtimeSnapshot { return f.snapshot }
func (f *fakeController) Enable(context.Context) (*activeService, error) {
	f.enabled.Add(1)
	return nil, f.enableErr
}
func (f *fakeController) Disable(context.Context) (bool, error) {
	f.disabled.Add(1)
	return true, nil
}
func (f *fakeController) Recover(context.Context) error {
	f.recovered.Add(1)
	return nil
}

type fakePortableController struct {
	fakeController
}

func (f *fakePortableController) Portable() bool { return true }

func TestWebUIReportsPortableMode(t *testing.T) {
	ui := newWebUI(&fakePortableController{}, nil, func() string { return "" }, nil)
	status := ui.status()
	if status["mode"] != "local" {
		t.Fatalf("mode = %#v", status["mode"])
	}
	if status["portable"] != true {
		t.Fatalf("portable = %#v", status["portable"])
	}
	autostart, ok := status["autostart"].(autostartStatus)
	if !ok || autostart.Supported {
		t.Fatalf("portable autostart = %#v", status["autostart"])
	}
}

func TestWebUIRequiresTokenForAPI(t *testing.T) {
	ui := newWebUI(&fakeController{}, &fakeAutostart{status: autostartStatus{Enabled: true, Supported: true}}, func() string { return "" }, nil)
	request := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	response := httptest.NewRecorder()
	ui.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("status without token = %d", response.Code)
	}
	request.Header.Set("Authorization", "Bearer "+ui.token)
	response = httptest.NewRecorder()
	ui.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status with token = %d: %s", response.Code, response.Body.String())
	}
	var status map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status["version"] != appVersion {
		t.Fatalf("version = %#v", status["version"])
	}
	if _, exists := status["chrome"]; exists {
		t.Fatal("status must not expose Chrome preference detection")
	}
	if _, exists := status["service"]; exists {
		t.Fatal("status must not expose service management")
	}
	if status["mode"] != "local" {
		t.Fatalf("mode = %#v", status["mode"])
	}
	autostart, ok := status["autostart"].(map[string]any)
	if !ok || autostart["enabled"] != true || autostart["supported"] != true {
		t.Fatalf("autostart = %#v", status["autostart"])
	}
	capabilities, ok := status["capabilities"].(map[string]any)
	if !ok || capabilities["autostart"] != true {
		t.Fatalf("capabilities = %#v", status["capabilities"])
	}
	for _, name := range []string{"install", "uninstall", "start", "stop", "restart"} {
		if _, exists := capabilities[name]; exists {
			t.Fatalf("capability %q must not be exposed", name)
		}
	}
}

func TestWebUIAutostartActionUsesControl(t *testing.T) {
	autostart := &fakeAutostart{status: autostartStatus{Supported: true}}
	ui := newWebUI(&fakeController{}, autostart, func() string { return "" }, nil)
	request := httptest.NewRequest(http.MethodPost, "/api/autostart/enable", nil)
	request.Header.Set("Authorization", "Bearer "+ui.token)
	response := httptest.NewRecorder()
	ui.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("autostart enable status = %d: %s", response.Code, response.Body.String())
	}
	deadline := time.Now().Add(time.Second)
	for autostart.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if autostart.calls.Load() != 1 || !autostart.enabled.Load() {
		t.Fatalf("autostart calls = %d, enabled = %v", autostart.calls.Load(), autostart.enabled.Load())
	}
}

func TestWebUIServiceEndpointsRemoved(t *testing.T) {
	ui := newWebUI(&fakeController{}, &fakeAutostart{}, func() string { return "" }, nil)
	request := httptest.NewRequest(http.MethodPost, "/api/service/start", nil)
	request.Header.Set("Authorization", "Bearer "+ui.token)
	response := httptest.NewRecorder()
	ui.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("service endpoint status = %d: %s", response.Code, response.Body.String())
	}
}

func TestWebUIActionUsesController(t *testing.T) {
	controller := &fakeController{}
	ui := newWebUI(controller, &fakeAutostart{}, func() string { return "" }, nil)
	request := httptest.NewRequest(http.MethodPost, "/api/enable", strings.NewReader(""))
	request.Header.Set("Authorization", "Bearer "+ui.token)
	response := httptest.NewRecorder()
	ui.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("enable status = %d: %s", response.Code, response.Body.String())
	}
	deadline := time.Now().Add(time.Second)
	for controller.enabled.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if controller.enabled.Load() != 1 {
		t.Fatalf("enable calls = %d", controller.enabled.Load())
	}
}
