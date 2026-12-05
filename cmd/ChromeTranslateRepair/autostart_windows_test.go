package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestWindowsAutostartStatusUsesServiceStartType(t *testing.T) {
	tests := []struct {
		name          string
		status        serviceStatusSummary
		statusErr     error
		startType     string
		startTypeErr  error
		wantEnabled   bool
		wantSupported bool
		wantError     string
	}{
		{
			name:          "service auto starts",
			status:        serviceStatusSummary{Name: windowsServiceName, State: serviceStateRunning},
			startType:     "auto",
			wantEnabled:   true,
			wantSupported: true,
		},
		{
			name:          "service manual start",
			status:        serviceStatusSummary{Name: windowsServiceName, State: serviceStateStopped},
			startType:     "demand",
			wantEnabled:   false,
			wantSupported: true,
		},
		{
			name:          "service disabled",
			status:        serviceStatusSummary{Name: windowsServiceName, State: serviceStateStopped},
			startType:     "disabled",
			wantEnabled:   false,
			wantSupported: true,
		},
		{
			name:      "service missing",
			statusErr: errServiceNotInstalled,
			wantError: "未安装",
		},
		{
			name:          "start type query fails",
			status:        serviceStatusSummary{Name: windowsServiceName, State: serviceStateStopped},
			startTypeErr:  errors.New("query failed"),
			wantSupported: true,
			wantError:     "query failed",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			autostart := &windowsAutostart{
				queryStatus: func(context.Context) (serviceStatusSummary, error) {
					return test.status, test.statusErr
				},
				queryStartType: func(context.Context) (string, error) {
					return test.startType, test.startTypeErr
				},
				setStartType: func(context.Context, string) error { return nil },
			}
			status := autostart.Status(context.Background())
			if status.Enabled != test.wantEnabled || status.Supported != test.wantSupported {
				t.Fatalf("status = %+v; want enabled=%v supported=%v", status, test.wantEnabled, test.wantSupported)
			}
			if test.wantError != "" && !strings.Contains(status.Error, test.wantError) {
				t.Fatalf("error = %q; want substring %q", status.Error, test.wantError)
			}
			if test.wantError == "" && status.Error != "" {
				t.Fatalf("unexpected error: %q", status.Error)
			}
		})
	}
}

func TestWindowsAutostartSetChangesServiceStartType(t *testing.T) {
	var got []string
	autostart := &windowsAutostart{
		queryStatus: func(context.Context) (serviceStatusSummary, error) {
			return serviceStatusSummary{Name: windowsServiceName, State: serviceStateStopped}, nil
		},
		queryStartType: func(context.Context) (string, error) { return "demand", nil },
		setStartType: func(_ context.Context, startType string) error {
			got = append(got, startType)
			return nil
		},
	}
	if err := autostart.Set(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if err := autostart.Set(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "auto" || got[1] != "demand" {
		t.Fatalf("start types = %v; want [auto demand]", got)
	}
	status := autostart.Status(context.Background())
	if status.Enabled {
		t.Fatalf("cached status after disable = %+v", status)
	}
}

func TestWindowsAutostartSetReportsMissingService(t *testing.T) {
	autostart := &windowsAutostart{
		queryStatus: func(context.Context) (serviceStatusSummary, error) {
			return serviceStatusSummary{}, errServiceNotInstalled
		},
		queryStartType: func(context.Context) (string, error) { return "", nil },
		setStartType: func(context.Context, string) error {
			return errServiceNotInstalled
		},
	}
	if err := autostart.Set(context.Background(), true); err == nil || !strings.Contains(err.Error(), "未安装") {
		t.Fatalf("error = %v; want missing-service message", err)
	}
}
