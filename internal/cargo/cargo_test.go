package cargo

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type mockTransport struct {
	roundTripFunc func(req *http.Request) (*http.Response, error)
}

func (m *mockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return m.roundTripFunc(req)
}

type mockRunner struct {
	runFunc func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error
}

func (m *mockRunner) Run(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if m.runFunc != nil {
		return m.runFunc(ctx, name, args, stdin, stdout, stderr)
	}
	return nil
}

func TestParseCargoInstallList(t *testing.T) {
	sample := `bat v0.24.0:
    bat.exe
ripgrep v14.1.0:
    rg.exe
my-local-tool v0.1.0 (C:\projects\my-local-tool):
    my-local-tool.exe
`
	crates := parseCargoInstallList(sample)
	if len(crates) != 2 {
		t.Fatalf("expected 2 crates.io packages (excluding local path crate), got %d", len(crates))
	}
	if crates[0].Id != "bat" || crates[0].Version != "0.24.0" {
		t.Errorf("unexpected crate[0]: %+v", crates[0])
	}
	if crates[1].Id != "ripgrep" || crates[1].Version != "14.1.0" {
		t.Errorf("unexpected crate[1]: %+v", crates[1])
	}
}

func TestCargo_ListFailurePropagatesError(t *testing.T) {
	binDir := t.TempDir()
	binName := "cargo"
	if runtime.GOOS == "windows" {
		binName = "cargo.exe"
	}
	if err := os.WriteFile(filepath.Join(binDir, binName), []byte(""), 0755); err != nil {
		t.Fatalf("failed to create dummy cargo: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	mgr := NewCargoManager()
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			if len(args) > 0 && args[0] == "install" {
				stderr.Write([]byte("cargo config corrupted"))
				return errors.New("exit status 1")
			}
			return nil
		},
	}

	_, _, err := mgr.GetAvailableUpdatesWithWarnings(context.Background())
	if err == nil {
		t.Fatalf("expected error when cargo install --list fails, got nil")
	}
	if !strings.Contains(err.Error(), "cargo config corrupted") {
		t.Errorf("expected error message to contain stderr output, got: %v", err)
	}
}

func TestCargo_DoesNotFallBackToPrereleaseNewestVersion(t *testing.T) {
	var requestedURL string
	mgr := NewCargoManager()
	mgr.SetHTTPClient(&http.Client{
		Transport: &mockTransport{
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				requestedURL = req.URL.String()
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"crate":{"max_stable_version":"","newest_version":"2.0.0-alpha.1"}}`)),
				}, nil
			},
		},
	})
	latest, err := fetchCratesIOLatestVersion(context.Background(), mgr.client, "my_crate")
	if err != nil {
		t.Fatalf("fetchCratesIOLatestVersion failed: %v", err)
	}
	if latest != "" {
		t.Errorf("expected empty latest when max_stable_version is empty, got %q", latest)
	}
	if requestedURL != "https://crates.io/api/v1/crates/my_crate" {
		t.Errorf("unexpected URL: %q", requestedURL)
	}
}

func TestCargoManager_Version(t *testing.T) {
	mgr := NewCargoManager()
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("cargo 1.80.0 (376290515 2024-07-16)\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "1.80.0 (376290515 2024-07-16)" {
		t.Fatalf("unexpected cargo version: %q, %v", ver, err)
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

func TestCargoManager_OfflineInstallFlags(t *testing.T) {
	var ran [][]string
	mgr := NewCargoManager()
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			ran = append(ran, args)
			return nil
		},
	}
	mgr.SetOffline(true)
	if err := mgr.UpgradePackage(context.Background(), "ripgrep"); err != nil {
		t.Fatalf("offline UpgradePackage failed: %v", err)
	}
	if err := mgr.InstallPackage(context.Background(), "fd-find", "10.0.0"); err != nil {
		t.Fatalf("offline InstallPackage failed: %v", err)
	}
	if len(ran) != 2 {
		t.Fatalf("expected 2 commands, got %d", len(ran))
	}
	for i, args := range ran {
		if !strings.Contains(strings.Join(args, " "), "--offline") {
			t.Errorf("expected --offline flag in cargo command %d, got: %v", i, args)
		}
	}
}

func TestCargoManager_BulkAndDetailed(t *testing.T) {
	var ran [][]string
	mgr := NewCargoManager()
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			ran = append(ran, append([]string(nil), args...))
			if len(args) > 2 {
				return errors.New("bulk failed")
			}
			if len(args) == 2 && args[1] == "bad-crate" {
				return errors.New("compile failed")
			}
			return nil
		},
	}

	results, err := mgr.UpgradePackagesDetailed(context.Background(), []string{"ripgrep", "bad-crate"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 2 || !results[0].Succeeded || results[1].Succeeded || results[1].Error == nil {
		t.Fatalf("unexpected detailed results: %+v", results)
	}
	if len(ran) != 3 {
		t.Errorf("expected 1 bulk + 2 single calls, got %v", ran)
	}
}
