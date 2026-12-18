package pm

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// LookPath resolves an executable from unixNames on Unix platforms (preventing WSL PATH interop
// from shadowing Linux binaries with Windows .cmd/.bat/.exe files) or winNames followed by
// unixNames on Windows.
func LookPath(unixNames, winNames []string) (string, error) {
	return LookPathForOS(runtime.GOOS, unixNames, winNames)
}

// LookPathForOS resolves the first available executable name for the specified GOOS.
func LookPathForOS(goos string, unixNames, winNames []string) (string, error) {
	for _, name := range lookPathCandidates(goos, unixNames, winNames) {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", os.ErrNotExist
}

func lookPathCandidates(goos string, unixNames, winNames []string) []string {
	if goos == "windows" {
		seen := make(map[string]struct{}, len(winNames)+len(unixNames))
		out := make([]string, 0, len(winNames)+len(unixNames))
		for _, n := range winNames {
			if _, ok := seen[n]; !ok {
				seen[n] = struct{}{}
				out = append(out, n)
			}
		}
		for _, n := range unixNames {
			if _, ok := seen[n]; !ok {
				seen[n] = struct{}{}
				out = append(out, n)
			}
		}
		return out
	}
	return append([]string(nil), unixNames...)
}

// InstalledPackage represents an installed package reported by a package manager.
type InstalledPackage struct {
	Name        string `json:"name"`
	ID          string `json:"id"`
	Version     string `json:"version"`
	ManagerName string `json:"manager"`
}

// Lister is an optional interface implemented by managers that can list installed packages.
type Lister interface {
	ListInstalled(ctx context.Context) ([]InstalledPackage, error)
}

// VerificationInventory resolves installed versions specifically for post-upgrade verification
// when ListInstalled omits targets (e.g. runtimes) or formatting metadata (e.g. revisions).
type VerificationInventory interface {
	InstalledVersions(ctx context.Context, targets []PackageUpdate) (map[string]string, error)
}

// Installer is an optional interface implemented by managers that can install a package by ID and optional version.
type Installer interface {
	InstallPackage(ctx context.Context, id, version string) error
}

// VersionedUpgrader installs a specific approved release.
type VersionedUpgrader interface {
	UpgradeTo(context.Context, string, string) error
}

// PackageUpdate represents an available update for a package managed by a package manager.
type PackageUpdate struct {
	Name             string `json:"name"`
	Id               string `json:"id"`
	Version          string `json:"version"`
	AvailableVersion string `json:"available_version"`
	Source           string `json:"source"`
	ManagerName      string `json:"manager"`
}

// Manager defines the common interface that all package managers (Winget, Scoop, Chocolatey, etc.) must implement.
type Manager interface {
	// Name returns the canonical display name of the package manager (e.g. "winget", "scoop").
	Name() string

	// Aliases returns alternative names accepted on the CLI for this package manager.
	Aliases() []string

	// IsAvailable checks whether the package manager CLI executable is installed and available on the system.
	IsAvailable(ctx context.Context) bool

	// GetAvailableUpdates queries the package manager for packages that have updates available.
	GetAvailableUpdates(ctx context.Context) ([]PackageUpdate, error)

	// UpgradePackage upgrades a specific package by its ID.
	UpgradePackage(ctx context.Context, id string) error

	// ValidateID returns an error if id is not a syntactically valid package identifier for this manager.
	ValidateID(id string) error
}

// Locator is an optional interface implemented by managers that can report their binary path and version.
type Locator interface {
	Path() (string, error)
	Version(ctx context.Context) (string, error)
}

// Cleaner is an optional interface implemented by managers that support cache or old-version cleanup.
type Cleaner interface {
	Cleanup(ctx context.Context, out io.Writer, errOut io.Writer) error
}

// Deferrer is an optional interface implemented by managers that need to defer self-updating
// host shells or terminals to the end of an upgrade queue.
type Deferrer interface {
	ShouldDefer(id string) bool
}

// Refresher is an optional interface implemented by managers that separate state/bucket refresh from querying.
type Refresher interface {
	Refresh(ctx context.Context) error
}

// BulkUpgrader is an optional interface implemented by managers that can upgrade multiple packages in one invocation.
type BulkUpgrader interface {
	UpgradePackages(ctx context.Context, ids []string) error
}

// BulkPackageResult represents the upgrade result of an individual package in a bulk operation.
type BulkPackageResult struct {
	ID        string
	Succeeded bool
	Error     error
}

// DetailedBulkUpgrader is an optional interface implemented by managers that can upgrade
// multiple packages in one batch and report individual per-package outcomes.
type DetailedBulkUpgrader interface {
	UpgradePackagesDetailed(ctx context.Context, ids []string) ([]BulkPackageResult, error)
}

// OfflineConfigurable is an optional interface implemented by package managers
// that support operating in offline mode.
type OfflineConfigurable interface {
	SetOffline(offline bool)
}

// OfflineUpgrader explicitly promises a cache-only upgrade when offline is set.
type OfflineUpgrader interface {
	OfflineConfigurable
	SupportsOfflineUpgrade() bool
}

func CanUpgradeOffline(m Manager) bool {
	o, ok := m.(OfflineUpgrader)
	return ok && o.SupportsOfflineUpgrade()
}

// SecurityProvider resolves security updates using native advisory metadata.
type SecurityProvider interface {
	SecurityUpdates(context.Context) ([]PackageUpdate, error)
}

// NetworkDependent is an optional interface implemented by package managers
// that strictly require internet access to discover available package updates.
type NetworkDependent interface {
	RequiresNetwork() bool
}

// IOConfigurable is an optional interface implemented by managers that accept custom I/O streams.
type IOConfigurable interface {
	SetIO(stdin io.Reader, stdout, stderr io.Writer)
}

// UpgradeOptions specifies runtime options for package managers during upgrade operations.
type UpgradeOptions struct {
	AcceptAgreements bool
	TrustRepository  bool
}

// OptionsConfigurable is an optional interface implemented by package managers
// that accept runtime upgrade configuration options.
type OptionsConfigurable interface {
	ConfigureOptions(opts UpgradeOptions)
}

// WarningFetcher is an optional interface implemented by package managers that can report
// partial-failure warnings (such as unreachable upstream package registries) alongside
// successfully fetched package updates.
type WarningFetcher interface {
	GetAvailableUpdatesWithWarnings(ctx context.Context) ([]PackageUpdate, []error, error)
}

// TimeoutProvider is an optional interface implemented by managers that customize their fetch timeout.
type TimeoutProvider interface {
	FetchTimeout() time.Duration
}

// Rollbackable is an optional interface implemented by managers that support
// rolling back a package to a specific target version.
type Rollbackable interface {
	RollbackPackage(ctx context.Context, id, targetVersion string) error
}

// Runner abstracts command execution so managers can be tested without invoking external binaries.
type Runner interface {
	Run(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error
}

// ExecRunner is the default Runner backed by os/exec.
type ExecRunner struct{}

// IsExecRunner reports whether r is nil or backed by the production ExecRunner.
func IsExecRunner(r Runner) bool {
	if r == nil {
		return true
	}
	_, isVal := r.(ExecRunner)
	_, isPtr := r.(*ExecRunner)
	return isVal || isPtr
}

// Run executes an external command with the given streams.
func (ExecRunner) Run(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

var (
	ansiEscape      = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]|\x1b\\][^\x07\x1b]*(?:\x07|\x1b\\\\)")
	exitStatusRegex = regexp.MustCompile(`(?:^|\b)exit status (-?\d+)(?:\b|$)`)
)

// StripANSI removes ANSI escape sequences from command output.
func StripANSI(s string) string {
	return ansiEscape.ReplaceAllString(s, "")
}

// WrapSudo prepends sudo when executing privileged Linux package manager commands as a non-root user.
func WrapSudo(cmd string, args []string) (string, []string) {
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		if sudoPath, err := exec.LookPath("sudo"); err == nil {
			return sudoPath, append([]string{cmd}, args...)
		}
	}
	return cmd, args
}

// WrapSudoNonInteractive prepends `sudo -n` when executing non-interactive privileged Linux
// commands (such as background or concurrent refreshes) so sudo never prompts on stdin.
func WrapSudoNonInteractive(cmd string, args []string) (string, []string) {
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		if sudoPath, err := exec.LookPath("sudo"); err == nil {
			wrapped := make([]string, 0, len(args)+2)
			wrapped = append(wrapped, "-n", cmd)
			wrapped = append(wrapped, args...)
			return sudoPath, wrapped
		}
	}
	return cmd, args
}

// ExtractExitCode retrieves the process exit code from an error (supporting *exec.ExitError and mocked "exit status N" errors).
func ExtractExitCode(err error) (int, bool) {
	if err == nil {
		return 0, true
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), true
	}
	if m := exitStatusRegex.FindStringSubmatch(err.Error()); len(m) == 2 {
		if code, convErr := strconv.Atoi(m[1]); convErr == nil {
			return code, true
		}
	}
	return -1, false
}

// RunVersion executes a version probe command through runner (defaulting to ExecRunner{}).
// When exeFn fails and runner is a non-production mock runner, fallbackExe is used so
// unit tests remain hermetic across operating systems.
func RunVersion(ctx context.Context, runner Runner, exeFn func() (string, error), fallbackExe string, args ...string) (string, error) {
	if runner == nil {
		runner = ExecRunner{}
	}
	exe, err := exeFn()
	if err != nil {
		if !IsExecRunner(runner) && fallbackExe != "" {
			exe = fallbackExe
		} else {
			return "", err
		}
	}
	var stdout, stderr bytes.Buffer
	if runErr := runner.Run(ctx, exe, args, nil, &stdout, &stderr); runErr != nil {
		return "unknown", runErr
	}
	return strings.TrimSpace(stdout.String()), nil
}

// FirstLine returns the trimmed first line of s.
func FirstLine(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
		return strings.TrimSpace(trimmed[:idx])
	}
	return trimmed
}
