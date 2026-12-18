//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	e2eBinPath         string
	e2eExpectedVersion string
	e2eSkipLive        bool
)

func TestMain(m *testing.M) {
	os.Exit(runMain(m))
}

func runMain(m *testing.M) int {
	e2eSkipLive = isTruthy(os.Getenv("PATCHWORK_E2E_SKIP_LIVE"))
	e2eExpectedVersion = strings.TrimSpace(os.Getenv("PATCHWORK_E2E_EXPECTED_VERSION"))

	if customBin := strings.TrimSpace(os.Getenv("PATCHWORK_E2E_BIN")); customBin != "" {
		absBin, err := filepath.Abs(customBin)
		if err != nil {
			println("failed to resolve PATCHWORK_E2E_BIN:", err.Error())
			return 1
		}
		info, err := os.Stat(absBin)
		if err != nil || info.IsDir() {
			println("invalid PATCHWORK_E2E_BIN:", absBin)
			return 1
		}
		e2eBinPath = absBin
	} else {
		tmpDir, err := os.MkdirTemp("", "patchwork-e2e-bin-*")
		if err != nil {
			println("failed to create temp dir:", err.Error())
			return 1
		}
		defer os.RemoveAll(tmpDir)

		binName := "pw"
		if runtime.GOOS == "windows" {
			binName = "pw.exe"
		}
		outBin := filepath.Join(tmpDir, binName)

		repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
		if err != nil {
			println("failed to resolve repo root:", err.Error())
			return 1
		}

		if e2eExpectedVersion == "" {
			e2eExpectedVersion = "v0.0.0-e2e"
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()

		ldflags := "-s -w -X github.com/karan-banwasi/patchwork/cmd.version=" + e2eExpectedVersion
		buildCmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-ldflags", ldflags, "-o", outBin, ".")
		buildCmd.Dir = repoRoot
		buildCmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		if out, err := buildCmd.CombinedOutput(); err != nil {
			println("failed to build pw binary for e2e:", err.Error())
			println(string(out))
			return 1
		}
		e2eBinPath = outBin
	}

	return m.Run()
}

func isTruthy(v string) bool {
	s := strings.TrimSpace(v)
	return s == "1" || strings.EqualFold(s, "true")
}

type testEnv struct {
	dir                 string
	configPath          string
	cachePath           string
	historyPath         string
	schedulePath        string
	selfUpdateCachePath string
	binDir              string
	disableUpdateCheck  bool
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	return &testEnv{
		dir:                 dir,
		configPath:          filepath.Join(dir, "config.json"),
		cachePath:           filepath.Join(dir, "updates-cache.json"),
		historyPath:         filepath.Join(dir, "history.jsonl"),
		schedulePath:        filepath.Join(dir, "schedule.json"),
		selfUpdateCachePath: filepath.Join(dir, "selfupdate-cache.json"),
		binDir:              filepath.Dir(e2eBinPath),
		disableUpdateCheck:  true,
	}
}

func buildChildEnv(env *testEnv, extraEnv map[string]string) []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+len(extraEnv)+10)

	extraLower := make(map[string]bool, len(extraEnv))
	for k := range extraEnv {
		extraLower[strings.ToLower(k)] = true
	}

	pathKey := "PATH"
	existingPath := ""
	pathSeen := false

	for _, entry := range base {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(k)
		if strings.HasPrefix(upper, "PATCHWORK_") || upper == "CI" || upper == "DO_NOT_TRACK" {
			continue
		}
		if strings.EqualFold(k, "PATH") {
			pathKey = k
			existingPath = v
			pathSeen = true
			continue
		}
		if extraLower[strings.ToLower(k)] {
			continue
		}
		out = append(out, entry)
	}

	newPath := env.binDir
	if pathSeen && existingPath != "" {
		newPath = env.binDir + string(os.PathListSeparator) + existingPath
	}
	out = append(out, pathKey+"="+newPath)

	defaults := map[string]string{
		"PATCHWORK_CONFIG":           env.configPath,
		"PATCHWORK_CACHE":            env.cachePath,
		"PATCHWORK_HISTORY":          env.historyPath,
		"PATCHWORK_SCHEDULE_STATE":   env.schedulePath,
		"PATCHWORK_SELFUPDATE_CACHE": env.selfUpdateCachePath,
	}
	if env.disableUpdateCheck {
		defaults["PATCHWORK_NO_UPDATE_CHECK"] = "1"
	}

	for k, v := range defaults {
		if extraLower[strings.ToLower(k)] {
			continue
		}
		out = append(out, k+"="+v)
	}
	for k, v := range extraEnv {
		out = append(out, k+"="+v)
	}
	return out
}

func runPW(t *testing.T, env *testEnv, extraEnv map[string]string, stdin string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), e2eBinPath, args...)
	cmd.Env = buildChildEnv(env, extraEnv)
	cmd.Stdin = strings.NewReader(stdin)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err == nil {
		return stdout.String(), stderr.String(), 0
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return stdout.String(), stderr.String(), exitErr.ExitCode()
	}

	t.Fatalf("failed to run %q with args %v: %v\nstdout:\n%s\nstderr:\n%s", e2eBinPath, args, err, stdout.String(), stderr.String())
	return "", "", -1
}

func mustRunPW(t *testing.T, env *testEnv, args ...string) (string, string) {
	t.Helper()
	return mustRunPWWithEnv(t, env, nil, "", args...)
}

func mustRunPWWithEnv(t *testing.T, env *testEnv, extraEnv map[string]string, stdin string, args ...string) (string, string) {
	t.Helper()
	stdout, stderr, code := runPW(t, env, extraEnv, stdin, args...)
	if code != 0 {
		t.Fatalf("pw %v exited with %d (want 0)\nstdout:\n%s\nstderr:\n%s", args, code, stdout, stderr)
	}
	return stdout, stderr
}

func mustUnmarshalJSON[T any](t *testing.T, raw string, label string) T {
	t.Helper()
	var out T
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("failed to parse %s JSON: %v\nraw:\n%s", label, err, raw)
	}
	return out
}

type versionJSON struct {
	SchemaVersion string `json:"schema_version"`
	Version       string `json:"version"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	GoVersion     string `json:"go_version"`
}

type doctorManagerJSON struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Available  bool   `json:"available"`
	Disabled   bool   `json:"disabled"`
	Version    string `json:"version"`
	Executable string `json:"executable"`
}

type doctorJSON struct {
	SchemaVersion string `json:"schema_version"`
	Version       string `json:"version"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	GoVersion     string `json:"go_version"`
	Config        struct {
		ConfigFile     string   `json:"config_file"`
		UpdateCache    string   `json:"update_cache"`
		PinnedPackages int      `json:"pinned_packages"`
		PathBinaries   []string `json:"path_binaries"`
		Warnings       []string `json:"warnings"`
	} `json:"config"`
	Managers []doctorManagerJSON `json:"managers"`
}

type checkUpdateJSON struct {
	Name             string `json:"name"`
	ID               string `json:"id"`
	Version          string `json:"version"`
	AvailableVersion string `json:"available_version"`
	Manager          string `json:"manager"`
}

type checkJSON struct {
	SchemaVersion string            `json:"schema_version"`
	Updates       []checkUpdateJSON `json:"updates"`
	Count         int               `json:"count"`
	PinnedSkipped int               `json:"pinned_skipped"`
	PolicySkipped int               `json:"policy_skipped"`
}

type upgradeResultJSON struct {
	Package struct {
		Name             string `json:"name"`
		ID               string `json:"id"`
		Version          string `json:"version"`
		AvailableVersion string `json:"available_version"`
		Manager          string `json:"manager"`
	} `json:"package"`
	Status     string  `json:"status"`
	DurationMs int64   `json:"duration_ms"`
	Duration   string  `json:"duration"`
	Error      *string `json:"error"`
}

type upgradeSummaryJSON struct {
	SchemaVersion string              `json:"schema_version"`
	DryRun        bool                `json:"dry_run"`
	Total         int                 `json:"total"`
	Succeeded     int                 `json:"succeeded"`
	Failed        int                 `json:"failed"`
	Skipped       int                 `json:"skipped"`
	Results       []upgradeResultJSON `json:"results"`
}

type pinnedEntryJSON struct {
	Raw       string `json:"raw"`
	ID        string `json:"id"`
	Manager   string `json:"manager"`
	Version   string `json:"version"`
	Reason    string `json:"reason"`
	ExpiresAt string `json:"expires_at"`
	Expired   bool   `json:"expired"`
}

type pinnedJSON struct {
	SchemaVersion  string            `json:"schema_version"`
	Count          int               `json:"count"`
	PinnedPackages []pinnedEntryJSON `json:"pinned_packages"`
}

type historyItemJSON struct {
	Name        string `json:"name"`
	ID          string `json:"id"`
	Manager     string `json:"manager"`
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
	Status      string `json:"status"`
}

type historyEntryJSON struct {
	SchemaVersion string            `json:"schema_version"`
	RunID         string            `json:"run_id"`
	Mode          string            `json:"mode"`
	ManagerFilter string            `json:"manager_filter"`
	Items         []historyItemJSON `json:"items"`
	Succeeded     int               `json:"succeeded"`
	Failed        int               `json:"failed"`
	Skipped       int               `json:"skipped"`
}

type historyJSON struct {
	SchemaVersion string             `json:"schema_version"`
	Count         int                `json:"count"`
	Entries       []historyEntryJSON `json:"entries"`
}

type historyClearJSON struct {
	SchemaVersion string `json:"schema_version"`
	Cleared       bool   `json:"cleared"`
}

type scheduleStatusJSON struct {
	SchemaVersion string `json:"schema_version"`
	Enabled       bool   `json:"enabled"`
	Registered    bool   `json:"registered"`
	StatePath     string `json:"state_path"`
}

type exportJSON struct {
	SchemaVersion string `json:"schema_version"`
	CreatedAt     string `json:"created_at"`
	Packages      []struct {
		Manager string `json:"manager"`
		ID      string `json:"id"`
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"packages"`
	Pins []struct {
		ID      string `json:"id"`
		Manager string `json:"manager"`
		Reason  string `json:"reason"`
	} `json:"pins"`
}

type importJSON struct {
	SchemaVersion string `json:"schema_version"`
	DryRun        bool   `json:"dry_run"`
	Results       []struct {
		Manager string `json:"manager"`
		ID      string `json:"id"`
		Status  string `json:"status"`
		Error   string `json:"error"`
	} `json:"results"`
	PinsRestored int `json:"pins_restored"`
	Summary      struct {
		Total        int `json:"total"`
		Installed    int `json:"installed"`
		Skipped      int `json:"skipped"`
		Failed       int `json:"failed"`
		WouldInstall int `json:"would_install"`
	} `json:"summary"`
}

type selfUpdateCheckJSON struct {
	SchemaVersion   string `json:"schema_version"`
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	UpdateAvailable bool   `json:"update_available"`
	Channel         string `json:"channel"`
	ReleaseURL      string `json:"release_url"`
}

func discoverAvailableManagers(t *testing.T, env *testEnv) []doctorManagerJSON {
	t.Helper()
	stdout, _ := mustRunPW(t, env, "doctor", "--json")
	parsed := mustUnmarshalJSON[doctorJSON](t, stdout, "doctor")
	return parsed.Managers
}

func pickSafeAvailableManager(managers []doctorManagerJSON) string {
	preferred := []string{
		"npm", "apt", "brew", "choco", "cargo", "gem",
		"dotnet", "pipx", "uv", "scoop", "winget",
		"dnf", "pacman", "zypper", "pnpm", "bun", "psresource",
	}
	avail := make(map[string]bool, len(managers))
	for _, m := range managers {
		if m.Available && !m.Disabled {
			avail[strings.ToLower(m.Name)] = true
		}
	}
	for _, candidate := range preferred {
		if avail[candidate] {
			return candidate
		}
	}
	return ""
}

func TestCLI_HelpAndVersion(t *testing.T) {
	env := newTestEnv(t)

	helpOut, _ := mustRunPW(t, env, "--help")
	if !strings.Contains(helpOut, "Patchwork") {
		t.Errorf("expected --help output to contain 'Patchwork', got:\n%s", helpOut)
	}
	for _, sub := range []string{
		"check", "upgrade", "doctor", "pin", "unpin", "pinned",
		"config", "history", "rollback", "export", "import",
		"completion", "self-update", "schedule", "cleanup", "version",
	} {
		if !strings.Contains(helpOut, sub) {
			t.Errorf("expected --help output to list subcommand %q", sub)
		}
	}

	verOut, _ := mustRunPW(t, env, "version")
	for _, expected := range []string{runtime.GOOS, runtime.GOARCH} {
		if !strings.Contains(verOut, expected) {
			t.Errorf("expected 'pw version' output to contain %q, got: %s", expected, verOut)
		}
	}
	if e2eExpectedVersion != "" && !strings.Contains(verOut, e2eExpectedVersion) {
		t.Errorf("expected 'pw version' output to contain %q, got: %s", e2eExpectedVersion, verOut)
	}

	flagVerOut, _ := mustRunPW(t, env, "--version")
	if e2eExpectedVersion != "" && !strings.Contains(flagVerOut, e2eExpectedVersion) {
		t.Errorf("expected 'pw --version' output to contain %q, got: %s", e2eExpectedVersion, flagVerOut)
	}

	jsonOut, jsonErr := mustRunPW(t, env, "version", "--json")
	if strings.TrimSpace(jsonErr) != "" {
		t.Errorf("expected empty stderr for 'pw version --json', got: %s", jsonErr)
	}
	v := mustUnmarshalJSON[versionJSON](t, jsonOut, "version")
	if v.SchemaVersion != "1.0.0" {
		t.Errorf("expected schema_version 1.0.0, got %q", v.SchemaVersion)
	}
	if v.OS != runtime.GOOS || v.Arch != runtime.GOARCH {
		t.Errorf("unexpected os/arch %s/%s", v.OS, v.Arch)
	}
	if v.GoVersion == "" {
		t.Errorf("expected non-empty go_version")
	}
	if e2eExpectedVersion != "" && v.Version != e2eExpectedVersion {
		t.Errorf("expected version %q, got %q", e2eExpectedVersion, v.Version)
	} else if v.Version == "" {
		t.Errorf("expected non-empty version")
	}
}

func TestCLI_Doctor(t *testing.T) {
	env := newTestEnv(t)

	out, _ := mustRunPW(t, env, "doctor")
	expected := []string{"Configuration:", "Package Managers:", "npm", "cargo", "dotnet", "uv", "psresource"}
	switch runtime.GOOS {
	case "windows":
		expected = append(expected, "winget", "scoop", "choco")
	case "darwin":
		expected = append(expected, "brew")
	case "linux":
		expected = append(expected, "brew", "apt")
	}
	for _, want := range expected {
		if !strings.Contains(out, want) {
			t.Errorf("expected doctor output to contain %q, got:\n%s", want, out)
		}
	}

	jsonOut, _ := mustRunPW(t, env, "doctor", "--json")
	parsed := mustUnmarshalJSON[doctorJSON](t, jsonOut, "doctor")
	if parsed.SchemaVersion != "1.0.0" {
		t.Errorf("expected schema_version 1.0.0, got %q", parsed.SchemaVersion)
	}
	if parsed.OS != runtime.GOOS || parsed.Arch != runtime.GOARCH {
		t.Errorf("unexpected os/arch %s/%s", parsed.OS, parsed.Arch)
	}
	if parsed.Config.ConfigFile != env.configPath {
		t.Errorf("expected config.config_file %q, got %q", env.configPath, parsed.Config.ConfigFile)
	}
	if len(parsed.Managers) == 0 {
		t.Fatalf("expected non-empty managers list in doctor JSON")
	}

	base := filepath.Base(e2eBinPath)
	if base == "pw" || base == "pw.exe" {
		if len(parsed.Config.PathBinaries) == 0 {
			t.Errorf("expected path_binaries to include %q, got empty", e2eBinPath)
		}
	}

	if !e2eSkipLive {
		var availNames []string
		for _, m := range parsed.Managers {
			if m.Available {
				availNames = append(availNames, m.Name+"("+m.Version+" @ "+m.Executable+")")
			}
		}
		if len(availNames) == 0 {
			t.Fatalf("expected at least one available package manager on host")
		}
		t.Logf("Detected %d available package manager(s): %s", len(availNames), strings.Join(availNames, ", "))
	}
}

func TestCLI_ConfigRoundTrip(t *testing.T) {
	env := newTestEnv(t)

	mustRunPW(t, env, "config", "set", "defaults.level", "minor")
	gotLevel, _ := mustRunPW(t, env, "config", "get", "defaults.level")
	if strings.TrimSpace(gotLevel) != "minor" {
		t.Errorf("expected defaults.level 'minor', got %q", strings.TrimSpace(gotLevel))
	}

	mustRunPW(t, env, "config", "set", "defaults.timeout", "45s")
	mustRunPW(t, env, "config", "set", "defaults.no_refresh", "true")
	mustRunPW(t, env, "config", "set", "disabled_managers", "cargo")

	for _, sub := range []string{"list", "show"} {
		listOut, _ := mustRunPW(t, env, "config", sub)
		cfg := mustUnmarshalJSON[struct {
			DisabledManagers []string `json:"disabled_managers"`
			Defaults         struct {
				Timeout   string `json:"timeout"`
				NoRefresh *bool  `json:"no_refresh"`
				Level     string `json:"level"`
			} `json:"defaults"`
		}](t, listOut, "config "+sub)
		if cfg.Defaults.Level != "minor" {
			t.Errorf("config %s: expected defaults.level 'minor', got %q", sub, cfg.Defaults.Level)
		}
		if cfg.Defaults.Timeout != "45s" {
			t.Errorf("config %s: expected defaults.timeout '45s', got %q", sub, cfg.Defaults.Timeout)
		}
		if cfg.Defaults.NoRefresh == nil || !*cfg.Defaults.NoRefresh {
			t.Errorf("config %s: expected defaults.no_refresh true, got %v", sub, cfg.Defaults.NoRefresh)
		}
		if !slices.Contains(cfg.DisabledManagers, "cargo") {
			t.Errorf("config %s: expected disabled_managers to contain 'cargo', got %v", sub, cfg.DisabledManagers)
		}
	}

	docOut, _ := mustRunPW(t, env, "doctor", "--json")
	doc := mustUnmarshalJSON[doctorJSON](t, docOut, "doctor")
	foundCargoDisabled := false
	for _, m := range doc.Managers {
		if m.Name == "cargo" {
			if !m.Disabled || m.Status != "Disabled (config)" {
				t.Errorf("expected cargo to be disabled with status 'Disabled (config)', got %+v", m)
			}
			foundCargoDisabled = true
		}
	}
	if !foundCargoDisabled {
		t.Errorf("expected cargo in doctor managers output")
	}

	cleanupOut, cleanupErr, cleanupCode := runPW(t, env, nil, "", "cleanup", "-m", "cargo")
	if cleanupCode != 1 {
		t.Errorf("expected cleanup -m cargo when disabled to exit 1, got %d", cleanupCode)
	}
	if !strings.Contains(cleanupOut+cleanupErr, "disabled in configuration") {
		t.Errorf("expected disabled in configuration message, got stdout=%q stderr=%q", cleanupOut, cleanupErr)
	}

	mustRunPW(t, env, "config", "unset", "defaults.level")
	afterUnset, _ := mustRunPW(t, env, "config", "get", "defaults.level")
	if strings.TrimSpace(afterUnset) != "<not set>" {
		t.Errorf("expected '<not set>' after unset, got %q", strings.TrimSpace(afterUnset))
	}
	mustRunPW(t, env, "config", "unset", "disabled_managers")

	_, _, badLevelCode := runPW(t, env, nil, "", "config", "set", "defaults.level", "invalid-level")
	if badLevelCode != 1 {
		t.Errorf("expected exit 1 for invalid defaults.level, got %d", badLevelCode)
	}
	_, _, badKeyCode := runPW(t, env, nil, "", "config", "get", "unknown.key")
	if badKeyCode != 1 {
		t.Errorf("expected exit 1 for unknown config key, got %d", badKeyCode)
	}
}

func TestCLI_PinRoundTrip(t *testing.T) {
	env := newTestEnv(t)

	mustRunPW(t, env, "pin", "npm:lodash", "--version", "<5.0.0", "--reason", "e2e hold", "--expires", "30d")
	mustRunPW(t, env, "pin", "global-e2e-pkg")

	pinnedText, _ := mustRunPW(t, env, "pinned")
	if !strings.Contains(pinnedText, "lodash") || !strings.Contains(pinnedText, "global-e2e-pkg") {
		t.Errorf("expected pinned text to include both pins, got:\n%s", pinnedText)
	}

	pinnedRaw, _ := mustRunPW(t, env, "pinned", "--json")
	parsed := mustUnmarshalJSON[pinnedJSON](t, pinnedRaw, "pinned")
	if parsed.SchemaVersion != "1.0.0" {
		t.Errorf("expected schema_version 1.0.0, got %q", parsed.SchemaVersion)
	}
	if parsed.Count != 2 || len(parsed.PinnedPackages) != 2 {
		t.Fatalf("expected 2 pinned packages, got count=%d len=%d", parsed.Count, len(parsed.PinnedPackages))
	}

	foundLodash := false
	for _, p := range parsed.PinnedPackages {
		if p.Manager == "npm" && p.ID == "lodash" {
			foundLodash = true
			if p.Version != "<5.0.0" || p.Reason != "e2e hold" || p.ExpiresAt == "" || p.Expired {
				t.Errorf("unexpected lodash pin metadata: %+v", p)
			}
		}
	}
	if !foundLodash {
		t.Errorf("expected npm:lodash pin entry in %+v", parsed.PinnedPackages)
	}

	mustRunPW(t, env, "unpin", "npm:lodash", "global-e2e-pkg")

	afterUnpinRaw, _ := mustRunPW(t, env, "pinned", "--json")
	afterUnpin := mustUnmarshalJSON[pinnedJSON](t, afterUnpinRaw, "pinned after unpin")
	if afterUnpin.Count != 0 || len(afterUnpin.PinnedPackages) != 0 {
		t.Errorf("expected 0 pinned packages after unpin, got count=%d len=%d", afterUnpin.Count, len(afterUnpin.PinnedPackages))
	}

	_, _, badPinCode := runPW(t, env, nil, "", "pin", "badpkg", "--version", "not-a-semver")
	if badPinCode != 1 {
		t.Errorf("expected exit 1 for invalid pin semver constraint, got %d", badPinCode)
	}

	_, _, missingUnpinCode := runPW(t, env, nil, "", "unpin", "not-pinned-pkg")
	if missingUnpinCode != 1 {
		t.Errorf("expected exit 1 for unpinning missing package, got %d", missingUnpinCode)
	}
}

func TestCLI_Completion(t *testing.T) {
	env := newTestEnv(t)

	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		out, _ := mustRunPW(t, env, "completion", shell)
		if len(out) <= 100 || !strings.Contains(out, "pw") {
			t.Errorf("unexpected completion script for %s (len=%d)", shell, len(out))
		}
	}

	_, _, badShellCode := runPW(t, env, nil, "", "completion", "tcsh")
	if badShellCode != 1 {
		t.Errorf("expected exit 1 for unsupported shell tcsh, got %d", badShellCode)
	}

	compOut, _ := mustRunPW(t, env, "__complete", "check", "-m", "")
	for _, want := range []string{"npm", "cargo"} {
		if !strings.Contains(compOut, want) {
			t.Errorf("expected __complete output to contain %q, got:\n%s", want, compOut)
		}
	}
}

func TestCLI_HistoryAndScheduleStatus(t *testing.T) {
	env := newTestEnv(t)

	mustRunPW(t, env, "history")

	histRaw, _ := mustRunPW(t, env, "history", "--json")
	hist := mustUnmarshalJSON[historyJSON](t, histRaw, "history")
	if hist.SchemaVersion != "1.0.0" || hist.Count != 0 || len(hist.Entries) != 0 {
		t.Errorf("expected empty history JSON, got %+v", hist)
	}

	clearRaw, _ := mustRunPW(t, env, "history", "--clear", "--json")
	cleared := mustUnmarshalJSON[historyClearJSON](t, clearRaw, "history --clear")
	if cleared.SchemaVersion != "1.0.0" || !cleared.Cleared {
		t.Errorf("expected cleared=true, got %+v", cleared)
	}

	_, _, conflictCode := runPW(t, env, nil, "", "history", "--clear", "--limit", "5")
	if conflictCode != 1 {
		t.Errorf("expected exit 1 for history --clear --limit 5, got %d", conflictCode)
	}

	mustRunPW(t, env, "schedule", "status")

	schedRaw, _ := mustRunPW(t, env, "schedule", "status", "--json")
	sched := mustUnmarshalJSON[scheduleStatusJSON](t, schedRaw, "schedule status")
	if sched.SchemaVersion != "1.0.0" || sched.Enabled || sched.StatePath != env.schedulePath {
		t.Errorf("unexpected schedule status JSON: %+v (want state_path=%q)", sched, env.schedulePath)
	}

	barOut, _ := mustRunPW(t, env, "schedule", "status", "--bar")
	if strings.TrimSpace(barOut) != "pw: not checked" {
		t.Errorf("expected 'pw: not checked' on stdout for schedule status --bar, got %q", barOut)
	}
}

func TestCLI_ExitCodesAndErrorPaths(t *testing.T) {
	env := newTestEnv(t)

	cases := []struct {
		name string
		args []string
	}{
		{name: "unknown flag", args: []string{"--nonexistent-flag"}},
		{name: "unknown command", args: []string{"definitely-not-a-command"}},
		{name: "check unknown manager", args: []string{"check", "-m", "nonexistent-pm"}},
		{name: "cleanup unknown manager", args: []string{"cleanup", "-m", "nonexistent-pm"}},
		{name: "upgrade all with package id", args: []string{"upgrade", "--all", "somepkg"}},
		{name: "upgrade json without target", args: []string{"upgrade", "--json"}},
		{name: "config edit non-interactive", args: []string{"config", "edit"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, code := runPW(t, env, nil, "", tc.args...)
			if code != 1 {
				t.Errorf("expected exit code 1 for %v, got %d", tc.args, code)
			}
		})
	}

	suOut, suErr, suCode := runPW(t, env, nil, "", "self-update", "--check", "--offline")
	if suCode != 1 {
		t.Errorf("expected exit code 1 for self-update --check --offline, got %d", suCode)
	}
	if !strings.Contains(strings.ToLower(suOut+suErr), "offline") {
		t.Errorf("expected offline message, got stdout=%q stderr=%q", suOut, suErr)
	}

	corruptEnv := newTestEnv(t)
	if err := os.WriteFile(corruptEnv.configPath, []byte("{not valid json"), 0600); err != nil {
		t.Fatalf("write corrupt config: %v", err)
	}

	_, _, docCode := runPW(t, corruptEnv, nil, "", "doctor")
	if docCode != 1 {
		t.Errorf("expected doctor to fail closed (exit 1) on corrupt config, got %d", docCode)
	}
	_, _, chkCode := runPW(t, corruptEnv, nil, "", "check", "--offline")
	if chkCode != 1 {
		t.Errorf("expected check --offline to fail closed (exit 1) on corrupt config, got %d", chkCode)
	}
}

func TestCLI_PassiveUpdateNotice(t *testing.T) {
	env := newTestEnv(t)

	verRaw, _ := mustRunPW(t, env, "version", "--json")
	ver := mustUnmarshalJSON[versionJSON](t, verRaw, "version")
	if ver.Version == "" || ver.Version == "dev" {
		t.Skip("passive update notice is suppressed for dev builds")
	}

	cachePayload := map[string]string{
		"checked_at":     time.Now().UTC().Format(time.RFC3339),
		"latest_version": "v99.99.99",
		"channel":        "stable",
		"release_url":    "https://github.com/karan-banwasi/Patchwork/releases/tag/v99.99.99",
	}
	rawCache, err := json.Marshal(cachePayload)
	if err != nil {
		t.Fatalf("marshal selfupdate cache: %v", err)
	}
	if err := os.WriteFile(env.selfUpdateCachePath, rawCache, 0600); err != nil {
		t.Fatalf("write selfupdate cache: %v", err)
	}

	env.disableUpdateCheck = false

	_, stderrNotice, code := runPW(t, env, nil, "", "pinned")
	if code != 0 {
		t.Fatalf("expected pw pinned to exit 0, got %d (stderr: %s)", code, stderrNotice)
	}
	if !strings.Contains(stderrNotice, "v99.99.99") || !strings.Contains(stderrNotice, "pw self-update") {
		t.Errorf("expected passive update notice on stderr, got:\n%s", stderrNotice)
	}

	for _, optOut := range []map[string]string{{"CI": "true"}, {"DO_NOT_TRACK": "1"}} {
		_, optOutErr, optOutCode := runPW(t, env, optOut, "", "pinned")
		if optOutCode != 0 {
			t.Fatalf("expected pw pinned with %v to exit 0, got %d (stderr: %s)", optOut, optOutCode, optOutErr)
		}
		if strings.Contains(optOutErr, "v99.99.99") {
			t.Errorf("expected passive notice suppressed with %v, got stderr=%q", optOut, optOutErr)
		}
	}

	jsonOut, jsonErr, jsonCode := runPW(t, env, nil, "", "pinned", "--json")
	if jsonCode != 0 {
		t.Fatalf("expected pw pinned --json to exit 0, got %d (stderr: %s)", jsonCode, jsonErr)
	}
	parsed := mustUnmarshalJSON[pinnedJSON](t, jsonOut, "pinned --json")
	if parsed.SchemaVersion != "1.0.0" {
		t.Errorf("expected schema_version 1.0.0, got %q", parsed.SchemaVersion)
	}
	if strings.Contains(jsonOut+jsonErr, "v99.99.99") {
		t.Errorf("expected passive notice suppressed in --json mode, got stdout=%q stderr=%q", jsonOut, jsonErr)
	}
}

func TestCLI_CheckOffline(t *testing.T) {
	env := newTestEnv(t)

	out, _ := mustRunPW(t, env, "check", "--offline", "--timeout", "30s", "--json")
	parsed := mustUnmarshalJSON[checkJSON](t, out, "check --offline --json")
	if parsed.SchemaVersion != "1.0.0" {
		t.Errorf("expected schema_version 1.0.0, got %q", parsed.SchemaVersion)
	}
	if parsed.Count != len(parsed.Updates) {
		t.Errorf("expected count %d to match len(updates) %d", parsed.Count, len(parsed.Updates))
	}

	outEnv, stderrEnv, codeEnv := runPW(t, env, map[string]string{"PATCHWORK_OFFLINE": "1"}, "", "check", "--timeout", "30s", "--json")
	if codeEnv != 0 {
		t.Fatalf("expected check with PATCHWORK_OFFLINE=1 to exit 0, got %d\nstdout:\n%s\nstderr:\n%s", codeEnv, outEnv, stderrEnv)
	}
	parsedEnv := mustUnmarshalJSON[checkJSON](t, outEnv, "check PATCHWORK_OFFLINE=1")
	if parsedEnv.SchemaVersion != "1.0.0" {
		t.Errorf("expected schema_version 1.0.0, got %q", parsedEnv.SchemaVersion)
	}
}

func TestCLI_TargetedDryRunUpgradeAndPinEnforcement(t *testing.T) {
	if e2eSkipLive {
		t.Skip("skipping live manager tests (PATCHWORK_E2E_SKIP_LIVE is set)")
	}

	env := newTestEnv(t)
	mgr := pickSafeAvailableManager(discoverAvailableManagers(t, env))
	if mgr == "" {
		t.Fatalf("no available package manager found on host")
	}

	const pkgID = "e2e-synthetic-pkg-99999"

	dryOut, _ := mustRunPW(t, env, "upgrade", "-m", mgr, pkgID, "--dry-run", "--json")
	drySum := mustUnmarshalJSON[upgradeSummaryJSON](t, dryOut, "upgrade targeted dry-run")
	if drySum.SchemaVersion != "1.0.0" || !drySum.DryRun || drySum.Total != 1 || drySum.Succeeded != 0 || drySum.Failed != 0 || len(drySum.Results) != 1 {
		t.Fatalf("unexpected dry-run summary: %+v", drySum)
	}
	if drySum.Results[0].Status != "Dry-Run" {
		t.Errorf("expected status 'Dry-Run', got %q", drySum.Results[0].Status)
	}

	mustRunPW(t, env, "pin", mgr+":"+pkgID, "--reason", "e2e block")

	pinOut, pinErr, pinCode := runPW(t, env, nil, "", "upgrade", "-m", mgr, pkgID, "--dry-run", "--json")
	if pinCode != 1 {
		t.Errorf("expected pinned targeted upgrade to exit 1, got %d (stdout=%q stderr=%q)", pinCode, pinOut, pinErr)
	}
	if !strings.Contains(strings.ToLower(pinErr), "pinned") {
		t.Errorf("expected stderr to mention 'pinned', got %q", pinErr)
	}

	forceOut, _ := mustRunPW(t, env, "upgrade", "-m", mgr, pkgID, "--dry-run", "--force", "--json")
	forceSum := mustUnmarshalJSON[upgradeSummaryJSON](t, forceOut, "upgrade targeted --force dry-run")
	if !forceSum.DryRun || len(forceSum.Results) != 1 || forceSum.Results[0].Status != "Dry-Run" {
		t.Errorf("expected forced dry-run result 'Dry-Run', got %+v", forceSum)
	}

	exclOut, _ := mustRunPW(t, env, "upgrade", "-m", mgr, pkgID, "--dry-run", "--force", "--exclude", "e2e-synthetic-*", "--json")
	exclSum := mustUnmarshalJSON[upgradeSummaryJSON](t, exclOut, "upgrade targeted --exclude dry-run")
	if len(exclSum.Results) != 1 || exclSum.Results[0].Status != "Skipped (excluded)" {
		t.Errorf("expected status 'Skipped (excluded)', got %+v", exclSum)
	}
}

func TestCLI_LiveCheckAndDryRunUpgrade(t *testing.T) {
	if e2eSkipLive {
		t.Skip("skipping live manager tests (PATCHWORK_E2E_SKIP_LIVE is set)")
	}

	env := newTestEnv(t)
	managers := discoverAvailableManagers(t, env)

	checkOut, checkErr := mustRunPW(t, env, "check", "--no-refresh", "--timeout", "45s", "--json")
	parsed := mustUnmarshalJSON[checkJSON](t, checkOut, "live check --json")
	if parsed.SchemaVersion != "1.0.0" {
		t.Errorf("expected schema_version 1.0.0, got %q", parsed.SchemaVersion)
	}
	if parsed.Count != len(parsed.Updates) {
		t.Errorf("expected count %d to match len(updates) %d", parsed.Count, len(parsed.Updates))
	}
	t.Logf("Live check discovered %d update(s); warnings:\n%s", parsed.Count, strings.TrimSpace(checkErr))

	for _, u := range parsed.Updates {
		if u.ID == "" || u.Manager == "" {
			t.Errorf("expected non-empty id and manager in update: %+v", u)
		}
	}
	if _, err := os.Stat(env.cachePath); err != nil {
		t.Errorf("expected update cache file %q to be created: %v", env.cachePath, err)
	}

	isAvail := func(name string) bool {
		for _, m := range managers {
			if m.Name == name && m.Available && !m.Disabled {
				return true
			}
		}
		return false
	}
	if runtime.GOOS == "linux" && isAvail("apt") {
		aptOut, _ := mustRunPW(t, env, "check", "-m", "apt", "--no-refresh", "--timeout", "30s", "--json")
		aptParsed := mustUnmarshalJSON[checkJSON](t, aptOut, "check -m apt")
		if aptParsed.SchemaVersion != "1.0.0" {
			t.Errorf("expected schema_version 1.0.0 from apt check, got %q", aptParsed.SchemaVersion)
		}
	}
	if runtime.GOOS == "darwin" && isAvail("brew") {
		brewOut, _ := mustRunPW(t, env, "check", "-m", "brew", "--no-refresh", "--timeout", "30s", "--json")
		brewParsed := mustUnmarshalJSON[checkJSON](t, brewOut, "check -m brew")
		if brewParsed.SchemaVersion != "1.0.0" {
			t.Errorf("expected schema_version 1.0.0 from brew check, got %q", brewParsed.SchemaVersion)
		}
	}

	quietOut, _ := mustRunPW(t, env, "check", "--no-refresh", "--timeout", "45s", "--quiet")
	for _, line := range strings.Split(strings.ReplaceAll(quietOut, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if cols := strings.Split(line, "\t"); len(cols) != 4 {
			t.Errorf("expected 4 tab-separated columns in --quiet line %q, got %d", line, len(cols))
		}
	}

	dryOut, _ := mustRunPW(t, env, "upgrade", "--all", "--dry-run", "--no-refresh", "--timeout", "45s", "--json")
	drySum := mustUnmarshalJSON[upgradeSummaryJSON](t, dryOut, "live upgrade --all --dry-run")
	if drySum.SchemaVersion != "1.0.0" || !drySum.DryRun || drySum.Succeeded != 0 || drySum.Failed != 0 {
		t.Errorf("unexpected live dry-run summary: %+v", drySum)
	}

	if len(parsed.Updates) > 0 {
		u := parsed.Updates[0]
		target := u.Manager + ":" + u.ID
		mustRunPW(t, env, "pin", target)

		recheckOut, _ := mustRunPW(t, env, "check", "-m", u.Manager, "--no-refresh", "--timeout", "45s", "--json")
		recheck := mustUnmarshalJSON[checkJSON](t, recheckOut, "recheck after pin")
		if recheck.PinnedSkipped < 1 {
			t.Errorf("expected pinned_skipped >= 1 after pinning %q, got %d", target, recheck.PinnedSkipped)
		}
		for _, rem := range recheck.Updates {
			if strings.EqualFold(rem.ID, u.ID) && strings.EqualFold(rem.Manager, u.Manager) {
				t.Errorf("expected pinned update %q to be suppressed in check output", target)
			}
		}

		mustRunPW(t, env, "unpin", target)
	}
}

func TestCLI_LiveExportAndImportDryRun(t *testing.T) {
	if e2eSkipLive {
		t.Skip("skipping live manager tests (PATCHWORK_E2E_SKIP_LIVE is set)")
	}

	env := newTestEnv(t)
	mgr := pickSafeAvailableManager(discoverAvailableManagers(t, env))
	if mgr == "" {
		t.Fatalf("no available package manager found on host")
	}

	mustRunPW(t, env, "pin", "npm:e2e-export-pin", "--reason", "export test")

	expOut, _ := mustRunPW(t, env, "export", "--timeout", "45s", "--include-versions", "--json")
	exp := mustUnmarshalJSON[exportJSON](t, expOut, "export --json")
	if exp.SchemaVersion != "1.0.0" || exp.CreatedAt == "" {
		t.Errorf("unexpected export JSON header: schema=%q created_at=%q", exp.SchemaVersion, exp.CreatedAt)
	}
	foundPin := false
	for _, p := range exp.Pins {
		if p.ID == "e2e-export-pin" && p.Manager == "npm" {
			foundPin = true
			break
		}
	}
	if !foundPin {
		t.Errorf("expected export pins to include npm:e2e-export-pin, got %+v", exp.Pins)
	}
	t.Logf("Live export discovered %d installed package(s)", len(exp.Packages))

	patchfile := filepath.Join(env.dir, "Patchfile")
	mustRunPW(t, env, "export", "--timeout", "45s", "-o", patchfile)
	rawPatch, err := os.ReadFile(patchfile)
	if err != nil {
		t.Fatalf("failed to read exported Patchfile %q: %v", patchfile, err)
	}
	if !strings.Contains(string(rawPatch), `pin "npm:e2e-export-pin"`) {
		t.Errorf("expected exported Patchfile to contain pin \"npm:e2e-export-pin\", got:\n%s", string(rawPatch))
	}

	impFileOut, _ := mustRunPW(t, env, "import", "--dry-run", "--skip-unavailable", "--json", patchfile)
	impFile := mustUnmarshalJSON[importJSON](t, impFileOut, "import file dry-run")
	if impFile.SchemaVersion != "1.0.0" || !impFile.DryRun || impFile.Summary.Failed != 0 || impFile.PinsRestored != 0 {
		t.Errorf("expected no changes to existing pins, got pins_restored=%d, dry_run=%t, schema=%q, failed=%d", impFile.PinsRestored, impFile.DryRun, impFile.SchemaVersion, impFile.Summary.Failed)
	}

	stdinPatch := strings.Join([]string{
		`pin "npm:e2e-stdin-pin"`,
		mgr + ` "e2e-definitely-uninstalled-pkg-99999"`,
		`unknownpm "some-pkg"`,
	}, "\n") + "\n"
	impStdinOut, impStdinErr, impStdinCode := runPW(t, env, nil, stdinPatch, "import", "--dry-run", "--skip-unavailable", "--json", "-")
	if impStdinCode != 0 {
		t.Fatalf("expected import stdin dry-run to exit 0, got %d\nstdout:\n%s\nstderr:\n%s", impStdinCode, impStdinOut, impStdinErr)
	}
	impStdin := mustUnmarshalJSON[importJSON](t, impStdinOut, "import stdin dry-run")
	if impStdin.SchemaVersion != "1.0.0" || !impStdin.DryRun ||
		impStdin.PinsRestored != 1 || impStdin.Summary.WouldInstall != 1 ||
		impStdin.Summary.Skipped != 1 || impStdin.Summary.Failed != 0 {
		t.Errorf("unexpected stdin import dry-run output: %+v", impStdin)
	}
}

func TestCLI_LiveSelfUpdateCheck(t *testing.T) {
	if e2eSkipLive {
		t.Skip("skipping live manager tests (PATCHWORK_E2E_SKIP_LIVE is set)")
	}
	if strings.TrimSpace(os.Getenv("GITHUB_TOKEN")) == "" && strings.TrimSpace(os.Getenv("GH_TOKEN")) == "" {
		t.Skip("skipping live self-update --check without GITHUB_TOKEN or GH_TOKEN")
	}

	env := newTestEnv(t)

	jsonOut, _ := mustRunPW(t, env, "self-update", "--check", "--json")
	parsed := mustUnmarshalJSON[selfUpdateCheckJSON](t, jsonOut, "self-update --check --json")
	if parsed.SchemaVersion != "1.0.0" {
		t.Errorf("expected schema_version 1.0.0, got %q", parsed.SchemaVersion)
	}
	if !strings.HasPrefix(parsed.LatestVersion, "v") {
		t.Errorf("expected latest_version to start with 'v', got %q", parsed.LatestVersion)
	}
	if parsed.Channel != "stable" {
		t.Errorf("expected channel 'stable', got %q", parsed.Channel)
	}
	if !strings.Contains(parsed.ReleaseURL, "karan-banwasi/Patchwork") {
		t.Errorf("expected release_url to reference karan-banwasi/Patchwork, got %q", parsed.ReleaseURL)
	}
	if e2eExpectedVersion == "v0.0.0-e2e" {
		if parsed.CurrentVersion != "v0.0.0-e2e" || !parsed.UpdateAvailable {
			t.Errorf("expected current_version=v0.0.0-e2e and update_available=true, got %+v", parsed)
		}
	}

	textOut, _ := mustRunPW(t, env, "self-update", "--check")
	if !strings.Contains(textOut, "Patchwork") {
		t.Errorf("expected self-update --check text output to contain 'Patchwork', got:\n%s", textOut)
	}
}

func TestCLI_OutdatedPackageLifecycle_Npm(t *testing.T) {
	if e2eSkipLive {
		t.Skip("skipping live manager tests (PATCHWORK_E2E_SKIP_LIVE is set)")
	}

	env := newTestEnv(t)
	managers := discoverAvailableManagers(t, env)
	npmAvailable := false
	for _, m := range managers {
		if m.Name == "npm" && m.Available && !m.Disabled {
			npmAvailable = true
			break
		}
	}
	if !npmAvailable {
		if os.Getenv("CI") != "" {
			t.Fatalf("expected npm to be available in CI")
		}
		t.Skip("npm not available on host")
	}

	npmPrefix := filepath.Join(env.dir, "npm-prefix")
	npmCache := filepath.Join(env.dir, "npm-cache")
	if err := os.MkdirAll(npmPrefix, 0755); err != nil {
		t.Fatalf("mkdir npm-prefix: %v", err)
	}
	if err := os.MkdirAll(npmCache, 0755); err != nil {
		t.Fatalf("mkdir npm-cache: %v", err)
	}

	// Resolve symlinks (e.g. macOS /var -> /private/var) so npm's Arborist treats
	// the global prefix as a concrete root node rather than a Link node during `npm outdated -g`.
	if realPrefix, err := filepath.EvalSymlinks(npmPrefix); err == nil {
		npmPrefix = realPrefix
	}
	if realCache, err := filepath.EvalSymlinks(npmCache); err == nil {
		npmCache = realCache
	}

	npmEnv := map[string]string{
		"NPM_CONFIG_PREFIX":          npmPrefix,
		"NPM_CONFIG_CACHE":           npmCache,
		"NPM_CONFIG_UPDATE_NOTIFIER": "false",
		"NPM_CONFIG_FUND":            "false",
		"NPM_CONFIG_AUDIT":           "false",
	}

	const pkgID = "ms"
	const oldVersion = "2.0.0"

	// Phase 1: Install an intentionally outdated version via pw import into the isolated npm prefix.
	importOut, _ := mustRunPWWithEnv(t, env, npmEnv, `npm "`+pkgID+`" version="`+oldVersion+`"`+"\n", "import", "--json", "-")
	imp := mustUnmarshalJSON[importJSON](t, importOut, "import npm ms@2.0.0")
	if imp.SchemaVersion != "1.0.0" || imp.DryRun || imp.Summary.Installed != 1 || imp.Summary.Failed != 0 {
		t.Fatalf("unexpected import output for ms@%s: %+v", oldVersion, imp)
	}

	expOldOut, _ := mustRunPWWithEnv(t, env, npmEnv, "", "export", "-m", "npm", "--include-versions", "--json")
	expOld := mustUnmarshalJSON[exportJSON](t, expOldOut, "export npm old version")
	foundOld := false
	for _, p := range expOld.Packages {
		if p.Manager == "npm" && p.ID == pkgID && p.Version == oldVersion {
			foundOld = true
			break
		}
	}
	if !foundOld {
		t.Fatalf("expected exported npm packages to contain %s@%s, got %+v", pkgID, oldVersion, expOld.Packages)
	}

	// Phase 2: pw check detects the outdated package.
	checkOut, _ := mustRunPWWithEnv(t, env, npmEnv, "", "check", "-m", "npm", "--timeout", "45s", "--json")
	chk := mustUnmarshalJSON[checkJSON](t, checkOut, "check npm outdated")
	if chk.SchemaVersion != "1.0.0" || chk.Count != 1 || len(chk.Updates) != 1 {
		t.Fatalf("expected exactly 1 outdated npm update, got %+v", chk)
	}
	u := chk.Updates[0]
	if u.ID != pkgID || u.Manager != "npm" || u.Version != oldVersion || u.AvailableVersion == "" || u.AvailableVersion == oldVersion {
		t.Fatalf("unexpected outdated update metadata: %+v", u)
	}
	latestVer := u.AvailableVersion
	t.Logf("Detected outdated npm package %s: %s -> %s", pkgID, oldVersion, latestVer)

	// Phase 3: pw pin suppresses it, --include-pinned reveals it, and pw unpin restores it.
	mustRunPWWithEnv(t, env, npmEnv, "", "pin", "npm:"+pkgID, "--reason", "lifecycle e2e")

	pinnedChkOut, _ := mustRunPWWithEnv(t, env, npmEnv, "", "check", "-m", "npm", "--timeout", "45s", "--json")
	pinnedChk := mustUnmarshalJSON[checkJSON](t, pinnedChkOut, "check npm while pinned")
	if pinnedChk.Count != 0 || pinnedChk.PinnedSkipped != 1 {
		t.Fatalf("expected pinned package to be suppressed (count=0, pinned_skipped=1), got %+v", pinnedChk)
	}

	incPinnedOut, _ := mustRunPWWithEnv(t, env, npmEnv, "", "check", "-m", "npm", "--include-pinned", "--timeout", "45s", "--json")
	incPinned := mustUnmarshalJSON[checkJSON](t, incPinnedOut, "check npm --include-pinned")
	if incPinned.Count != 1 || len(incPinned.Updates) != 1 || incPinned.Updates[0].ID != pkgID {
		t.Fatalf("expected --include-pinned to reveal %s, got %+v", pkgID, incPinned)
	}

	mustRunPWWithEnv(t, env, npmEnv, "", "unpin", "npm:"+pkgID)

	// Phase 4: Real pw upgrade upgrades ms to latest (using --all so Version/AvailableVersion are recorded).
	upOut, _ := mustRunPWWithEnv(t, env, npmEnv, "", "upgrade", "-m", "npm", "--all", "--timeout", "60s", "--json")
	up := mustUnmarshalJSON[upgradeSummaryJSON](t, upOut, "upgrade npm --all")
	if up.SchemaVersion != "1.0.0" || up.DryRun || up.Total != 1 || up.Succeeded != 1 || up.Failed != 0 || len(up.Results) != 1 {
		t.Fatalf("unexpected real upgrade summary: %+v", up)
	}
	res := up.Results[0]
	if res.Status != "Succeeded" || res.Package.ID != pkgID || res.Package.Version != oldVersion || res.Package.AvailableVersion != latestVer {
		t.Fatalf("unexpected upgrade result item: %+v", res)
	}

	afterUpChkOut, _ := mustRunPWWithEnv(t, env, npmEnv, "", "check", "-m", "npm", "--timeout", "45s", "--json")
	afterUpChk := mustUnmarshalJSON[checkJSON](t, afterUpChkOut, "check npm after upgrade")
	if afterUpChk.Count != 0 || len(afterUpChk.Updates) != 0 {
		t.Fatalf("expected 0 updates after upgrading %s, got %+v", pkgID, afterUpChk)
	}

	expNewOut, _ := mustRunPWWithEnv(t, env, npmEnv, "", "export", "-m", "npm", "--include-versions", "--json")
	expNew := mustUnmarshalJSON[exportJSON](t, expNewOut, "export npm new version")
	foundNew := false
	for _, p := range expNew.Packages {
		if p.Manager == "npm" && p.ID == pkgID && p.Version == latestVer {
			foundNew = true
			break
		}
	}
	if !foundNew {
		t.Fatalf("expected exported npm packages to contain %s@%s after upgrade, got %+v", pkgID, latestVer, expNew.Packages)
	}

	// Phase 5: pw history recorded the real upgrade.
	histOut, _ := mustRunPWWithEnv(t, env, npmEnv, "", "history", "-m", "npm", "--json")
	hist := mustUnmarshalJSON[historyJSON](t, histOut, "history after upgrade")
	if hist.SchemaVersion != "1.0.0" || hist.Count != 1 || len(hist.Entries) != 1 {
		t.Fatalf("expected 1 history entry, got %+v", hist)
	}
	entry := hist.Entries[0]
	if entry.RunID == "" || entry.Succeeded != 1 || entry.Failed != 0 || len(entry.Items) != 1 {
		t.Fatalf("unexpected history entry header: %+v", entry)
	}
	hItem := entry.Items[0]
	if hItem.ID != pkgID || hItem.Manager != "npm" || hItem.FromVersion != oldVersion || hItem.ToVersion != latestVer || hItem.Status != "Succeeded" {
		t.Fatalf("unexpected history item: %+v", hItem)
	}

	// Phase 6: Real pw rollback downgrades ms back to 2.0.0 and check sees it outdated again.
	rbOut, _ := mustRunPWWithEnv(t, env, npmEnv, "", "rollback", pkgID, "-m", "npm", "--json")
	rb := mustUnmarshalJSON[upgradeSummaryJSON](t, rbOut, "rollback npm ms")
	if rb.SchemaVersion != "1.0.0" || rb.DryRun || rb.Total != 1 || rb.Succeeded != 1 || rb.Failed != 0 || len(rb.Results) != 1 {
		t.Fatalf("unexpected rollback summary: %+v", rb)
	}
	rbRes := rb.Results[0]
	if rbRes.Status != "Succeeded" || rbRes.Package.ID != pkgID || rbRes.Package.AvailableVersion != oldVersion {
		t.Fatalf("unexpected rollback result item: %+v", rbRes)
	}

	afterRbChkOut, _ := mustRunPWWithEnv(t, env, npmEnv, "", "check", "-m", "npm", "--timeout", "45s", "--json")
	afterRbChk := mustUnmarshalJSON[checkJSON](t, afterRbChkOut, "check npm after rollback")
	if afterRbChk.Count != 1 || len(afterRbChk.Updates) != 1 {
		t.Fatalf("expected 1 outdated update after rollback, got %+v", afterRbChk)
	}
	if afterRbChk.Updates[0].ID != pkgID || afterRbChk.Updates[0].Version != oldVersion || afterRbChk.Updates[0].AvailableVersion != latestVer {
		t.Fatalf("unexpected update after rollback: %+v", afterRbChk.Updates[0])
	}

	histAllOut, _ := mustRunPWWithEnv(t, env, npmEnv, "", "history", "--json")
	histAll := mustUnmarshalJSON[historyJSON](t, histAllOut, "history after rollback")
	if histAll.Count != 2 || len(histAll.Entries) != 2 {
		t.Fatalf("expected 2 history entries after upgrade + rollback, got %+v", histAll)
	}
	foundRollbackMode := false
	for _, e := range histAll.Entries {
		if e.Mode == "rollback" {
			foundRollbackMode = true
			break
		}
	}
	if !foundRollbackMode {
		t.Errorf("expected a history entry with mode 'rollback', got %+v", histAll.Entries)
	}
}
