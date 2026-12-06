package httputil

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestClient_Offline(t *testing.T) {
	client := NewClient(WithOffline(true))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.com", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	_, err = client.Do(req)
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("expected ErrOffline, got: %v", err)
	}
}

func TestClient_UserAgentInjection(t *testing.T) {
	var capturedUA string
	mockRT := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		capturedUA = req.Header.Get("User-Agent")
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("ok")),
			Header:     make(http.Header),
		}, nil
	})

	customUA := "CustomAgent/1.0"
	client := NewClient(WithTransport(mockRT), WithUserAgent(customUA))

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.com/test", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if capturedUA != customUA {
		t.Errorf("expected User-Agent %q, got %q", customUA, capturedUA)
	}
}

func TestClient_RetryOn429(t *testing.T) {
	var attempts int32
	mockRT := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		curr := atomic.AddInt32(&attempts, 1)
		if curr <= 2 {
			resp := &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("rate limited")),
			}
			resp.Header.Set("Retry-After", "0")
			return resp, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("success")),
		}, nil
	})

	client := NewClient(
		WithTransport(mockRT),
		WithMaxRetries(3),
		WithBaseDelay(1*time.Millisecond),
		WithMaxDelay(10*time.Millisecond),
	)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.com/retry429", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("expected success after retry, got: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}
	if attempts != 3 {
		t.Errorf("expected 3 attempts, got %d", attempts)
	}
}

func TestClient_RetryOn500(t *testing.T) {
	var attempts int32
	mockRT := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		curr := atomic.AddInt32(&attempts, 1)
		if curr == 1 {
			return &http.Response{
				StatusCode: http.StatusInternalServerError,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("server error")),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("recovered")),
		}, nil
	})

	client := NewClient(
		WithTransport(mockRT),
		WithMaxRetries(2),
		WithBaseDelay(1*time.Millisecond),
	)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.com/retry500", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}
	if attempts != 2 {
		t.Errorf("expected 2 attempts, got %d", attempts)
	}
}

func TestClient_NonIdempotentNotRetried(t *testing.T) {
	var attempts int32
	mockRT := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		atomic.AddInt32(&attempts, 1)
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("server error")),
		}, nil
	})

	client := NewClient(
		WithTransport(mockRT),
		WithMaxRetries(3),
		WithBaseDelay(1*time.Millisecond),
	)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://example.com/post", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "text/plain")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if attempts != 1 {
		t.Errorf("expected non-idempotent POST to only be attempted once, got %d", attempts)
	}
}

func TestClient_PostWithGetBodyRetried(t *testing.T) {
	var attempts int32
	var seenBodies []string
	mockRT := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		bodyBytes, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatalf("failed to read request body: %v", err)
		}
		seenBodies = append(seenBodies, string(bodyBytes))
		curr := atomic.AddInt32(&attempts, 1)
		if curr == 1 {
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("unavailable")),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("ok")),
		}, nil
	})

	client := NewClient(
		WithTransport(mockRT),
		WithMaxRetries(2),
		WithBaseDelay(1*time.Millisecond),
	)

	payload := `{"query":"test"}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://example.com/query", bytes.NewReader([]byte(payload)))
	if err != nil {
		t.Fatalf("NewRequest failed: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("Do failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if attempts != 2 {
		t.Errorf("expected 2 attempts for rewindable POST, got %d", attempts)
	}
	if len(seenBodies) != 2 || seenBodies[0] != payload || seenBodies[1] != payload {
		t.Errorf("expected request body to be rewound on retry, got %v", seenBodies)
	}
}

func TestClient_ContextCanceledStopsRetry(t *testing.T) {
	mockRT := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusServiceUnavailable,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("service unavailable")),
		}, nil
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	client := NewClient(
		WithTransport(mockRT),
		WithMaxRetries(5),
		WithBaseDelay(50*time.Millisecond),
	)

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://example.com/timeout", nil)
	_, err := client.Do(req)
	if err == nil {
		t.Fatalf("expected context timeout error, got nil")
	}
}

func TestRetryTransport_DoesNotMutateCallerRequestAndRewindsOnlyOnRetry(t *testing.T) {
	var attempts int32
	var getBodyCalls int32

	mockRT := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		n := atomic.AddInt32(&attempts, 1)
		if req.Body != nil {
			_, _ = io.ReadAll(req.Body)
		}
		if n == 1 {
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Header:     http.Header{"Retry-After": []string{"1"}},
				Body:       io.NopCloser(strings.NewReader("retry")),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("ok")),
		}, nil
	})

	rt := &RetryTransport{
		Base:       mockRT,
		MaxRetries: 2,
		BaseDelay:  1 * time.Millisecond,
		MaxDelay:   5 * time.Millisecond,
		UserAgent:  "Patchwork-Test",
	}

	origBody := io.NopCloser(strings.NewReader("hello"))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://example.com/submit", origBody)
	if err != nil {
		t.Fatal(err)
	}
	req.GetBody = func() (io.ReadCloser, error) {
		atomic.AddInt32(&getBodyCalls, 1)
		return io.NopCloser(strings.NewReader("hello")), nil
	}

	resp, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if req.Header.Get("User-Agent") != "" {
		t.Errorf("caller request User-Agent was mutated: %q", req.Header.Get("User-Agent"))
	}
	if req.Body != origBody {
		t.Errorf("caller request Body was mutated")
	}
	if getBodyCalls != 1 {
		t.Errorf("expected GetBody to be called exactly once on retry (not on attempt 0), got %d", getBodyCalls)
	}
}

func TestClient_PatchworkOfflineEnvAndCalculateDelay(t *testing.T) {
	t.Setenv("PATCHWORK_OFFLINE", "true")
	called := false
	client := NewClient(WithTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		called = true
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
	})))

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.com", nil)
	_, err := client.Do(req)
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("expected ErrOffline when PATCHWORK_OFFLINE=true, got %v", err)
	}
	if called {
		t.Fatalf("transport should not be called in offline mode")
	}

	// Verify MaxDelay == 0 does not clamp backoff to 0 and 503 Retry-After is honored
	rtNoMax := &RetryTransport{BaseDelay: 10 * time.Millisecond, MaxDelay: 0}
	if d := rtNoMax.calculateDelay(2, nil); d < 20*time.Millisecond {
		t.Errorf("expected backoff >= 20ms when MaxDelay=0, got %s", d)
	}
	if d := rtNoMax.calculateDelay(1, &http.Response{
		StatusCode: http.StatusServiceUnavailable,
		Header:     http.Header{"Retry-After": []string{"2"}},
	}); d != 2*time.Second {
		t.Errorf("expected 503 Retry-After=2 to return 2s, got %s", d)
	}
}

func TestFetchPyPILatestVersion_SkipsPrereleaseAndYanked(t *testing.T) {
	payload := `{
		"info": {"version": "2.0.0a1"},
		"releases": {
			"1.8.0": [{"yanked": false}],
			"1.9.0": [{"yanked": false}],
			"1.9.1": [{"yanked": true}],
			"2.0.0a1": [{"yanked": false}]
		}
	}`
	client := NewClient(WithTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(payload)),
		}, nil
	})))

	got, err := FetchPyPILatestVersion(context.Background(), client, "demo")
	if err != nil {
		t.Fatalf("FetchPyPILatestVersion failed: %v", err)
	}
	if got != "1.9.0" {
		t.Errorf("expected highest non-yanked stable release 1.9.0, got %q", got)
	}

	// Prerelease-only package falls back to info.version
	preOnlyPayload := `{
		"info": {"version": "0.1.0rc1"},
		"releases": {
			"0.1.0rc1": [{"yanked": false}]
		}
	}`
	clientPreOnly := NewClient(WithTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(preOnlyPayload)),
		}, nil
	})))
	gotPre, err := FetchPyPILatestVersion(context.Background(), clientPreOnly, "preonly")
	if err != nil {
		t.Fatalf("FetchPyPILatestVersion pre-only failed: %v", err)
	}
	if gotPre != "0.1.0rc1" {
		t.Errorf("expected fallback 0.1.0rc1, got %q", gotPre)
	}
}
