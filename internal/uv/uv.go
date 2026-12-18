package uv

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/karan-banwasi/patchwork/internal/httputil"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/version"
)

var (
	_ pm.Manager             = (*UvManager)(nil)
	_ pm.Locator             = (*UvManager)(nil)
	_ pm.Cleaner             = (*UvManager)(nil)
	_ pm.WarningFetcher      = (*UvManager)(nil)
	_ pm.VersionedUpgrader   = (*UvManager)(nil)
	_ pm.OfflineConfigurable = (*UvManager)(nil)
	_ pm.OfflineUpgrader     = (*UvManager)(nil)
	_ pm.NetworkDependent    = (*UvManager)(nil)
	_ pm.IOConfigurable      = (*UvManager)(nil)
)

// UvManager implements the pm.Manager interface for Python CLI tools managed by `uv tool`.
type UvManager struct {
	runner  pm.Runner
	client  *http.Client
	offline bool
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
}

func NewUvManager() *UvManager {
	return &UvManager{
		runner: pm.ExecRunner{},
		client: httputil.NewClient(httputil.WithTimeout(10 * time.Second)),
		stdout: io.Discard,
		stderr: io.Discard,
	}
}

func (u *UvManager) SetOffline(offline bool) {
	u.offline = offline
	httputil.SetClientOffline(u.client, offline)
}

func (u *UvManager) RequiresNetwork() bool {
	return true
}

func (u *UvManager) SetHTTPClient(client *http.Client) {
	u.client = client
}

func (u *UvManager) Name() string {
	return "uv"
}

func (u *UvManager) Aliases() []string {
	return []string{"uv-tool"}
}

func (u *UvManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	u.stdin = stdin
	if stdout != nil {
		u.stdout = stdout
	} else {
		u.stdout = io.Discard
	}
	if stderr != nil {
		u.stderr = stderr
	} else {
		u.stderr = io.Discard
	}
}

func (u *UvManager) ValidateID(id string) error {
	return pm.ValidateUvID(id)
}

func (u *UvManager) Path() (string, error) {
	return uvPath()
}

func (u *UvManager) Version(ctx context.Context) (string, error) {
	out, err := pm.RunVersion(ctx, u.runner, u.Path, "uv", "--version")
	return strings.TrimPrefix(out, "uv "), err
}

func (u *UvManager) Cleanup(ctx context.Context, out io.Writer, errOut io.Writer) error {
	exe, err := uvPath()
	if err != nil {
		//nolint:nilerr // Cleanup intentionally skips uninstalled package managers
		return nil
	}
	fmt.Fprintln(out, "--- Pruning uv cache ---")
	runner := u.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	return runner.Run(ctx, exe, []string{"cache", "prune"}, nil, out, errOut)
}

func (u *UvManager) IsAvailable(ctx context.Context) bool {
	_, err := uvPath()
	return err == nil
}

func uvPath() (string, error) {
	if path, err := pm.LookPath([]string{"uv"}, []string{"uv.exe", "uv"}); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("uv executable not found")
}

var uvToolLineRegex = regexp.MustCompile(`^([A-Za-z0-9_.\-]+)\s+v([0-9][^\s]*)(?:\s+.*)?$`)

func parseUvToolList(output string) []pm.PackageUpdate {
	var tools []pm.PackageUpdate
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "-") {
			continue
		}
		m := uvToolLineRegex.FindStringSubmatch(trimmed)
		if len(m) == 3 && pm.ValidateUvID(m[1]) == nil {
			tools = append(tools, pm.PackageUpdate{
				Name:        m[1],
				Id:          m[1],
				Version:     m[2],
				Source:      "pypi",
				ManagerName: "uv",
			})
		}
	}
	return tools
}

// GetAvailableUpdatesWithWarnings queries PyPI and collects partial failure warnings.
func (u *UvManager) GetAvailableUpdatesWithWarnings(ctx context.Context) ([]pm.PackageUpdate, []error, error) {
	exe, err := u.resolveExe()
	if err != nil {
		return nil, nil, err
	}

	runner := u.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	var stdout, stderr bytes.Buffer
	listArgs := []string{"tool", "list"}
	if u.offline {
		listArgs = append(listArgs, "--offline")
	}
	if err := runner.Run(ctx, exe, listArgs, nil, &stdout, &stderr); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return nil, nil, fmt.Errorf("failed to list uv tools: %w: %s", err, errMsg)
		}
		return nil, nil, fmt.Errorf("failed to list uv tools: %w", err)
	}

	tools := parseUvToolList(stdout.String())
	if len(tools) == 0 {
		return []pm.PackageUpdate{}, nil, nil
	}

	if u.offline {
		return []pm.PackageUpdate{}, []error{
			fmt.Errorf("[%s] offline mode: skipping PyPI remote checks", u.Name()),
		}, nil
	}

	client := u.client
	if client == nil {
		client = httputil.NewClient(httputil.WithTimeout(10 * time.Second))
	}
	var (
		updates    []pm.PackageUpdate
		lookupErrs []error
		mu         sync.Mutex
		wg         sync.WaitGroup
		sem        = make(chan struct{}, 6)
	)

	for _, tool := range tools {
		wg.Add(1)
		go func(t pm.PackageUpdate) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			latest, err := httputil.FetchPyPILatestVersion(ctx, client, t.Id)
			if err != nil {
				mu.Lock()
				lookupErrs = append(lookupErrs, fmt.Errorf("%s: %w", t.Id, err))
				mu.Unlock()
				return
			}
			if latest != "" && version.IsUpgrade("uv", t.Version, latest) {
				t.AvailableVersion = latest
				mu.Lock()
				updates = append(updates, t)
				mu.Unlock()
			}
		}(tool)
	}
	wg.Wait()

	sort.Slice(updates, func(i, j int) bool {
		return strings.ToLower(updates[i].Name) < strings.ToLower(updates[j].Name)
	})

	if len(lookupErrs) > 0 {
		if len(lookupErrs) == len(tools) {
			return nil, nil, fmt.Errorf("failed to check any uv tools (0 of %d checked): %w", len(tools), lookupErrs[0])
		}
		warning := fmt.Errorf("[%s] %d of %d tools could not be checked; network error: %w", u.Name(), len(lookupErrs), len(tools), lookupErrs[0])
		return updates, []error{warning}, nil
	}

	return updates, nil, nil
}

func (u *UvManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	updates, _, err := u.GetAvailableUpdatesWithWarnings(ctx)
	return updates, err
}

func (u *UvManager) UpgradePackage(ctx context.Context, id string) error {
	return u.upgrade(ctx, id, "")
}

// UpgradeTo upgrades an installed uv tool to an exact target version.
func (u *UvManager) UpgradeTo(ctx context.Context, id, v string) error {
	if err := pm.ValidateVersion(v); err != nil {
		return err
	}
	return u.upgrade(ctx, id, v)
}

func (u *UvManager) upgrade(ctx context.Context, id, targetVersion string) error {
	if err := u.ValidateID(id); err != nil {
		return err
	}
	exe, err := u.resolveExe()
	if err != nil {
		return err
	}
	runner := u.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	stdout := u.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := u.stderr
	if stderr == nil {
		stderr = io.Discard
	}
	target := id
	if targetVersion != "" {
		target = id + "==" + targetVersion
	}
	args := []string{"tool", "upgrade", target}
	if u.offline {
		args = append(args, "--offline")
	}
	if err := runner.Run(ctx, exe, args, u.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("uv tool upgrade failed for %s: %w", target, err)
	}
	return nil
}

func (*UvManager) SupportsOfflineUpgrade() bool { return true }
