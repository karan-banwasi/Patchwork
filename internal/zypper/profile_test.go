package zypper

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

type mockProfileRunner struct {
	ranArgs []string
	stdout  string
	stderr  string
	err     error
}

func (m *mockProfileRunner) Run(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	m.ranArgs = append([]string(nil), args...)
	if stdout != nil && m.stdout != "" {
		_, _ = stdout.Write([]byte(m.stdout))
	}
	if stderr != nil && m.stderr != "" {
		_, _ = stderr.Write([]byte(m.stderr))
	}
	return m.err
}

func TestZypper_ListInstalled(t *testing.T) {
	mock := &mockProfileRunner{
		stdout: "S | Repository | Name | Version | Arch\n--+------------+------+---------+-----\ni+ | Main | git | 2.45.0-1.1 | x86_64\ni | Main | curl | 8.7.1-1.1 | x86_64\n",
	}
	mgr := NewZypperManager()
	mgr.exePath = "/usr/bin/zypper"
	mgr.runner = mock

	pkgs, err := mgr.ListInstalled(context.Background())
	if err != nil {
		t.Fatalf("ListInstalled failed: %v", err)
	}
	if len(pkgs) != 2 {
		t.Fatalf("expected 2 packages, got %d", len(pkgs))
	}
	if pkgs[0].ID != "curl" || pkgs[0].Version != "8.7.1-1.1" {
		t.Errorf("unexpected pkg[0]: %+v", pkgs[0])
	}
}

func TestZypper_ListInstalled_Error(t *testing.T) {
	mgr := NewZypperManager()
	mgr.exePath = "/usr/bin/zypper"
	mgr.runner = &mockProfileRunner{err: errors.New("exit 1")}
	if _, err := mgr.ListInstalled(context.Background()); err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestZypper_InstallPackage(t *testing.T) {
	mock := &mockProfileRunner{}
	mgr := NewZypperManager()
	mgr.exePath = "/usr/bin/zypper"
	mgr.runner = mock

	if err := mgr.InstallPackage(context.Background(), "git", "2.45.0-1.1"); err != nil {
		t.Fatalf("InstallPackage failed: %v", err)
	}
	if !strings.Contains(strings.Join(mock.ranArgs, " "), "--non-interactive install git=2.45.0-1.1") {
		t.Errorf("unexpected args: %v", mock.ranArgs)
	}

	if err := mgr.InstallPackage(context.Background(), "-bad", ""); err == nil {
		t.Error("expected error for invalid ID")
	}
	if err := mgr.InstallPackage(context.Background(), "git", "--force"); err == nil {
		t.Error("expected error for flag injection in version")
	}
}

func TestZypper_MultiVersionAndExitCodes(t *testing.T) {
	pkgs := parseZypperInstalled("i | openSUSE | curl | 8.4.0-1.1 | x86_64\ni+ | openSUSE | curl | 8.10.0-1.1 | x86_64\n")
	if len(pkgs) != 1 || pkgs[0].Version != "8.10.0-1.1" {
		t.Fatalf("expected highest installed version 8.10.0-1.1, got %+v", pkgs)
	}

	mock := &mockProfileRunner{
		stdout: "i | openSUSE | curl | 8.10.0-1.1 | x86_64\n",
		err:    errors.New("exit status 106"),
	}
	mgr := NewZypperManager()
	mgr.exePath = "/usr/bin/zypper"
	mgr.runner = mock
	got, err := mgr.ListInstalled(context.Background())
	if err != nil || len(got) != 1 {
		t.Fatalf("expected exit 106 on ListInstalled to succeed, got %+v err=%v", got, err)
	}
	if !strings.Contains(strings.Join(mock.ranArgs, " "), "--no-refresh") {
		t.Errorf("expected --no-refresh on zypper ListInstalled: %v", mock.ranArgs)
	}

	mock.err = errors.New("exit status 102")
	if err := mgr.UpgradeTo(context.Background(), "curl", "8.10.0-1.1"); err != nil {
		t.Fatalf("expected exit 102 on UpgradeTo to succeed: %v", err)
	}
}
