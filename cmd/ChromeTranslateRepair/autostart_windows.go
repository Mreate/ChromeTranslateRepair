package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const autostartCacheTTL = 5 * time.Second

// autostartStatus describes whether the installed service is configured to
// start automatically at boot. The service is the single owner of translation
// state, so "auto start" is simply the service start type.
type autostartStatus struct {
	Enabled   bool   `json:"enabled"`
	Supported bool   `json:"supported"`
	Error     string `json:"error,omitempty"`
}

type autostartControl interface {
	Status(context.Context) autostartStatus
	Set(context.Context, bool) error
}

type windowsAutostart struct {
	mu        sync.Mutex
	cached    autostartStatus
	checkedAt time.Time

	queryStatus    func(context.Context) (serviceStatusSummary, error)
	queryStartType func(context.Context) (string, error)
	setStartType   func(context.Context, string) error
}

func newWindowsAutostart() *windowsAutostart {
	return &windowsAutostart{
		queryStatus:    queryWindowsServiceStatus,
		queryStartType: queryWindowsServiceStartType,
		setStartType:   setWindowsServiceStartType,
	}
}

func (a *windowsAutostart) Status(ctx context.Context) autostartStatus {
	a.mu.Lock()
	if !a.checkedAt.IsZero() && time.Since(a.checkedAt) < autostartCacheTTL {
		status := a.cached
		a.mu.Unlock()
		return status
	}
	a.mu.Unlock()

	status := a.query(ctx)
	a.store(status)
	return status
}

func (a *windowsAutostart) store(status autostartStatus) {
	a.mu.Lock()
	a.cached = status
	a.checkedAt = time.Now()
	a.mu.Unlock()
}

func (a *windowsAutostart) query(ctx context.Context) autostartStatus {
	if _, err := a.queryStatus(ctx); err != nil {
		if errors.Is(err, errServiceNotInstalled) {
			return autostartStatus{Error: "翻译服务未安装，请重新运行安装程序"}
		}
		return autostartStatus{Supported: true, Error: err.Error()}
	}
	startType, err := a.queryStartType(ctx)
	if err != nil {
		return autostartStatus{Supported: true, Error: err.Error()}
	}
	return autostartStatus{Enabled: startType == "auto", Supported: true}
}

func (a *windowsAutostart) Set(ctx context.Context, enabled bool) error {
	startType := "demand"
	if enabled {
		startType = "auto"
	}
	if err := a.setStartType(ctx, startType); err != nil {
		if errors.Is(err, errServiceNotInstalled) {
			return errors.New("翻译服务未安装，请重新运行安装程序")
		}
		return fmt.Errorf("设置开机自启失败：%w", err)
	}
	a.store(autostartStatus{Enabled: enabled, Supported: true})
	return nil
}

type smokeAutostart struct{}

func (smokeAutostart) Status(context.Context) autostartStatus {
	return autostartStatus{}
}

func (smokeAutostart) Set(context.Context, bool) error {
	return errors.New("界面冒烟测试模式不会修改开机自启")
}
