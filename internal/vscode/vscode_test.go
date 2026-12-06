package vscode

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type mockRunner struct {
	runFunc func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error
}

func (m *mockRunner) Run(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if m.runFunc != nil {
		return m.runFunc(ctx, name, args, stdin, stdout, stderr)
	}
	return nil
}

type mockTransport struct {
	roundTripFunc func(req *http.Request) (*http.Response, error)
}

func (m *mockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return m.roundTripFunc(req)
}

func TestVSCodeManager_BasicInfo(t *testing.T) {
	mgr := NewVSCodeManager()
	if mgr.Name() != "vscode" {
		t.Errorf("expected name vscode, got %s", mgr.Name())
	}
	aliases := mgr.Aliases()
	if len(aliases) != 2 || aliases[0] != "code" || aliases[1] != "vs-code" {
		t.Errorf("unexpected aliases: %v", aliases)
	}
	if err := mgr.ValidateID("golang.go"); err != nil {
		t.Errorf("expected golang.go to be valid ID, got: %v", err)
	}
	if err := mgr.ValidateID("invalid_id"); err == nil {
		t.Errorf("expected invalid_id to be invalid ID")
	}
	if !mgr.RequiresNetwork() {
		t.Errorf("expected vscode to require network")
	}
}

func TestVSCodeManager_Upgrade(t *testing.T) {
	var capturedArgs []string
	mgr := NewVSCodeManager()
	mgr.exePath = "code"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			capturedArgs = args
			return nil
		},
	}

	err := mgr.UpgradePackages(context.Background(), []string{"golang.go", "esbenp.prettier-vscode"})
	if err != nil {
		t.Fatalf("unexpected upgrade error: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "--install-extension golang.go --force --install-extension esbenp.prettier-vscode --force") {
		t.Errorf("expected vscode install args, got %v", capturedArgs)
	}
}

func TestVSCodeManager_GetAvailableUpdates_Success(t *testing.T) {
	sampleOutput := "golang.go@0.40.0\nms-python.python@2023.20.0\n"

	mgr := NewVSCodeManager()
	mgr.exePath = "code"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stdout.Write([]byte(sampleOutput))
			return nil
		},
	}

	client := &http.Client{
		Transport: &mockTransport{
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				reqBody, _ := io.ReadAll(req.Body)
				var versionStr string
				if strings.Contains(string(reqBody), "golang.go") {
					versionStr = "0.41.0"
				} else {
					versionStr = "2023.20.0"
				}
				body := `{"results":[{"extensions":[{"versions":[{"version":"` + versionStr + `"}]}]}]}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(body)),
					Header:     make(http.Header),
				}, nil
			},
		},
	}
	mgr.SetHTTPClient(client)

	updates, warnings, err := mgr.GetAvailableUpdatesWithWarnings(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("expected 0 warnings, got %v", warnings)
	}
	if len(updates) != 1 || updates[0].Id != "golang.go" {
		t.Fatalf("expected 1 update for golang.go, got: %+v", updates)
	}
	if updates[0].Version != "0.40.0" || updates[0].AvailableVersion != "0.41.0" {
		t.Errorf("unexpected version change: %+v", updates[0])
	}
}

func TestVSCodeManager_OfflineMode(t *testing.T) {
	mgr := NewVSCodeManager()
	mgr.exePath = "code"
	mgr.SetOffline(true)
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stdout.Write([]byte("golang.go@0.40.0\n"))
			return nil
		},
	}

	updates, warnings, err := mgr.GetAvailableUpdatesWithWarnings(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 0 {
		t.Errorf("expected 0 updates in offline mode, got %d", len(updates))
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0].Error(), "offline mode") {
		t.Errorf("expected offline warning, got %v", warnings)
	}
}

func TestVSCodeManager_ListFailure(t *testing.T) {
	mgr := NewVSCodeManager()
	mgr.exePath = "code"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stderr.Write([]byte("fatal vscode error"))
			return errors.New("exit status 1")
		},
	}

	_, err := mgr.GetAvailableUpdates(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "fatal vscode error") {
		t.Errorf("expected error to contain stderr, got: %v", err)
	}
}

func TestVSCode_SkipsMarketplacePrereleaseAndSupportsOpenVSX(t *testing.T) {
	// 1. Marketplace Flags == 17 and skips PreRelease="true" Versions[0]
	var gotFlags int
	client := &http.Client{
		Transport: &mockTransport{
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				var q marketplaceQueryRequest
				_ = json.NewDecoder(req.Body).Decode(&q)
				gotFlags = q.Flags
				body := `{"results":[{"extensions":[{"versions":[` +
					`{"version":"2024.5.1000","properties":[{"key":"Microsoft.VisualStudio.Code.PreRelease","value":"true"}]},` +
					`{"version":"2024.4.0","properties":[{"key":"Microsoft.VisualStudio.Code.PreRelease","value":"false"}]}` +
					`]}]}]}`
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			},
		},
	}
	latest, err := fetchMarketplaceLatestVersion(context.Background(), client, "ms-python.python")
	if err != nil {
		t.Fatalf("fetchMarketplaceLatestVersion failed: %v", err)
	}
	if gotFlags != 17 {
		t.Errorf("expected Marketplace Flags=17, got %d", gotFlags)
	}
	if latest != "2024.4.0" {
		t.Errorf("expected stable version 2024.4.0 skipping pre-release, got %q", latest)
	}

	// 2. VSCodium routes through Open VSX API
	var openVSXHost string
	mgr := NewVSCodeManager()
	mgr.exePath = "codium"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("golang.go@0.41.0\n"))
			return nil
		},
	}
	mgr.SetHTTPClient(&http.Client{
		Transport: &mockTransport{
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				openVSXHost = req.URL.Host
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"version":"0.42.0","preRelease":false}`)),
				}, nil
			},
		},
	})
	updates, _, err := mgr.GetAvailableUpdatesWithWarnings(context.Background())
	if err != nil {
		t.Fatalf("GetAvailableUpdatesWithWarnings for codium failed: %v", err)
	}
	if openVSXHost != "open-vsx.org" {
		t.Errorf("expected Open VSX host for codium, got %q", openVSXHost)
	}
	if len(updates) != 1 || updates[0].AvailableVersion != "0.42.0" {
		t.Errorf("expected golang.go update to 0.42.0, got %+v", updates)
	}
}

func TestVSCodeManager_Version(t *testing.T) {
	mgr := NewVSCodeManager()
	mgr.exePath = "code"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("1.92.2\nfee1edb8d6d72a0ddff41e5f71a671c23ed924b9\nx64\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "1.92.2" {
		t.Fatalf("expected 1.92.2, got %q, %v", ver, err)
	}
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			return errors.New("exit status 1")
		},
	}
	if ver, err := mgr.Version(context.Background()); err == nil || ver != "unknown" {
		t.Errorf("expected unknown + error, got %q, %v", ver, err)
	}
}
