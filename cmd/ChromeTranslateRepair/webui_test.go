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

type fakeServiceControl struct {
	summary serviceStatusSummary
	calls   atomic.Int32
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

func (f *fakeServiceControl) Status(context.Context) (serviceStatusSummary, error) {
	return f.summary, nil
}
func (f *fakeServiceControl) Install(context.Context) error   { f.calls.Add(1); return nil }
func (f *fakeServiceControl) Uninstall(context.Context) error { f.calls.Add(1); return nil }
func (f *fakeServiceControl) Start(context.Context) error     { f.calls.Add(1); return nil }
func (f *fakeServiceControl) Stop(context.Context) error      { f.calls.Add(1); return nil }
func (f *fakeServiceControl) Restart(context.Context) error   { f.calls.Add(1); return nil }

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

func TestWebUIRequiresTokenForAPI(t *testing.T) {
	ui := newWebUI(&fakeController{}, &fakeServiceControl{summary: serviceStatusSummary{Name: windowsServiceName, State: serviceStateNotInstalled}}, &fakeAutostart{status: autostartStatus{Enabled: true, Supported: true}}, func() string { return "" }, nil)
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
	if status["mode"] != "local" {
		t.Fatalf("mode = %#v", status["mode"])
	}
	service, ok := status["service"].(map[string]any)
	if !ok || service["state"] != serviceStateNotInstalled {
		t.Fatalf("service = %#v", status["service"])
	}
	autostart, ok := status["autostart"].(map[string]any)
	if !ok || autostart["enabled"] != true || autostart["supported"] != true {
		t.Fatalf("autostart = %#v", status["autostart"])
	}
	capabilities, ok := status["capabilities"].(map[string]any)
	if !ok || capabilities["autostart"] != true {
		t.Fatalf("capabilities = %#v", status["capabilities"])
	}
}

func TestWebUIAutostartActionUsesControl(t *testing.T) {
	autostart := &fakeAutostart{status: autostartStatus{Supported: true}}
	ui := newWebUI(&fakeController{}, &fakeServiceControl{summary: serviceStatusSummary{Name: windowsServiceName, State: serviceStateNotInstalled}}, autostart, func() string { return "" }, nil)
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

func TestWebUIServiceActionUsesServiceControl(t *testing.T) {
	services := &fakeServiceControl{summary: serviceStatusSummary{Name: windowsServiceName, State: serviceStateStopped}}
	ui := newWebUI(&fakeController{}, services, &fakeAutostart{}, func() string { return "" }, nil)
	request := httptest.NewRequest(http.MethodPost, "/api/service/start", nil)
	request.Header.Set("Authorization", "Bearer "+ui.token)
	response := httptest.NewRecorder()
	ui.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("service start status = %d: %s", response.Code, response.Body.String())
	}
	deadline := time.Now().Add(time.Second)
	for services.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if services.calls.Load() != 1 {
		t.Fatalf("service calls = %d", services.calls.Load())
	}
}

func TestWebUIRejectsUnknownServiceAction(t *testing.T) {
	services := &fakeServiceControl{}
	ui := newWebUI(&fakeController{}, services, &fakeAutostart{}, func() string { return "" }, nil)
	request := httptest.NewRequest(http.MethodPost, "/api/service/format", nil)
	request.Header.Set("Authorization", "Bearer "+ui.token)
	response := httptest.NewRecorder()
	ui.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusNotFound || services.calls.Load() != 0 {
		t.Fatalf("status = %d, calls = %d", response.Code, services.calls.Load())
	}
}

func TestWebUIActionUsesController(t *testing.T) {
	controller := &fakeController{}
	ui := newWebUI(controller, &fakeServiceControl{summary: serviceStatusSummary{Name: windowsServiceName, State: serviceStateNotInstalled}}, &fakeAutostart{}, func() string { return "" }, nil)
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
