package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

type fakeServiceOps struct {
	summary serviceStatusSummary
	err     error
	starts  int
	stops   int
}

func (f *fakeServiceOps) Status(context.Context) (serviceStatusSummary, error) {
	return f.summary, f.err
}

func (f *fakeServiceOps) Start(context.Context) (serviceStatusSummary, error) {
	f.starts++
	return f.summary, f.err
}

func (f *fakeServiceOps) Stop(context.Context) (serviceStatusSummary, error) {
	f.stops++
	return f.summary, f.err
}

func TestServiceRuntimeSnapshotMapsStates(t *testing.T) {
	tests := []struct {
		name    string
		summary serviceStatusSummary
		err     error
		want    runtimePhase
		failure bool
	}{
		{"running", serviceStatusSummary{State: serviceStateRunning}, nil, phaseEnabled, false},
		{"starting", serviceStatusSummary{State: serviceStateStartPending}, nil, phaseEnabling, false},
		{"stopping", serviceStatusSummary{State: serviceStateStopPending}, nil, phaseDisabling, false},
		{"stopped", serviceStatusSummary{State: serviceStateStopped}, nil, phaseDisabled, false},
		{"paused", serviceStatusSummary{State: serviceStatePaused}, nil, phaseFaulted, true},
		{"missing", serviceStatusSummary{State: serviceStateNotInstalled}, nil, phaseFaulted, true},
		{"query error", serviceStatusSummary{}, errorsForTest("query failed"), phaseUnknown, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			controller := &serviceRuntimeController{
				ops:     &fakeServiceOps{summary: test.summary, err: test.err},
				dataDir: t.TempDir(),
			}
			snapshot := controller.Snapshot()
			if snapshot.Phase != test.want {
				t.Fatalf("phase = %q; want %q", snapshot.Phase, test.want)
			}
			if (snapshot.Failure != nil) != test.failure {
				t.Fatalf("failure = %v; want failure=%v", snapshot.Failure, test.failure)
			}
		})
	}
}

func TestServiceRuntimeSnapshotReadsActiveMarker(t *testing.T) {
	dir := t.TempDir()
	marker := `{"ip":"198.18.0.233","address":"198.18.0.233:443"}`
	if err := os.WriteFile(filepath.Join(dir, activeMarkerName), []byte(marker), 0600); err != nil {
		t.Fatal(err)
	}
	controller := &serviceRuntimeController{
		ops:     &fakeServiceOps{summary: serviceStatusSummary{State: serviceStateRunning}},
		dataDir: dir,
	}
	snapshot := controller.Snapshot()
	if snapshot.Address != "198.18.0.233:443" || snapshot.IP != "198.18.0.233" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
}

func TestServiceRuntimeControllerStartsAndStopsService(t *testing.T) {
	ops := &fakeServiceOps{summary: serviceStatusSummary{State: serviceStateStopped}}
	controller := &serviceRuntimeController{ops: ops, dataDir: t.TempDir()}
	if _, err := controller.Enable(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Disable(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ops.starts != 1 || ops.stops != 1 {
		t.Fatalf("starts = %d, stops = %d", ops.starts, ops.stops)
	}
}

func TestReadActiveMarkerRejectsOversizedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, activeMarkerName)
	if err := os.WriteFile(path, make([]byte, (64<<10)+1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readActiveMarker(dir); err == nil {
		t.Fatal("oversized active marker must be rejected")
	}
}

type testError string

func (e testError) Error() string { return string(e) }

func errorsForTest(message string) error { return testError(message) }
