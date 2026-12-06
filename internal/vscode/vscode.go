package vscode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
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
	_ pm.Manager              = (*VSCodeManager)(nil)
	_ pm.Locator              = (*VSCodeManager)(nil)
	_ pm.BulkUpgrader         = (*VSCodeManager)(nil)
	_ pm.DetailedBulkUpgrader = (*VSCodeManager)(nil)
	_ pm.WarningFetcher       = (*VSCodeManager)(nil)
	_ pm.OfflineConfigurable  = (*VSCodeManager)(nil)
	_ pm.NetworkDependent     = (*VSCodeManager)(nil)
	_ pm.IOConfigurable       = (*VSCodeManager)(nil)
)

// VSCodeManager implements the pm.Manager interface for Visual Studio Code extensions.
type VSCodeManager struct {
	runner  pm.Runner
	client  *http.Client
	offline bool
	exePath string
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
}

func NewVSCodeManager() *VSCodeManager {
	return &VSCodeManager{
		runner: pm.ExecRunner{},
		client: httputil.NewClient(httputil.WithTimeout(10 * time.Second)),
		stdout: io.Discard,
		stderr: io.Discard,
	}
}

func (v *VSCodeManager) Name() string {
	return "vscode"
}

func (v *VSCodeManager) Aliases() []string {
	return []string{"code", "vs-code"}
}

func (v *VSCodeManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	v.stdin = stdin
	if stdout != nil {
		v.stdout = stdout
	} else {
		v.stdout = io.Discard
	}
	if stderr != nil {
		v.stderr = stderr
	} else {
		v.stderr = io.Discard
	}
}

func (v *VSCodeManager) SetOffline(offline bool) {
	v.offline = offline
	httputil.SetClientOffline(v.client, offline)
}

func (v *VSCodeManager) RequiresNetwork() bool {
	return true
}

func (v *VSCodeManager) SetHTTPClient(client *http.Client) {
	v.client = client
}

func (v *VSCodeManager) ValidateID(id string) error {
	return pm.ValidateVSCodeID(id)
}

func (v *VSCodeManager) Path() (string, error) {
	if v.exePath != "" {
		return v.exePath, nil
	}
	unixNames := []string{"code", "code-insiders", "codium"}
	winNames := []string{"code.cmd", "code.exe", "code", "code-insiders.cmd", "code-insiders.exe", "code-insiders", "codium.cmd", "codium.exe", "codium"}
	if path, err := pm.LookPath(unixNames, winNames); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("vscode (code) executable not found")
}

func (v *VSCodeManager) Version(ctx context.Context) (string, error) {
	out, err := pm.RunVersion(ctx, v.runner, v.Path, "code", "--version")
	return pm.FirstLine(out), err
}

func (v *VSCodeManager) IsAvailable(ctx context.Context) bool {
	_, err := v.Path()
	return err == nil
}

func (v *VSCodeManager) UpgradePackage(ctx context.Context, id string) error {
	return v.UpgradePackages(ctx, []string{id})
}

func (v *VSCodeManager) UpgradePackages(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if err := v.ValidateID(id); err != nil {
			return err
		}
	}
	exe, err := v.Path()
	if err != nil {
		return err
	}
	runner := v.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	stdout := v.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := v.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	var args []string
	for _, id := range ids {
		args = append(args, "--install-extension", id, "--force")
	}

	if err := runner.Run(ctx, exe, args, v.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("code install extension failed for %s: %w", strings.Join(ids, ", "), err)
	}
	return nil
}

// UpgradePackagesDetailed upgrades multiple VS Code extensions and reports per-package outcomes.
func (v *VSCodeManager) UpgradePackagesDetailed(ctx context.Context, ids []string) ([]pm.BulkPackageResult, error) {
	return pm.RunDetailedBulk(ctx, ids, v.ValidateID, v.UpgradePackages, v.UpgradePackage)
}

var vscodeLineRegex = regexp.MustCompile(`^([a-zA-Z0-9.\-_]+\.[a-zA-Z0-9.\-_]+)@([0-9][^\s]*)$`)

func parseVSCodeListExtensions(output string) ([]pm.PackageUpdate, error) {
	var extensions []pm.PackageUpdate
	lines := strings.Split(output, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}

		m := vscodeLineRegex.FindStringSubmatch(line)
		if len(m) == 3 {
			id := strings.ToLower(m[1])
			ver := m[2]
			if pm.ValidateVSCodeID(id) == nil {
				extensions = append(extensions, pm.PackageUpdate{
					Name:        id,
					Id:          id,
					Version:     ver,
					Source:      "marketplace",
					ManagerName: "vscode",
				})
			}
		}
	}

	sort.Slice(extensions, func(i, j int) bool {
		return strings.ToLower(extensions[i].Name) < strings.ToLower(extensions[j].Name)
	})

	return extensions, nil
}

type marketplaceQueryRequest struct {
	Filters []marketplaceFilter `json:"filters"`
	Flags   int                 `json:"flags"`
}

type marketplaceFilter struct {
	Criteria []marketplaceCriteria `json:"criteria"`
}

type marketplaceCriteria struct {
	FilterType int    `json:"filterType"`
	Value      string `json:"value"`
}

type marketplaceVersionProperty struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type marketplaceResponse struct {
	Results []struct {
		Extensions []struct {
			Versions []struct {
				Version    string                       `json:"version"`
				Properties []marketplaceVersionProperty `json:"properties"`
			} `json:"versions"`
		} `json:"extensions"`
	} `json:"results"`
}

type openVSXResponse struct {
	Version    string `json:"version"`
	PreRelease bool   `json:"preRelease"`
}

func isCodiumExecutable(exe string) bool {
	base := strings.ToLower(filepath.Base(exe))
	return strings.HasPrefix(base, "codium")
}

func isMarketplaceVersionPreRelease(props []marketplaceVersionProperty) bool {
	for _, prop := range props {
		if prop.Key == "Microsoft.VisualStudio.Code.PreRelease" && strings.EqualFold(strings.TrimSpace(prop.Value), "true") {
			return true
		}
	}
	return false
}

func fetchMarketplaceLatestVersion(ctx context.Context, client *http.Client, extID string) (string, error) {
	endpoint := "https://marketplace.visualstudio.com/_apis/public/gallery/extensionquery"
	query := marketplaceQueryRequest{
		Filters: []marketplaceFilter{
			{
				Criteria: []marketplaceCriteria{
					{FilterType: 7, Value: extID},
				},
			},
		},
		// 0x1 (IncludeVersions) | 0x10 (IncludeVersionProperties)
		Flags: 17,
	}

	jsonBytes, err := json.Marshal(query)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(jsonBytes))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json;api-version=3.0-preview.1")
	req.Header.Set("User-Agent", httputil.DefaultUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var data marketplaceResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return "", fmt.Errorf("invalid response json: %w", err)
	}

	if len(data.Results) > 0 && len(data.Results[0].Extensions) > 0 {
		ext := data.Results[0].Extensions[0]
		for _, ver := range ext.Versions {
			if isMarketplaceVersionPreRelease(ver.Properties) {
				continue
			}
			if trimmed := strings.TrimSpace(ver.Version); trimmed != "" {
				return trimmed, nil
			}
		}
		if len(ext.Versions) > 0 {
			// Only pre-release versions exist; do not trigger a stable install loop.
			return "", nil
		}
	}

	return "", fmt.Errorf("extension not found in marketplace")
}

func fetchOpenVSXLatestVersion(ctx context.Context, client *http.Client, extID string) (string, error) {
	publisher, name, ok := strings.Cut(extID, ".")
	if !ok || publisher == "" || name == "" {
		return "", fmt.Errorf("invalid extension ID %q", extID)
	}
	endpoint := fmt.Sprintf("https://open-vsx.org/api/%s/%s", url.PathEscape(publisher), url.PathEscape(name))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", httputil.DefaultUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	var data openVSXResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return "", fmt.Errorf("invalid response json: %w", err)
	}
	if data.PreRelease {
		return "", nil
	}
	return strings.TrimSpace(data.Version), nil
}

func (v *VSCodeManager) GetAvailableUpdatesWithWarnings(ctx context.Context) ([]pm.PackageUpdate, []error, error) {
	exe, err := v.Path()
	if err != nil {
		return nil, nil, err
	}
	runner := v.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	var stdout, stderr bytes.Buffer
	if err := runner.Run(ctx, exe, []string{"--list-extensions", "--show-versions"}, nil, &stdout, &stderr); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return nil, nil, fmt.Errorf("code list extensions failed: %w (%s)", err, errMsg)
		}
		return nil, nil, fmt.Errorf("code list extensions failed: %w", err)
	}

	installed, err := parseVSCodeListExtensions(stdout.String())
	if err != nil {
		return nil, nil, err
	}
	if len(installed) == 0 {
		return []pm.PackageUpdate{}, nil, nil
	}

	if v.offline {
		return []pm.PackageUpdate{}, []error{
			fmt.Errorf("[%s] offline mode: skipping VS Code Marketplace remote checks", v.Name()),
		}, nil
	}

	client := v.client
	if client == nil {
		client = httputil.NewClient(httputil.WithTimeout(10 * time.Second))
	}
	useOpenVSX := isCodiumExecutable(exe)

	var (
		updates    []pm.PackageUpdate
		lookupErrs []error
		mu         sync.Mutex
		wg         sync.WaitGroup
		sem        = make(chan struct{}, 4)
	)

	for _, ext := range installed {
		wg.Add(1)
		go func(pu pm.PackageUpdate) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			var (
				latest string
				err    error
			)
			if useOpenVSX {
				latest, err = fetchOpenVSXLatestVersion(ctx, client, pu.Id)
			} else {
				latest, err = fetchMarketplaceLatestVersion(ctx, client, pu.Id)
			}
			if err != nil {
				mu.Lock()
				lookupErrs = append(lookupErrs, fmt.Errorf("%s: %w", pu.Id, err))
				mu.Unlock()
				return
			}

			if latest != "" && version.IsUpgrade("vscode", pu.Version, latest) {
				pu.AvailableVersion = latest
				mu.Lock()
				updates = append(updates, pu)
				mu.Unlock()
			}
		}(ext)
	}
	wg.Wait()

	sort.Slice(updates, func(i, j int) bool {
		return strings.ToLower(updates[i].Name) < strings.ToLower(updates[j].Name)
	})

	if len(lookupErrs) > 0 {
		if len(lookupErrs) == len(installed) {
			return nil, nil, fmt.Errorf("failed to check any extensions (0 of %d checked): %v", len(installed), lookupErrs[0])
		}
		warning := fmt.Errorf("[%s] %d of %d extensions could not be checked; network error: %v", v.Name(), len(lookupErrs), len(installed), lookupErrs[0])
		return updates, []error{warning}, nil
	}

	return updates, nil, nil
}

func (v *VSCodeManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	updates, _, err := v.GetAvailableUpdatesWithWarnings(ctx)
	return updates, err
}
