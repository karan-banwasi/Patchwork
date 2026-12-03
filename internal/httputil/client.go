package httputil

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/karan-banwasi/patchwork/internal/version"
)

var (
	// ErrOffline indicates network access was requested while offline mode is active.
	ErrOffline = errors.New("network access disabled: patchwork is running in offline mode")
	// DefaultUserAgent is the standard User-Agent header for all outbound HTTP calls.
	DefaultUserAgent = "Patchwork-CLI (+https://github.com/karan-banwasi/Patchwork)"
)

// ClientOptions configures the standard HTTP client.
type ClientOptions struct {
	Timeout    time.Duration
	MaxRetries int
	BaseDelay  time.Duration
	MaxDelay   time.Duration
	UserAgent  string
	Offline    bool
	Transport  http.RoundTripper
}

// Option configures ClientOptions.
type Option func(*ClientOptions)

func WithTimeout(d time.Duration) Option {
	return func(o *ClientOptions) { o.Timeout = d }
}

func WithMaxRetries(n int) Option {
	return func(o *ClientOptions) { o.MaxRetries = n }
}

func WithBaseDelay(d time.Duration) Option {
	return func(o *ClientOptions) { o.BaseDelay = d }
}

func WithMaxDelay(d time.Duration) Option {
	return func(o *ClientOptions) { o.MaxDelay = d }
}

func WithUserAgent(ua string) Option {
	return func(o *ClientOptions) { o.UserAgent = ua }
}

func WithOffline(offline bool) Option {
	return func(o *ClientOptions) { o.Offline = offline }
}

func WithTransport(rt http.RoundTripper) Option {
	return func(o *ClientOptions) { o.Transport = rt }
}

func isOfflineEnvSet() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("PATCHWORK_OFFLINE"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// NewClient returns a standard *http.Client configured with retry transport and timeouts.
func NewClient(opts ...Option) *http.Client {
	cfg := ClientOptions{
		Timeout:    15 * time.Second,
		MaxRetries: 3,
		BaseDelay:  250 * time.Millisecond,
		MaxDelay:   5 * time.Second,
		UserAgent:  DefaultUserAgent,
		Offline:    isOfflineEnvSet(),
	}
	for _, opt := range opts {
		opt(&cfg)
	}

	baseTransport := cfg.Transport
	if baseTransport == nil {
		baseTransport = http.DefaultTransport
	}

	rt := &RetryTransport{
		Base:       baseTransport,
		MaxRetries: cfg.MaxRetries,
		BaseDelay:  cfg.BaseDelay,
		MaxDelay:   cfg.MaxDelay,
		UserAgent:  cfg.UserAgent,
		Offline:    cfg.Offline,
	}

	return &http.Client{
		Transport: rt,
		Timeout:   cfg.Timeout,
	}
}

// RetryTransport wraps an http.RoundTripper with retries, exponential backoff, jitter, and offline gating.
type RetryTransport struct {
	Base       http.RoundTripper
	MaxRetries int
	BaseDelay  time.Duration
	MaxDelay   time.Duration
	UserAgent  string
	Offline    bool
	mu         sync.RWMutex
}

func (t *RetryTransport) SetOffline(offline bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Offline = offline
}

func (t *RetryTransport) IsOffline() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.Offline
}

func (t *RetryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.IsOffline() {
		return nil, ErrOffline
	}

	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}

	// Clone once before modifying headers or rewinding body on retries so the
	// caller's *http.Request is never mutated.
	outReq := req.Clone(req.Context())
	if outReq.Header.Get("User-Agent") == "" && t.UserAgent != "" {
		outReq.Header.Set("User-Agent", t.UserAgent)
	}

	var resp *http.Response
	var err error

	for attempt := 0; attempt <= t.MaxRetries; attempt++ {
		if attempt > 0 {
			delay := t.calculateDelay(attempt, resp)
			select {
			case <-outReq.Context().Done():
				return nil, outReq.Context().Err()
			case <-time.After(delay):
			}

			// Rewind request body only on retry attempts (attempt > 0).
			if outReq.Body != nil && outReq.GetBody != nil {
				body, bErr := outReq.GetBody()
				if bErr != nil {
					return nil, fmt.Errorf("failed to rewind request body for retry: %w", bErr)
				}
				outReq.Body = body
			}
		}

		resp, err = base.RoundTrip(outReq)

		if !t.shouldRetry(outReq, resp, err, attempt) {
			return resp, err
		}

		if resp != nil && resp.Body != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
		}
	}

	return resp, err
}

func (t *RetryTransport) shouldRetry(req *http.Request, resp *http.Response, err error, attempt int) bool {
	if attempt >= t.MaxRetries {
		return false
	}
	if req.Context().Err() != nil {
		return false
	}

	// Only retry idempotent HTTP methods, or POST requests with a rewindable GetBody.
	method := strings.ToUpper(req.Method)
	if method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions && !(method == http.MethodPost && req.GetBody != nil) {
		return false
	}

	if err != nil {
		// Retry on transient network errors
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return true
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return true
		}
		errStr := strings.ToLower(err.Error())
		if strings.Contains(errStr, "connection reset") || strings.Contains(errStr, "connection refused") || strings.Contains(errStr, "wsarecv") {
			return true
		}
		return false
	}

	if resp != nil {
		switch resp.StatusCode {
		case http.StatusTooManyRequests, // 429
			http.StatusInternalServerError, // 500
			http.StatusBadGateway,          // 502
			http.StatusServiceUnavailable,  // 503
			http.StatusGatewayTimeout,      // 504
			http.StatusRequestTimeout:      // 408
			return true
		}
	}

	return false
}

func (t *RetryTransport) calculateDelay(attempt int, resp *http.Response) time.Duration {
	// Check Retry-After header for 429 and 503 responses.
	if resp != nil && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) {
		if raw := resp.Header.Get("Retry-After"); raw != "" {
			if secs, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && secs > 0 {
				delay := time.Duration(secs) * time.Second
				if t.MaxDelay > 0 && delay > t.MaxDelay {
					return t.MaxDelay
				}
				return delay
			}
			if date, err := http.ParseTime(raw); err == nil {
				delay := time.Until(date)
				if delay > 0 {
					if t.MaxDelay > 0 && delay > t.MaxDelay {
						return t.MaxDelay
					}
					return delay
				}
			}
		}
	}

	// Exponential backoff: baseDelay * 2^(attempt-1), capped against int64 overflow.
	exp := attempt - 1
	if exp < 0 {
		exp = 0
	} else if exp > 30 {
		exp = 30
	}
	delay := t.BaseDelay
	if delay > 0 {
		factor := time.Duration(1 << exp)
		if delay > mathMaxDuration()/factor {
			delay = mathMaxDuration()
		} else {
			delay *= factor
		}
	}

	// Add up to 25% jitter
	jitter := time.Duration(rand.Float64() * 0.25 * float64(delay)) //nolint:gosec // G404: non-cryptographic jitter for HTTP retry backoff
	if delay <= mathMaxDuration()-jitter {
		delay += jitter
	}

	if t.MaxDelay > 0 && delay > t.MaxDelay {
		return t.MaxDelay
	}
	return delay
}

func mathMaxDuration() time.Duration {
	return time.Duration(1<<63 - 1)
}

// SetClientOffline propagates offline mode to a client's RetryTransport when present.
func SetClientOffline(client *http.Client, offline bool) {
	if client == nil {
		return
	}
	if rt, ok := client.Transport.(*RetryTransport); ok {
		rt.SetOffline(offline)
	}
}

type pypiReleaseFile struct {
	Yanked bool `json:"yanked"`
}

type pypiResponse struct {
	Info struct {
		Version string `json:"version"`
	} `json:"info"`
	Releases map[string][]pypiReleaseFile `json:"releases"`
}

var pypiPrereleaseRegex = regexp.MustCompile(`(?i)(?:^|[0-9._-])(?:(?:alpha|beta|preview|pre|rc|a|b|c)(?:[._-]?[0-9]+)*|dev[0-9]*)(?:\.?post[0-9]+)?$`)

func isPyPIPrerelease(ver string) bool {
	core := strings.TrimSpace(ver)
	if core == "" {
		return false
	}
	if before, _, ok := strings.Cut(core, "+"); ok {
		core = before
	}
	return pypiPrereleaseRegex.MatchString(core)
}

// FetchPyPILatestVersion queries PyPI's JSON API for the latest stable released version of pkgName.
func FetchPyPILatestVersion(ctx context.Context, client *http.Client, pkgName string) (string, error) {
	endpoint := fmt.Sprintf("https://pypi.org/pypi/%s/json", url.PathEscape(pkgName))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var data pypiResponse
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return "", fmt.Errorf("invalid json: %w", err)
	}
	latest := strings.TrimSpace(data.Info.Version)
	if latest == "" || !isPyPIPrerelease(latest) || len(data.Releases) == 0 {
		return latest, nil
	}

	bestStable := ""
	for verStr, files := range data.Releases {
		v := strings.TrimSpace(verStr)
		if v == "" || isPyPIPrerelease(v) || len(files) == 0 {
			continue
		}
		hasLiveFile := false
		for _, f := range files {
			if !f.Yanked {
				hasLiveFile = true
				break
			}
		}
		if !hasLiveFile {
			continue
		}
		if bestStable == "" || version.Compare("pip", bestStable, v) < 0 {
			bestStable = v
		}
	}
	if bestStable != "" {
		return bestStable, nil
	}
	return latest, nil
}
