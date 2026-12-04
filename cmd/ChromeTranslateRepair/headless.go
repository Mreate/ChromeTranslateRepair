package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const runtimeCloseTimeout = 20 * time.Second

// newHeadlessContext handles console interrupts without installing a window or
// a message loop. SCM shutdown uses the service control handler instead.
func newHeadlessContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func runHeadlessContext(ctx context.Context, controller *runtimeController, autoEnable, jsonOutput bool, out io.Writer) (err error) {
	if controller == nil {
		return errors.New("runtime controller is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if out == nil {
		out = io.Discard
	}
	defer func() {
		controller.PrepareShutdown()
		if closeErr := closeRuntimeController(controller, runtimeCloseTimeout); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close runtime: %w", closeErr))
		}
	}()

	if err := controller.Recover(ctx); err != nil {
		return fmt.Errorf("recover runtime: %w", err)
	}
	if autoEnable {
		if _, err := controller.Enable(ctx); err != nil {
			return fmt.Errorf("enable runtime: %w", err)
		}
	}
	if err := writeRuntimeStatus(out, controller.Snapshot(), currentDataDirPath(), serviceStatusSummary{}, jsonOutput); err != nil {
		return fmt.Errorf("write status: %w", err)
	}

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			// Cancellation is the normal way to stop a foreground/headless process.
			return nil
		case <-ticker.C:
			snapshot := controller.Snapshot()
			if snapshot.Failure != nil && snapshot.Phase == phaseEnabled {
				_, disableErr := controller.Disable(ctx)
				if disableErr != nil {
					return fmt.Errorf("HTTPS service failed and cleanup failed: %w", errors.Join(snapshot.Failure, disableErr))
				}
				return fmt.Errorf("HTTPS service failed: %w", snapshot.Failure)
			}
		}
	}
}

func closeRuntimeController(controller *runtimeController, timeout time.Duration) error {
	if controller == nil {
		return nil
	}
	if timeout <= 0 {
		timeout = runtimeCloseTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return controller.Close(ctx)
}
