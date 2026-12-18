package flatpak

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

type mockProfileRunner struct {
	calls   [][]string
	ranArgs []string
	stdout  string
	stderr  string
	err     error
}

func (m *mockProfileRunner) Run(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	m.ranArgs = append([]string(nil), args...)
	m.calls = append(m.calls, append([]string(nil), args...))
	if stdout != nil && m.stdout != "" {
		_, _ = stdout.Write([]byte(m.stdout))
	}
	if stderr != nil && m.stderr != "" {
		_, _ = stderr.Write([]byte(m.stderr))
	}
	return m.err
}

func TestFlatpak_ListInstalled(t *testing.T) {
	mock := &mockProfileRunner{
		stdout: "org.mozilla.firefox\tFirefox\t126.0\ncom.spotify.Client\tSpotify\t1.2.3\n",
	}
	mgr := NewFlatpakManager()
	mgr.exePath = "/usr/bin/flatpak"
	mgr.runner = mock

	pkgs, err := mgr.ListInstalled(context.Background())
	if err != nil {
		t.Fatalf("ListInstalled failed: %v", err)
	}
	if len(pkgs) != 2 {
		t.Fatalf("expected 2 packages, got %d", len(pkgs))
	}
	if pkgs[0].ID != "com.spotify.Client" || pkgs[0].Name != "Spotify" || pkgs[0].Version != "1.2.3" {
		t.Errorf("unexpected pkg[0]: %+v", pkgs[0])
	}
}

func TestFlatpak_ListInstalled_Error(t *testing.T) {
	mgr := NewFlatpakManager()
	mgr.exePath = "/usr/bin/flatpak"
	mgr.runner = &mockProfileRunner{err: errors.New("exit 1")}
	if _, err := mgr.ListInstalled(context.Background()); err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestFlatpak_InstallPackage(t *testing.T) {
	mock := &mockProfileRunner{}
	mgr := NewFlatpakManager()
	mgr.exePath = "/usr/bin/flatpak"
	mgr.runner = mock

	if err := mgr.InstallPackage(context.Background(), "org.mozilla.firefox", ""); err != nil {
		t.Fatalf("InstallPackage failed: %v", err)
	}
	if strings.Join(mock.ranArgs, " ") != "install -y org.mozilla.firefox" {
		t.Errorf("unexpected args: %v", mock.ranArgs)
	}

	var errBuf bytes.Buffer
	mgr.SetIO(nil, nil, &errBuf)
	if err := mgr.InstallPackage(context.Background(), "org.mozilla.firefox", "126.0"); err != nil {
		t.Fatalf("InstallPackage semver failed: %v", err)
	}
	if !strings.Contains(errBuf.String(), "versioned install (126.0) is not supported") {
		t.Errorf("expected warning for non-commit version, got: %q", errBuf.String())
	}

	errBuf.Reset()
	mock.calls = nil
	commit := strings.Repeat("a1b2c3d4", 8) // 64 hex chars
	if err := mgr.InstallPackage(context.Background(), "org.mozilla.firefox", commit); err != nil {
		t.Fatalf("InstallPackage commit failed: %v", err)
	}
	if errBuf.Len() != 0 {
		t.Errorf("unexpected warning for 64-char commit hash: %q", errBuf.String())
	}
	if len(mock.calls) != 2 || strings.Join(mock.calls[1], " ") != "update -y --commit="+commit+" org.mozilla.firefox" {
		t.Errorf("expected install + update --commit, got: %v", mock.calls)
	}

	if err := mgr.InstallPackage(context.Background(), "bad", ""); err == nil {
		t.Error("expected error for invalid Flatpak ID")
	}
	if err := mgr.InstallPackage(context.Background(), "org.mozilla.firefox", "--user"); err == nil {
		t.Error("expected error for flag injection in version")
	}
}

func TestFlatpak_ListInstalledPreservesEmptyVersionTrailingTab(t *testing.T) {
	pkgs := parseFlatpakInstalled("org.gnome.Runtime\tGNOME Runtime\t\norg.mozilla.firefox Mozilla Firefox 120.0\n")
	if len(pkgs) != 2 {
		t.Fatalf("expected 2 entries, got %d: %+v", len(pkgs), pkgs)
	}
	if pkgs[0].ID != "org.gnome.Runtime" || pkgs[0].Name != "GNOME Runtime" || pkgs[0].Version != "" {
		t.Errorf("expected empty version preserved cleanly, got %+v", pkgs[0])
	}
	if pkgs[1].ID != "org.mozilla.firefox" || pkgs[1].Name != "Mozilla Firefox" || pkgs[1].Version != "120.0" {
		t.Errorf("expected multi-word name and version parsed cleanly, got %+v", pkgs[1])
	}
}

func TestFlatpak_InstalledVersionsIncludesRuntimes(t *testing.T) {
	mock := &mockProfileRunner{stdout: "org.freedesktop.Platform\t24.08\norg.mozilla.firefox\t133.0\n"}
	mgr := NewFlatpakManager()
	mgr.exePath = "/usr/bin/flatpak"
	mgr.runner = mock

	vers, err := mgr.InstalledVersions(context.Background(), []pm.PackageUpdate{{Id: "org.freedesktop.Platform"}})
	if err != nil {
		t.Fatalf("InstalledVersions failed: %v", err)
	}
	if vers["org.freedesktop.Platform"] != "24.08" || vers["org.mozilla.firefox"] != "133.0" {
		t.Fatalf("unexpected versions: %+v", vers)
	}
	for _, a := range mock.ranArgs {
		if a == "--app" {
			t.Fatalf("InstalledVersions must not pass --app so runtimes are verified: %v", mock.ranArgs)
		}
	}
}
