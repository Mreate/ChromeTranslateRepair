package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestControllerRequiresRecoveryBeforeEnable(t *testing.T) {
	controller := newRuntimeController(t.TempDir())
	if _, err := controller.Enable(context.Background()); err == nil {
		t.Fatal("enable before recovery must be rejected")
	}
	controller.PrepareShutdown()
	if _, err := controller.Enable(context.Background()); err == nil {
		t.Fatal("enable after shutdown request must be rejected")
	}
}

func TestControllerCloseHonorsContextWhileBusy(t *testing.T) {
	controller := newRuntimeController(t.TempDir())
	controller.mu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := controller.Close(ctx)
	controller.mu.Unlock()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close error = %v, want deadline exceeded", err)
	}
}

func TestControllerSnapshotDoesNotWaitForLifecycleLock(t *testing.T) {
	controller := newRuntimeController(t.TempDir())
	controller.mu.Lock()
	defer controller.mu.Unlock()
	done := make(chan runtimeSnapshot, 1)
	go func() { done <- controller.Snapshot() }()
	select {
	case snapshot := <-done:
		if snapshot.Phase != phaseIdle {
			t.Fatalf("phase = %q", snapshot.Phase)
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("Snapshot blocked on lifecycle lock")
	}
}
