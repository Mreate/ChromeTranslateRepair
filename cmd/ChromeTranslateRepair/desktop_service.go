package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// serviceOps is the small SCM surface the desktop UI needs. Service
// installation and removal belong to the MSI, not to the UI.
type serviceOps interface {
	Status(context.Context) (serviceStatusSummary, error)
	Start(context.Context) (serviceStatusSummary, error)
	Stop(context.Context) (serviceStatusSummary, error)
}

type windowsServiceOps struct{}

func (windowsServiceOps) Status(ctx context.Context) (serviceStatusSummary, error) {
	return queryWindowsServiceStatus(ctx)
}

func (windowsServiceOps) Start(ctx context.Context) (serviceStatusSummary, error) {
	return startWindowsService(ctx)
}

func (windowsServiceOps) Stop(ctx context.Context) (serviceStatusSummary, error) {
	return stopWindowsService(ctx)
}

// serviceRuntimeController exposes the installed service through the same
// controller interface the UI already uses for local mode. Starting the
// service enables translation; stopping it restores hosts and certificates.
type serviceRuntimeController struct {
	ops     serviceOps
	dataDir string
}

func (c *serviceRuntimeController) Snapshot() runtimeSnapshot {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	summary, err := c.ops.Status(ctx)
	if err != nil {
		if errors.Is(err, errServiceNotInstalled) {
			return runtimeSnapshot{Phase: phaseFaulted, Failure: errors.New("翻译服务未安装，请重新运行安装程序")}
		}
		return runtimeSnapshot{Phase: phaseUnknown, Failure: err}
	}

	snapshot := runtimeSnapshot{}
	switch summary.State {
	case serviceStateRunning:
		snapshot.Phase = phaseEnabled
	case serviceStateStartPending, serviceStateContinuePending:
		snapshot.Phase = phaseEnabling
	case serviceStateStopPending:
		snapshot.Phase = phaseDisabling
	case serviceStateStopped:
		snapshot.Phase = phaseDisabled
	case serviceStatePaused, serviceStatePausePending:
		snapshot.Phase = phaseFaulted
		snapshot.Failure = errors.New("翻译服务已暂停")
	case serviceStateNotInstalled:
		snapshot.Phase = phaseFaulted
		snapshot.Failure = errors.New("翻译服务未安装，请重新运行安装程序")
	default:
		snapshot.Phase = phaseUnknown
	}
	if snapshot.Phase == phaseEnabled || snapshot.Phase == phaseEnabling {
		if marker, err := readActiveMarker(c.dataDir); err == nil {
			snapshot.Address = marker.Address
			snapshot.IP = marker.IP
		}
	}
	return snapshot
}

func (c *serviceRuntimeController) Enable(ctx context.Context) (*activeService, error) {
	if _, err := c.ops.Start(ctx); err != nil {
		return nil, err
	}
	return nil, nil
}

func (c *serviceRuntimeController) Disable(ctx context.Context) (bool, error) {
	if _, err := c.ops.Stop(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func (c *serviceRuntimeController) Recover(context.Context) error {
	return nil
}

func readActiveMarker(dataDir string) (activeMarker, error) {
	var marker activeMarker
	if dataDir == "" {
		return marker, errors.New("empty data directory")
	}
	const maxMarkerSize = 64 << 10
	info, err := os.Stat(filepath.Join(dataDir, activeMarkerName))
	if err != nil {
		return marker, err
	}
	if info.Size() > maxMarkerSize {
		return marker, errors.New("active marker is too large")
	}
	data, err := os.ReadFile(filepath.Join(dataDir, activeMarkerName))
	if err != nil {
		return marker, err
	}
	if err := json.Unmarshal(data, &marker); err != nil {
		return marker, err
	}
	return marker, nil
}
