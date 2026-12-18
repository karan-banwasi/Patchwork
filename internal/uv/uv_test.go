package uv

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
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

func TestParseUvToolList(t *testing.T) {
	sample := `ruff v0.6.1
- ruff.exe
httpie v3.2.2
- http.exe
- https.exe
black v24.4.2
- black.exe
`
	tools := parseUvToolList(sample)
	if len(tools) != 3 {
		t.Fatalf("expected 3 uv tools, got %d", len(tools))
	}
	if tools[0].Id != "ruff" || tools[0].Version != "0.6.1" {
		t.Errorf("unexpected tool[0]: %+v", tools[0])
	}
	if tools[1].Id != "httpie" || tools[1].Version != "3.2.2" {
		t.Errorf("unexpected tool[1]: %+v", tools[1])
	}
	if tools[2].Id != "black" || tools[2].Version != "24.4.2" {
		t.Errorf("unexpected tool[2]: %+v", tools[2])
	}
}

func TestUv_ListFailurePropagatesError(t *testing.T) {
	binDir := t.TempDir()
	binName := "uv"
	if runtime.GOOS == "windows" {
		binName = "uv.exe"
	}
	if err := os.WriteFile(filepath.Join(binDir, binName), []byte(""), 0755); err != nil {
		t.Fatalf("failed to create dummy uv: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	mgr := NewUvManager()
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			if len(args) > 0 && args[0] == "tool" && args[1] == "list" {
				stderr.Write([]byte("failed to parse environment"))
				return errors.New("exit status 1")
			}
			return nil
		},
	}

	_, _, err := mgr.GetAvailableUpdatesWithWarnings(context.Background())
	if err == nil {
		t.Fatalf("expected error when uv tool list fails, got nil")
	}
	if !strings.Contains(err.Error(), "failed to parse environment") {
		t.Errorf("expected error message to contain stderr output, got: %v", err)
	}
}

func TestUv_ParseToolListWithTrailingMetadata(t *testing.T) {
	out := "ruff v0.8.0 (Python 3.12.7)\n- ruff\nblack v24.10.0 [required: >=3.11]\n"
	tools := parseUvToolList(out)
	if len(tools) != 2 || tools[0].Id != "ruff" || tools[0].Version != "0.8.0" || tools[1].Id != "black" || tools[1].Version != "24.10.0" {
		t.Fatalf("expected annotated uv tools parsed cleanly, got %+v", tools)
	}
}

func TestUvManager_Version(t *testing.T) {
	mgr := NewUvManager()
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("uv 0.4.10\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "0.4.10" {
		t.Fatalf("expected 0.4.10, got %q, %v", ver, err)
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

func TestOfflineUpgradeArguments(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	m := NewUvManager()
	m.SetOffline(true)
	var calls [][]string
	m.runner = &mockRunner{runFunc: func(_ context.Context, _ string, args []string, _ io.Reader, _, _ io.Writer) error {
		calls = append(calls, append([]string(nil), args...))
		if !strings.Contains(strings.Join(args, " "), "--offline") {
			t.Errorf("missing --offline: %v", args)
		}
		return nil
	}}
	if err := m.UpgradePackage(t.Context(), "demo"); err != nil {
		t.Fatal(err)
	}
	if err := m.UpgradeTo(t.Context(), "demo", "1.2.3"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || len(calls[1]) < 3 || calls[1][0] != "tool" || calls[1][1] != "upgrade" || calls[1][2] != "demo==1.2.3" {
		t.Fatalf("expected UpgradeTo to use `uv tool upgrade demo==1.2.3 --offline`, got calls=%v", calls)
	}
}
