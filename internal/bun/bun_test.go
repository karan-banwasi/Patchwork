package bun

import (
	"bytes"
	"context"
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

func TestBunManager_BasicInfo(t *testing.T) {
	mgr := NewBunManager()
	if mgr.Name() != "bun" {
		t.Errorf("expected name bun, got %s", mgr.Name())
	}
	aliases := mgr.Aliases()
	if len(aliases) != 1 || aliases[0] != "bun-global" {
		t.Errorf("unexpected aliases: %v", aliases)
	}
	if err := mgr.ValidateID("prettier"); err != nil {
		t.Errorf("expected prettier to be valid ID, got: %v", err)
	}
	if err := mgr.ValidateID("@scope/tool"); err != nil {
		t.Errorf("expected @scope/tool to be valid ID, got: %v", err)
	}
	if !mgr.RequiresNetwork() {
		t.Errorf("expected bun to require network")
	}
}

func TestBunManager_Upgrade(t *testing.T) {
	var capturedArgs []string
	mgr := NewBunManager()
	mgr.exePath = "bun"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			capturedArgs = args
			return nil
		},
	}

	err := mgr.UpgradePackages(context.Background(), []string{"prettier", "typescript"})
	if err != nil {
		t.Fatalf("unexpected upgrade error: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "add -g prettier@latest typescript@latest") {
		t.Errorf("expected add -g with @latest, got: %v", capturedArgs)
	}
}

func TestBunManager_Cleanup(t *testing.T) {
	var capturedArgs []string
	mgr := NewBunManager()
	mgr.exePath = "bun"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			capturedArgs = args
			return nil
		},
	}

	var buf bytes.Buffer
	if err := mgr.Cleanup(context.Background(), &buf, &buf); err != nil {
		t.Fatalf("cleanup failed: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "pm cache rm") {
		t.Errorf("expected pm cache rm, got: %v", capturedArgs)
	}
}

func TestBunManager_GetAvailableUpdates_Success(t *testing.T) {
	sampleOutput := `/home/user/.bun/install/global
└── prettier@3.0.3
`
	mgr := NewBunManager()
	mgr.exePath = "bun"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stdout.Write([]byte(sampleOutput))
			return nil
		},
	}

	client := &http.Client{
		Transport: &mockTransport{
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				body := `{"version": "3.1.0"}`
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
	if len(updates) != 1 || updates[0].Id != "prettier" {
		t.Fatalf("expected 1 update for prettier, got: %+v", updates)
	}
	if updates[0].Version != "3.0.3" || updates[0].AvailableVersion != "3.1.0" {
		t.Errorf("unexpected version change: %+v", updates[0])
	}
}

func TestBunManager_OfflineMode(t *testing.T) {
	mgr := NewBunManager()
	mgr.exePath = "bun"
	mgr.SetOffline(true)
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stdout.Write([]byte("/home/user/.bun/install/global\n└── prettier@3.0.3\n"))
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

func TestBunManager_ListFailure(t *testing.T) {
	mgr := NewBunManager()
	mgr.exePath = "bun"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stderr.Write([]byte("failed to read global store"))
			return errors.New("exit status 1")
		},
	}

	_, err := mgr.GetAvailableUpdates(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "failed to read global store") {
		t.Errorf("expected error to contain stderr, got: %v", err)
	}
}

func TestBun_ScopedPackagesGlobalNameTildeAndEmptyStore(t *testing.T) {
	// 1. Parser accepts Windows root header, global-agent, @global/cli, and '~' packages
	winOutput := "C:\\Users\\test\\.bun\\install\\global node_modules (3)\r\n├── global-agent@3.0.0\r\n├── @global/cli@1.2.3\r\n└── pkg~extra@2.0.0\r\n"
	parsed, err := parseBunGlobalList(winOutput)
	if err != nil {
		t.Fatalf("parseBunGlobalList failed: %v", err)
	}
	if len(parsed) != 3 {
		t.Fatalf("expected 3 packages (not dropping 'global'), got %d: %+v", len(parsed), parsed)
	}

	// 2. fetchNpmLatestVersion queries /@scope%2Fpkg root doc and dist-tags.latest
	var gotURL, gotAccept string
	client := &http.Client{
		Transport: &mockTransport{
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				gotURL = req.URL.String()
				gotAccept = req.Header.Get("Accept")
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"dist-tags":{"latest":"1.9.4"}}`)),
				}, nil
			},
		},
	}
	latest, err := fetchNpmLatestVersion(context.Background(), client, "@biomejs/biome")
	if err != nil {
		t.Fatalf("fetchNpmLatestVersion failed: %v", err)
	}
	if latest != "1.9.4" {
		t.Errorf("expected latest 1.9.4, got %q", latest)
	}
	if gotURL != "https://registry.npmjs.org/@biomejs%2Fbiome" {
		t.Errorf("unexpected npm registry URL: %q", gotURL)
	}
	if gotAccept != "application/vnd.npm.install-v1+json" {
		t.Errorf("unexpected Accept header: %q", gotAccept)
	}

	// 3. Fresh install missing package.json returns empty slice without error
	mgr := NewBunManager()
	mgr.exePath = "bun"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stderr.Write([]byte("error: No package.json was found"))
			return errors.New("exit status 1")
		},
	}
	updates, warnings, err := mgr.GetAvailableUpdatesWithWarnings(context.Background())
	if err != nil || len(updates) != 0 || len(warnings) != 0 {
		t.Errorf("expected empty updates with no error on missing package.json, got updates=%v warnings=%v err=%v", updates, warnings, err)
	}
}

func TestBunManager_Version(t *testing.T) {
	mgr := NewBunManager()
	mgr.exePath = "bun"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("1.1.20\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "1.1.20" {
		t.Fatalf("expected 1.1.20, got %q, %v", ver, err)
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

func TestBun_ParseGlobalListStripsANSI(t *testing.T) {
	out := "\x1b[36m/home/user/.bun/install/global\x1b[0m (1)\n\x1b[32m├── \x1b[0m\x1b[1mtypescript\x1b[0m@\x1b[33m5.6.2\x1b[0m\n"
	pkgs, err := parseBunGlobalList(out)
	if err != nil {
		t.Fatalf("parseBunGlobalList failed: %v", err)
	}
	if len(pkgs) != 1 || pkgs[0].Id != "typescript" || pkgs[0].Version != "5.6.2" {
		t.Fatalf("expected typescript@5.6.2 after ANSI stripping, got %+v", pkgs)
	}
}
