package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/httputil"
	"github.com/spf13/cobra"
)

const (
	selfUpdateCacheTTL      = 24 * time.Hour
	passiveCheckHTTPTimeout = 2 * time.Second
	passiveCheckGraceWait   = 1500 * time.Millisecond
	maxProxyResponseSize    = 64 << 10
)

// defaultUpdateCheckURL may be injected at release build time via -ldflags to route
// passive 24h update checks through a lightweight caching proxy.
var defaultUpdateCheckURL = ""

var selfUpdateNoticeClient *http.Client

// SelfUpdateCache stores the cached result of the last passive self-update check.
type SelfUpdateCache struct {
	CheckedAt     time.Time `json:"checked_at"`
	LatestVersion string    `json:"latest_version"`
	Channel       string    `json:"channel,omitempty"`
	ReleaseURL    string    `json:"release_url,omitempty"`
}

// SelfUpdateCachePath returns the path to the passive self-update cache file.
func SelfUpdateCachePath() string {
	if custom := strings.TrimSpace(os.Getenv("PATCHWORK_SELFUPDATE_CACHE")); custom != "" {
		return custom
	}
	if config.CachePath() == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(config.CachePath()), "selfupdate-cache.json")
}

func isEnvTruthy(name string) bool {
	v := strings.TrimSpace(os.Getenv(name))
	return v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes") || strings.EqualFold(v, "on")
}

func loadSelfUpdateCache(channel string) (*SelfUpdateCache, bool) {
	data, err := os.ReadFile(SelfUpdateCachePath())
	if err != nil {
		return nil, false
	}
	var cache SelfUpdateCache
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, false
	}
	if cache.LatestVersion == "" || cache.CheckedAt.IsZero() {
		return nil, false
	}
	if time.Since(cache.CheckedAt) > selfUpdateCacheTTL {
		return nil, false
	}
	if cache.Channel == "" {
		if channel != channelStable {
			return nil, false
		}
	} else if !strings.EqualFold(cache.Channel, channel) {
		return nil, false
	}
	return &cache, true
}

func saveSelfUpdateCache(cache *SelfUpdateCache) error {
	if cache == nil {
		return nil
	}
	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteAtomic(SelfUpdateCachePath(), data, 0600)
}

func isBoolFlagSet(cmd *cobra.Command, name string) bool {
	if cmd == nil {
		return false
	}
	v, err := cmd.Flags().GetBool(name)
	return err == nil && v
}

func shouldSuppressUpdateNotice(cmd *cobra.Command) bool {
	if cmd == nil {
		return true
	}
	if strings.TrimSpace(version) == "" || version == "dev" {
		return true
	}
	if isEnvTruthy("PATCHWORK_OFFLINE") || isEnvTruthy("PATCHWORK_NO_UPDATE_CHECK") || isEnvTruthy("DO_NOT_TRACK") || isEnvTruthy("CI") {
		return true
	}
	if isBoolFlagSet(cmd, "review") || isBoolFlagSet(cmd, "json") || isBoolFlagSet(cmd, "quiet") || isBoolFlagSet(cmd, "offline") || isBoolFlagSet(cmd, "bar") {
		return true
	}
	for cur := cmd; cur != nil && cur.Parent() != nil; cur = cur.Parent() {
		switch cur.Name() {
		case "plan", "self-update", "update", "completion", "version", "help":
			return true
		case "list":
			if cur.Parent() != nil && cur.Parent().Name() == "config" {
				return true
			}
		case "run":
			if cur.Parent() != nil && cur.Parent().Name() == "schedule" {
				return true
			}
		}
		if cur.CalledAs() == "update" {
			return true
		}
	}
	return false
}

func resolveUpdateCheckProxyURL() string {
	if envURL, ok := os.LookupEnv("PATCHWORK_UPDATE_CHECK_URL"); ok {
		trimmed := strings.TrimSpace(envURL)
		if strings.EqualFold(trimmed, "off") || strings.EqualFold(trimmed, "none") || strings.EqualFold(trimmed, "github") {
			return ""
		}
		if trimmed != "" {
			return trimmed
		}
	}
	if selfUpdateAPIBaseURL != defaultGitHubAPI {
		return ""
	}
	return strings.TrimSpace(defaultUpdateCheckURL)
}

func passiveUpdateCheckUserAgent(ver, goos, goarch string) string {
	v := strings.TrimSpace(ver)
	if v == "" {
		v = "unknown"
	}
	return fmt.Sprintf("patchwork/%s (%s/%s)", v, goos, goarch)
}

func fetchReleaseFromProxy(ctx context.Context, client *http.Client, proxyBaseURL, channel, userAgent string) (*ghRelease, error) {
	parsed, err := url.Parse(strings.TrimSpace(proxyBaseURL))
	if err != nil {
		return nil, fmt.Errorf("invalid update check proxy URL: %w", err)
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("invalid update check proxy URL %q: must use http or https with a host", proxyBaseURL)
	}

	trimmedPath := strings.TrimRight(parsed.Path, "/")
	if !strings.HasSuffix(trimmedPath, "/v1/latest") {
		parsed.Path = trimmedPath + "/v1/latest"
	} else {
		parsed.Path = trimmedPath
	}
	q := parsed.Query()
	q.Set("channel", channel)
	parsed.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to query update check proxy: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update check proxy returned status %d", resp.StatusCode)
	}

	var rel ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxProxyResponseSize)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("failed to decode proxy release info: %w", err)
	}
	if rel.TagName == "" {
		return nil, fmt.Errorf("update check proxy returned empty tag_name")
	}
	if rel.Draft || (channel == channelStable && rel.Prerelease) {
		return nil, fmt.Errorf("update check proxy returned ineligible release %s", rel.TagName)
	}
	return &rel, nil
}

type selfUpdateNoticeHandle struct {
	cancel context.CancelFunc
	done   chan *SelfUpdateCache
	cached *SelfUpdateCache
}

func startPassiveSelfUpdateCheck(cmd *cobra.Command) *selfUpdateNoticeHandle {
	if shouldSuppressUpdateNotice(cmd) {
		return nil
	}

	channel := channelStable
	if cfg, err := config.Load(); err == nil && cfg != nil && cfg.Defaults.Channel != "" {
		if ch, err := normalizeChannel(cfg.Defaults.Channel); err == nil && ch != "" {
			channel = ch
		}
	}

	if cached, ok := loadSelfUpdateCache(channel); ok {
		return &selfUpdateNoticeHandle{cached: cached}
	}

	baseCtx := cmd.Context()
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, passiveCheckHTTPTimeout)
	done := make(chan *SelfUpdateCache, 1)

	client := selfUpdateNoticeClient
	if client == nil {
		client = httputil.NewClient(
			httputil.WithTimeout(passiveCheckHTTPTimeout),
			httputil.WithMaxRetries(0),
		)
	}
	apiBaseURL := selfUpdateAPIBaseURL
	token := githubTokenFromEnv()
	proxyURL := resolveUpdateCheckProxyURL()
	userAgent := passiveUpdateCheckUserAgent(version, runtime.GOOS, runtime.GOARCH)

	go func() {
		defer cancel()
		defer close(done)

		var rel *ghRelease
		var err error
		if proxyURL != "" {
			rel, err = fetchReleaseFromProxy(ctx, client, proxyURL, channel, userAgent)
			if (err != nil || rel == nil) && ctx.Err() == nil {
				rel, err = fetchTargetRelease(ctx, client, apiBaseURL, channel, token)
			}
		} else {
			rel, err = fetchTargetRelease(ctx, client, apiBaseURL, channel, token)
		}
		if err != nil || rel == nil || ctx.Err() != nil {
			return
		}
		entry := &SelfUpdateCache{
			CheckedAt:     time.Now().UTC(),
			LatestVersion: rel.TagName,
			Channel:       channel,
			ReleaseURL:    rel.HTMLURL,
		}
		if ctx.Err() == nil {
			_ = saveSelfUpdateCache(entry)
			done <- entry
		}
	}()

	return &selfUpdateNoticeHandle{
		cancel: cancel,
		done:   done,
	}
}

func finishPassiveSelfUpdateCheck(cmd *cobra.Command, handle *selfUpdateNoticeHandle) {
	if handle == nil {
		return
	}
	if shouldSuppressUpdateNotice(cmd) {
		if handle.cancel != nil {
			handle.cancel()
		}
		return
	}

	entry := handle.cached
	if entry == nil && handle.done != nil {
		timer := time.NewTimer(passiveCheckGraceWait)
		select {
		case res := <-handle.done:
			entry = res
		case <-timer.C:
			if handle.cancel != nil {
				handle.cancel()
			}
		}
		timer.Stop()
	}
	if handle.cancel != nil {
		handle.cancel()
	}

	if entry != nil && entry.LatestVersion != "" && isNewerVersion(version, entry.LatestVersion) {
		fmt.Fprintf(cmd.ErrOrStderr(), "\nA new version of Patchwork is available: %s -> %s (run 'pw self-update' to upgrade)\n", version, entry.LatestVersion)
	}
}
