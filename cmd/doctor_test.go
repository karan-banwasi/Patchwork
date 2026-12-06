package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/pm"
)

func TestDoctorCmd(t *testing.T) {
	tmpCfg := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("PATCHWORK_CONFIG", tmpCfg)

	buf := new(bytes.Buffer)
	cmd := NewRootCmd()
	cmd.SetOut(buf)
	cmd.SetArgs([]string{"doctor"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error on doctor: %v", err)
	}
	out := buf.String()
	expectedManagers := []string{"Configuration:", "Package Managers:", "psresource", "npm", "dotnet", "uv", "cargo"}
	if runtime.GOOS == "windows" {
		expectedManagers = append(expectedManagers, "winget", "scoop", "choco")
	} else {
		expectedManagers = append(expectedManagers, "brew")
	}
	for _, expected := range expectedManagers {
		if !strings.Contains(out, expected) {
			t.Errorf("expected doctor output to contain %q, got:\n%s", expected, out)
		}
	}
}

func TestDoctorCmd_JSON(t *testing.T) {
	tmpCfg := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("PATCHWORK_CONFIG", tmpCfg)

	cfg := &config.Config{DisabledManagers: []string{"cargo"}}
	if err := cfg.SaveTo(tmpCfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	buf := new(bytes.Buffer)
	cmd := NewRootCmd()
	cmd.SetOut(buf)
	cmd.SetArgs([]string{"doctor", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error on doctor --json: %v", err)
	}

	var parsed doctorJSONOutput
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid doctor JSON: %v\n%s", err, buf.String())
	}
	if parsed.SchemaVersion != "1.0.0" {
		t.Errorf("expected schema_version 1.0.0, got %q", parsed.SchemaVersion)
	}
	if parsed.OS != runtime.GOOS || parsed.Arch != runtime.GOARCH {
		t.Errorf("unexpected os/arch: %s/%s", parsed.OS, parsed.Arch)
	}
	if len(parsed.Managers) == 0 {
		t.Errorf("expected managers in doctor JSON output")
	}
	foundCargoDisabled := false
	for _, m := range parsed.Managers {
		if m.Name == "cargo" && m.Disabled && m.Status == "Disabled (config)" {
			foundCargoDisabled = true
		}
	}
	if !foundCargoDisabled {
		t.Errorf("expected cargo to appear disabled in doctor JSON output: %+v", parsed.Managers)
	}
}

func TestCleanupCmd_UnknownManager(t *testing.T) {
	cmd := NewRootCmd()
	cmd.SetArgs([]string{"cleanup", "-m", "nonexistent-mgr"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "unknown package manager") {
		t.Fatalf("expected unknown package manager error, got: %v", err)
	}
}

func TestDoctorCmd_DisabledManager(t *testing.T) {
	tmpCfg := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("PATCHWORK_CONFIG", tmpCfg)

	cfg := &config.Config{
		DisabledManagers: []string{"cargo"},
	}
	if err := cfg.SaveTo(tmpCfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	buf := new(bytes.Buffer)
	cmd := NewRootCmd()
	cmd.SetOut(buf)
	cmd.SetArgs([]string{"doctor"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("doctor execute: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "Disabled (config)") {
		t.Errorf("expected doctor to show 'Disabled (config)' for disabled manager, got:\n%s", out)
	}
}

func TestCleanupCmd_DisabledManager(t *testing.T) {
	tmpCfg := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("PATCHWORK_CONFIG", tmpCfg)

	cfg := &config.Config{
		DisabledManagers: []string{"cargo"},
	}
	if err := cfg.SaveTo(tmpCfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	cmd := NewRootCmd()
	cmd.SetArgs([]string{"cleanup", "-m", "cargo"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "disabled in configuration") {
		t.Fatalf("expected disabled in configuration error, got: %v", err)
	}
}

func TestFindPWInstallationsOnPath_Duplicates(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	binName := "pw.exe"
	if runtime.GOOS != "windows" {
		binName = "pw"
	}
	_ = os.WriteFile(filepath.Join(dir1, binName), []byte("1"), 0755)
	_ = os.WriteFile(filepath.Join(dir2, binName), []byte("2"), 0755)

	pathEnv := dir1 + string(os.PathListSeparator) + dir2
	found := findPWInstallationsOnPath(pathEnv)
	if len(found) != 2 {
		t.Fatalf("expected 2 pw installations on PATH, got %d: %v", len(found), found)
	}
}

func TestDoctorCmd_WarnsOnDuplicatePWOnPath(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	binName := "pw.exe"
	if runtime.GOOS != "windows" {
		binName = "pw"
	}
	if err := os.WriteFile(filepath.Join(dir1, binName), []byte("1"), 0755); err != nil {
		t.Fatalf("failed to create dummy pw in dir1: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir2, binName), []byte("2"), 0755); err != nil {
		t.Fatalf("failed to create dummy pw in dir2: %v", err)
	}

	pathEnv := dir1 + string(os.PathListSeparator) + dir2
	t.Setenv("PATH", pathEnv)
	tmpCfg := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("PATCHWORK_CONFIG", tmpCfg)

	buf := new(bytes.Buffer)
	cmd := NewRootCmd()
	cmd.SetOut(buf)
	cmd.SetArgs([]string{"doctor"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error on doctor: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "Warning: Multiple pw installations found on PATH") {
		t.Errorf("expected warning about multiple pw installations, got: %s", out)
	}
}

func TestGetDefaultRegistry(t *testing.T) {
	reg, _ := getDefaultRegistry()
	names := reg.ManagerNames()
	for _, expected := range []string{"psresource", "npm", "dotnet", "uv", "cargo"} {
		if _, ok := reg.GetManager(expected); !ok {
			t.Errorf("expected registry to contain %s, got: %v", expected, names)
		}
	}

	foundPSResource := false
	for _, mgr := range crossPlatformManagers() {
		if mgr.Name() == "psresource" {
			foundPSResource = true
			break
		}
	}
	if !foundPSResource {
		t.Errorf("expected psresource to be registered in crossPlatformManagers()")
	}

	if runtime.GOOS == "windows" {
		for _, expected := range []string{"winget", "scoop", "choco"} {
			if _, ok := reg.GetManager(expected); !ok {
				t.Errorf("expected windows registry to contain %s, got: %v", expected, names)
			}
		}
		if _, ok := reg.GetManager("brew"); ok {
			t.Errorf("expected windows registry NOT to contain brew")
		}
	} else {
		if _, ok := reg.GetManager("brew"); !ok {
			t.Errorf("expected unix registry to contain brew, got: %v", names)
		}
		for _, excluded := range []string{"winget", "scoop", "choco"} {
			if _, ok := reg.GetManager(excluded); ok {
				t.Errorf("expected unix registry NOT to contain %s", excluded)
			}
		}
	}
}

func TestCompletion_FiltersDisabledAndManagerFlag(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.json")
	cachePath := filepath.Join(tmpDir, "cache.json")
	t.Setenv("PATCHWORK_CONFIG", cfgPath)
	t.Setenv("PATCHWORK_CACHE", cachePath)

	_ = os.WriteFile(cfgPath, []byte(`{"disabled_managers":["cargo"]}`), 0600)
	_ = config.SaveUpdateCache([]pm.PackageUpdate{
		{Id: "typescript", Name: "TypeScript", Version: "5.3", AvailableVersion: "5.4", ManagerName: "npm"},
		{Id: "Git.Git", Name: "Git", Version: "2.40", AvailableVersion: "2.41", ManagerName: "winget"},
	})

	mgrs, _ := completeManagerNames(nil, nil, "")
	for _, m := range mgrs {
		if m == "cargo" {
			t.Errorf("expected disabled cargo to be excluded from manager completions, got %v", mgrs)
		}
	}

	root := NewRootCmd()
	upCmd, _, err := root.Find([]string{"upgrade"})
	if err != nil {
		t.Fatal(err)
	}
	_ = upCmd.Flags().Set("manager", "npm")
	comps, _ := completeAvailablePackageIDs(upCmd, nil, "")
	if len(comps) != 1 || !strings.HasPrefix(comps[0], "typescript\t") {
		t.Errorf("expected only npm package completion when -m npm set, got %v", comps)
	}
}
