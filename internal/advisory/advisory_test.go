package advisory

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestFilter(t *testing.T) {
	calls := 0
	c := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		calls++
		body, _ := io.ReadAll(req.Body)
		if req.URL.Host != "api.osv.dev" || !strings.Contains(string(body), "demo") {
			t.Fatal(req.URL, string(body))
		}
		result := `{"results":[{"next_page_token":"more"},{}]}`
		if calls == 2 {
			if !strings.Contains(string(body), "more") {
				t.Fatal(string(body))
			}
			result = `{"results":[{"vulns":[{"id":"OSV-1"}]}]}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(result))}, nil
	})}
	pkgs := []pm.PackageUpdate{{ManagerName: "npm", Id: "demo", Version: "1", AvailableVersion: "2"}, {ManagerName: "brew", Id: "other"}}
	selected, err := Filter(t.Context(), c, pkgs, true, 0, false, io.Discard)
	if err != nil || len(selected) != 1 || calls != 2 {
		t.Fatal(selected, err, calls)
	}
}

func TestAgeAndUnsupportedCoverage(t *testing.T) {
	c := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "registry.npmjs.org" {
			t.Fatal(req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"time":{"1.0.1":"2020-01-01T00:00:00Z","1.0.2":"2099-01-01T00:00:00Z"}}`))}, nil
	})}
	selected, err := Filter(t.Context(), c, []pm.PackageUpdate{{Id: "a", ManagerName: "npm", AvailableVersion: "1.0.1"}, {Id: "b", ManagerName: "npm", AvailableVersion: "1.0.2"}, {Id: "c", ManagerName: "brew"}}, false, 24*time.Hour, false, io.Discard)
	if err != nil || len(selected) != 1 || selected[0].Id != "a" {
		t.Fatal(selected, err)
	}
}
