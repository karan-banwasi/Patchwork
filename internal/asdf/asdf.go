package asdf

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/version"
)

var (
	_ pm.Manager             = (*AsdfManager)(nil)
	_ pm.Locator             = (*AsdfManager)(nil)
	_ pm.Refresher           = (*AsdfManager)(nil)
	_ pm.WarningFetcher      = (*AsdfManager)(nil)
	_ pm.IOConfigurable      = (*AsdfManager)(nil)
	_ pm.OfflineConfigurable = (*AsdfManager)(nil)
	_ pm.NetworkDependent    = (*AsdfManager)(nil)
)

// AsdfManager implements the pm.Manager interface for asdf tool version manager.
type AsdfManager struct {
	runner  pm.Runner
	exePath string
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
	offline bool
}

func NewAsdfManager() *AsdfManager {
	return &AsdfManager{
		runner: pm.ExecRunner{},
		stdout: io.Discard,
		stderr: io.Discard,
	}
}

func (a *AsdfManager) Name() string {
	return "asdf"
}

func (a *AsdfManager) Aliases() []string {
	return []string{}
}

func (a *AsdfManager) SetOffline(offline bool) {
	a.offline = offline
}

func (a *AsdfManager) RequiresNetwork() bool {
	return true
}

func (a *AsdfManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	a.stdin = stdin
	if stdout != nil {
		a.stdout = stdout
	} else {
		a.stdout = io.Discard
	}
	if stderr != nil {
		a.stderr = stderr
	} else {
		a.stderr = io.Discard
	}
}

func (a *AsdfManager) ValidateID(id string) error {
	return pm.ValidateAsdfID(id)
}

func (a *AsdfManager) Path() (string, error) {
	if a.exePath != "" {
		return a.exePath, nil
	}
	return asdfPath()
}

func asdfPath() (string, error) {
	if path, err := pm.LookPath([]string{"asdf"}, []string{"asdf.bat", "asdf.cmd", "asdf"}); err == nil {
		return path, nil
	}
	if home := os.Getenv("HOME"); home != "" {
		p := filepath.Join(home, ".asdf", "bin", "asdf")
		//nolint:gosec // G703: standard $HOME/.asdf binary lookup
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("asdf executable not found")
}

func (a *AsdfManager) Version(ctx context.Context) (string, error) {
	out, err := pm.RunVersion(ctx, a.runner, a.Path, "asdf", "version")
	return pm.FirstLine(out), err
}

func (a *AsdfManager) IsAvailable(ctx context.Context) bool {
	_, err := a.Path()
	return err == nil
}

func (a *AsdfManager) Refresh(ctx context.Context) error {
	if a.offline {
		return nil
	}
	exe, err := a.Path()
	if err != nil {
		return err
	}
	runner := a.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	var errBuf bytes.Buffer
	if err := runner.Run(ctx, exe, []string{"plugin", "update", "--all"}, nil, io.Discard, &errBuf); err != nil {
		if msg := strings.TrimSpace(errBuf.String()); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

func activateVersion(ctx context.Context, runner pm.Runner, exe, id, ver string, stdin io.Reader, stdout, stderr io.Writer) error {
	if err := runner.Run(ctx, exe, []string{"set", "-u", id, ver}, stdin, stdout, stderr); err != nil {
		// Fall back to `asdf global` for asdf <= 0.15
		if globalErr := runner.Run(ctx, exe, []string{"global", id, ver}, stdin, stdout, stderr); globalErr != nil {
			return fmt.Errorf("asdf set -u / global failed for %s %s: %w (fallback: %w)", id, ver, err, globalErr)
		}
	}
	return nil
}

func resolveLatestAsdfVersion(ctx context.Context, runner pm.Runner, exe, id string) string {
	var outBuf, errBuf bytes.Buffer
	if err := runner.Run(ctx, exe, []string{"latest", id}, nil, &outBuf, &errBuf); err == nil {
		if v := strings.TrimSpace(outBuf.String()); v != "" && !strings.HasPrefix(v, "-") {
			return v
		}
	}
	return "latest"
}

func (a *AsdfManager) UpgradePackage(ctx context.Context, id string) error {
	if err := a.ValidateID(id); err != nil {
		return err
	}
	exe, err := a.Path()
	if err != nil {
		return err
	}
	runner := a.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	stdout := a.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := a.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	targetVer := resolveLatestAsdfVersion(ctx, runner, exe, id)
	if err := runner.Run(ctx, exe, []string{"install", id, targetVer}, a.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("asdf install %s failed for %s: %w", targetVer, id, err)
	}
	if err := activateVersion(ctx, runner, exe, id, targetVer, a.stdin, stdout, stderr); err != nil {
		return err
	}
	return nil
}

func isUnsetOrHeaderAsdfRow(id, ver string) bool {
	if strings.EqualFold(id, "Name") && strings.EqualFold(ver, "Version") {
		return true
	}
	if strings.HasPrefix(ver, "_") {
		return true
	}
	switch strings.ToLower(ver) {
	case "", "system", "no", "none", "version":
		return true
	}
	return false
}

func parseAsdfCurrent(output string) ([]pm.PackageUpdate, error) {
	var pkgs []pm.PackageUpdate
	lines := strings.Split(output, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "No versions") {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}

		id := fields[0]
		ver := fields[1]
		if isUnsetOrHeaderAsdfRow(id, ver) {
			continue
		}
		if len(fields) >= 4 && strings.EqualFold(fields[len(fields)-1], "false") {
			continue
		}

		if pm.ValidateAsdfID(id) != nil {
			continue
		}

		pkgs = append(pkgs, pm.PackageUpdate{
			Name:        id,
			Id:          id,
			Version:     ver,
			Source:      "asdf",
			ManagerName: "asdf",
		})
	}

	sort.Slice(pkgs, func(i, j int) bool {
		return strings.ToLower(pkgs[i].Name) < strings.ToLower(pkgs[j].Name)
	})

	return pkgs, nil
}

func (a *AsdfManager) GetAvailableUpdatesWithWarnings(ctx context.Context) ([]pm.PackageUpdate, []error, error) {
	if a.offline {
		return []pm.PackageUpdate{}, []error{
			fmt.Errorf("[%s] offline mode: skipping remote version checks", a.Name()),
		}, nil
	}
	exe, err := a.Path()
	if err != nil {
		return nil, nil, err
	}
	runner := a.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	var stdout, stderr bytes.Buffer
	if err := runner.Run(ctx, exe, []string{"current"}, nil, &stdout, &stderr); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return nil, nil, fmt.Errorf("asdf current failed: %w (%s)", err, errMsg)
		}
		return nil, nil, fmt.Errorf("asdf current failed: %w", err)
	}

	installed, err := parseAsdfCurrent(stdout.String())
	if err != nil {
		return nil, nil, err
	}
	if len(installed) == 0 {
		return []pm.PackageUpdate{}, nil, nil
	}

	if a.offline {
		return []pm.PackageUpdate{}, []error{
			fmt.Errorf("[%s] offline mode: skipping asdf remote checks", a.Name()),
		}, nil
	}

	var (
		updates    []pm.PackageUpdate
		lookupErrs []error
		mu         sync.Mutex
		wg         sync.WaitGroup
		sem        = make(chan struct{}, 4)
	)

	for _, pkg := range installed {
		wg.Add(1)
		go func(p pm.PackageUpdate) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			var outBuf, errBuf bytes.Buffer
			if err := runner.Run(ctx, exe, []string{"latest", p.Id}, nil, &outBuf, &errBuf); err != nil {
				mu.Lock()
				lookupErrs = append(lookupErrs, fmt.Errorf("%s: %w", p.Id, err))
				mu.Unlock()
				return
			}
			latest := strings.TrimSpace(outBuf.String())
			if latest != "" && version.IsUpgrade("asdf", p.Version, latest) {
				p.AvailableVersion = latest
				mu.Lock()
				updates = append(updates, p)
				mu.Unlock()
			}
		}(pkg)
	}
	wg.Wait()

	sort.Slice(updates, func(i, j int) bool {
		return strings.ToLower(updates[i].Name) < strings.ToLower(updates[j].Name)
	})

	if len(lookupErrs) > 0 {
		if len(lookupErrs) == len(installed) {
			return nil, nil, fmt.Errorf("failed to check any asdf tools (0 of %d checked): %w", len(installed), lookupErrs[0])
		}
		warning := fmt.Errorf("[%s] %d of %d tools could not be checked; lookup error: %w", a.Name(), len(lookupErrs), len(installed), lookupErrs[0])
		return updates, []error{warning}, nil
	}

	return updates, nil, nil
}

func (a *AsdfManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	updates, _, err := a.GetAvailableUpdatesWithWarnings(ctx)
	return updates, err
}
