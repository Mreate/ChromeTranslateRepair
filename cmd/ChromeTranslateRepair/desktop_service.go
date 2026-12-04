package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

type serviceControl interface {
	Status(context.Context) (serviceStatusSummary, error)
	Install(context.Context) error
	Uninstall(context.Context) error
	Start(context.Context) error
	Stop(context.Context) error
	Restart(context.Context) error
}

type desktopServiceControl struct {
	runtime *desktopRuntime
	cliPath string
}

func newDesktopServiceControl(runtime *desktopRuntime) *desktopServiceControl {
	executable, _ := os.Executable()
	return &desktopServiceControl{
		runtime: runtime,
		cliPath: filepath.Join(filepath.Dir(executable), "ChromeTranslateRepair.CLI.exe"),
	}
}

func (s *desktopServiceControl) Status(ctx context.Context) (serviceStatusSummary, error) {
	return queryWindowsServiceStatus(ctx)
}

func (s *desktopServiceControl) Install(ctx context.Context) error {
	return s.runCLI(ctx, "service", "install")
}

func (s *desktopServiceControl) Uninstall(ctx context.Context) error {
	if err := s.runCLI(ctx, "service", "uninstall"); err != nil {
		return err
	}
	if s.runtime.Mode() == "service" {
		return s.runtime.switchToLocal()
	}
	return nil
}

func (s *desktopServiceControl) Start(ctx context.Context) error {
	if s.runtime.Mode() == "service" {
		if err := setWindowsServiceStartType(ctx, "auto"); err != nil {
			return err
		}
		return s.runCLI(ctx, "service", "start")
	}
	if err := s.runtime.prepareLocalForService(); err != nil {
		return err
	}
	releaseInstance()
	if err := setWindowsServiceStartType(ctx, "auto"); err != nil {
		_ = acquireInstanceQuiet(s.runtime.dataDir)
		return err
	}
	if err := s.runCLI(ctx, "service", "start"); err != nil {
		_ = acquireInstanceQuiet(s.runtime.dataDir)
		return err
	}
	s.runtime.setServiceOnly(serviceViewController{})
	return nil
}

func (s *desktopServiceControl) Stop(ctx context.Context) error {
	if summary, err := s.Status(ctx); err == nil && summary.State == serviceStateNotInstalled {
		if s.runtime.Mode() == "service" {
			return s.runtime.switchToLocal()
		}
		return nil
	}
	if err := s.runCLI(ctx, "service", "stop"); err != nil {
		return err
	}
	if err := setWindowsServiceStartType(ctx, "demand"); err != nil {
		return err
	}
	if s.runtime.Mode() == "service" {
		return s.runtime.switchToLocal()
	}
	return nil
}

func (s *desktopServiceControl) Restart(ctx context.Context) error {
	if s.runtime.Mode() == "service" {
		return s.runCLI(ctx, "service", "restart")
	}
	return s.Start(ctx)
}

func (s *desktopServiceControl) runCLI(ctx context.Context, args ...string) error {
	command := exec.CommandContext(ctx, s.cliPath, args...)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	output, err := command.CombinedOutput()
	if err == nil {
		return nil
	}
	if detail := cliOutputDetail(output); detail != "" {
		return fmt.Errorf("服务操作失败：%w\n%s", err, detail)
	}
	return fmt.Errorf("服务操作失败：%w", err)
}

func (d *desktopRuntime) prepareLocalForService() error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := d.Disable(ctx)
	return err
}

func (d *desktopRuntime) switchToLocal() error {
	if err := acquireInstanceQuiet(d.dataDir); err != nil {
		return fmt.Errorf("无法切换到本地模式：%w", err)
	}
	d.setLocalMode()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := d.Recover(ctx); err != nil {
		return fmt.Errorf("本地模式已恢复，但清理检查失败：%w", err)
	}
	return nil
}

type smokeServiceControl struct{}

func (smokeServiceControl) Status(context.Context) (serviceStatusSummary, error) {
	return serviceStatusSummary{Name: windowsServiceName, State: serviceStateNotInstalled}, nil
}
func (smokeServiceControl) Install(context.Context) error {
	return errors.New("界面冒烟测试模式不会修改服务")
}
func (smokeServiceControl) Uninstall(context.Context) error {
	return errors.New("界面冒烟测试模式不会修改服务")
}
func (smokeServiceControl) Start(context.Context) error {
	return errors.New("界面冒烟测试模式不会修改服务")
}
func (smokeServiceControl) Stop(context.Context) error {
	return errors.New("界面冒烟测试模式不会修改服务")
}
func (smokeServiceControl) Restart(context.Context) error {
	return errors.New("界面冒烟测试模式不会修改服务")
}
