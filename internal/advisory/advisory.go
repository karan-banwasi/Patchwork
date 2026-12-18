// Package advisory provides opt-in lookups against public advisory and registry APIs.
package advisory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

func Ecosystem(manager string) string {
	switch manager {
	case "npm", "pnpm", "bun":
		return "npm"
	case "uv", "pipx":
		return "PyPI"
	case "cargo":
		return "crates.io"
	case "gem":
		return "RubyGems"
	case "dotnet":
		return "NuGet"
	}
	return ""
}

type query struct {
	Package map[string]string `json:"package"`
	Version string            `json:"version"`
	Page    string            `json:"page_token,omitempty"`
}
type result struct {
	Vulns []struct {
		ID string `json:"id"`
	} `json:"vulns"`
	Next string `json:"next_page_token"`
}

func request(ctx context.Context, client *http.Client, endpoint string, payload any, out any) error {
	var body io.Reader
	method := http.MethodGet
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Patchwork-CLI")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", req.URL.Host, resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

// Lookup preserves OSV query ordering and follows pagination independently per package.
func Lookup(ctx context.Context, client *http.Client, pkgs []pm.InstalledPackage) ([][]string, error) {
	ids := make([][]string, len(pkgs))
	for start := 0; start < len(pkgs); start += 100 {
		var pending []int
		for i := start; i < min(start+100, len(pkgs)); i++ {
			pending = append(pending, i)
		}
		pages := map[int]string{}
		for round := 0; len(pending) > 0; round++ {
			if round >= 100 {
				return nil, fmt.Errorf("OSV pagination limit exceeded")
			}
			var qs []query
			for _, i := range pending {
				p := pkgs[i]
				eco := Ecosystem(p.ManagerName)
				if eco == "" || p.Version == "" || p.ID == "" {
					return nil, fmt.Errorf("unsupported package or missing version: %s/%s", p.ManagerName, p.ID)
				}
				qs = append(qs, query{map[string]string{"ecosystem": eco, "name": p.ID}, p.Version, pages[i]})
			}
			var response struct {
				Results []result `json:"results"`
			}
			if err := request(ctx, client, "https://api.osv.dev/v1/querybatch", map[string]any{"queries": qs}, &response); err != nil {
				return nil, err
			}
			if len(response.Results) != len(qs) {
				return nil, fmt.Errorf("incomplete OSV response")
			}
			var next []int
			for j, r := range response.Results {
				i := pending[j]
				for _, v := range r.Vulns {
					if v.ID == "" {
						return nil, fmt.Errorf("missing advisory ID")
					}
					ids[i] = append(ids[i], v.ID)
				}
				if r.Next != "" {
					pages[i] = r.Next
					next = append(next, i)
				}
			}
			pending = next
		}
	}
	return ids, nil
}

func escapeNpmPackageName(name string) string {
	return strings.ReplaceAll(url.PathEscape(name), "%40", "@")
}

func skipJSONContainer(dec *json.Decoder, open json.Delim, depth int) error {
	if depth > 256 {
		return fmt.Errorf("JSON nesting depth exceeded")
	}
	switch open {
	case '{':
		for dec.More() {
			if _, err := dec.Token(); err != nil {
				return err
			}
			if err := skipJSONValue(dec, depth+1); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	case '[':
		for dec.More() {
			if err := skipJSONValue(dec, depth+1); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	default:
		return fmt.Errorf("unexpected JSON delimiter %q", open)
	}
}

func skipJSONValue(dec *json.Decoder, depth int) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if delim, ok := tok.(json.Delim); ok {
		return skipJSONContainer(dec, delim, depth)
	}
	return nil
}

func decodeNpmTimeMap(r io.Reader, targetVersion string) (time.Time, error) {
	dec := json.NewDecoder(io.LimitReader(r, 128<<20))
	tok, err := dec.Token()
	if err != nil {
		return time.Time{}, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return time.Time{}, fmt.Errorf("unexpected npm metadata token %T", tok)
	}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return time.Time{}, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return time.Time{}, fmt.Errorf("unexpected npm metadata key %T", keyTok)
		}
		if key != "time" {
			if err := skipJSONValue(dec, 0); err != nil {
				return time.Time{}, err
			}
			continue
		}
		valTok, err := dec.Token()
		if err != nil {
			return time.Time{}, err
		}
		if delim, ok := valTok.(json.Delim); !ok || delim != '{' {
			if ok {
				if err := skipJSONContainer(dec, delim, 1); err != nil {
					return time.Time{}, err
				}
			}
			return time.Time{}, nil
		}
		for dec.More() {
			verTok, err := dec.Token()
			if err != nil {
				return time.Time{}, err
			}
			verKey, ok := verTok.(string)
			if !ok {
				return time.Time{}, fmt.Errorf("unexpected npm time key %T", verTok)
			}
			vTok, err := dec.Token()
			if err != nil {
				return time.Time{}, err
			}
			if delim, isDelim := vTok.(json.Delim); isDelim {
				if err := skipJSONContainer(dec, delim, 2); err != nil {
					return time.Time{}, err
				}
				continue
			}
			tsStr, isStr := vTok.(string)
			if !isStr || verKey != targetVersion {
				continue
			}
			if parsed, err := time.Parse(time.RFC3339Nano, tsStr); err == nil {
				return parsed, nil
			}
			if parsed, err := time.Parse(time.RFC3339, tsStr); err == nil {
				return parsed, nil
			}
			return time.Time{}, nil
		}
		if _, err := dec.Token(); err != nil {
			return time.Time{}, err
		}
		return time.Time{}, nil
	}
	return time.Time{}, nil
}

func fetchNpmPublishTime(ctx context.Context, client *http.Client, pkgName, targetVersion string) (time.Time, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://registry.npmjs.org/"+escapeNpmPackageName(pkgName), nil)
	if err != nil {
		return time.Time{}, err
	}
	req.Header.Set("User-Agent", "Patchwork-CLI")
	resp, err := client.Do(req)
	if err != nil {
		return time.Time{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return time.Time{}, fmt.Errorf("%s: %s", req.URL.Host, resp.Status)
	}
	return decodeNpmTimeMap(resp.Body, targetVersion)
}

func Published(ctx context.Context, client *http.Client, p pm.PackageUpdate) (time.Time, error) {
	name, v := url.PathEscape(p.Id), url.PathEscape(p.AvailableVersion)
	var published time.Time
	switch Ecosystem(p.ManagerName) {
	case "npm":
		t, err := fetchNpmPublishTime(ctx, client, p.Id, p.AvailableVersion)
		if err != nil {
			return published, err
		}
		published = t
	case "PyPI":
		var data struct {
			URLs []struct {
				Time time.Time `json:"upload_time_iso_8601"`
			} `json:"urls"`
		}
		if err := request(ctx, client, "https://pypi.org/pypi/"+name+"/"+v+"/json", nil, &data); err != nil {
			return published, err
		}
		for _, f := range data.URLs {
			if f.Time.After(published) {
				published = f.Time
			}
		}
	case "crates.io":
		var data struct {
			Version struct {
				Time time.Time `json:"created_at"`
			} `json:"version"`
		}
		if err := request(ctx, client, "https://crates.io/api/v1/crates/"+name+"/"+v, nil, &data); err != nil {
			return published, err
		}
		published = data.Version.Time
	}
	if published.IsZero() {
		return published, fmt.Errorf("publication date unavailable for %s:%s", p.ManagerName, p.Id)
	}
	return published, nil
}

func Filter(ctx context.Context, client *http.Client, pkgs []pm.PackageUpdate, security bool, age time.Duration, exceptSecurity bool, w io.Writer) ([]pm.PackageUpdate, error) {
	var queries []pm.InstalledPackage
	indexes := map[int]int{}
	if security || exceptSecurity {
		for i, p := range pkgs {
			if Ecosystem(p.ManagerName) == "" || p.Version == "" || p.AvailableVersion == "" {
				fmt.Fprintf(w, "No advisory coverage for %s:%s\n", p.ManagerName, p.Id)
				continue
			}
			indexes[i] = len(queries)
			for _, v := range []string{p.Version, p.AvailableVersion} {
				queries = append(queries, pm.InstalledPackage{ID: p.Id, ManagerName: p.ManagerName, Version: v})
			}
		}
	}
	ids, err := Lookup(ctx, client, queries)
	if err != nil {
		return nil, err
	}
	var out []pm.PackageUpdate
	for i, p := range pkgs {
		j, ok := indexes[i]
		fix := ok && len(ids[j]) > 0 && len(ids[j+1]) == 0
		if security && !fix {
			continue
		}
		if age > 0 && !(exceptSecurity && fix) {
			date, err := Published(ctx, client, p)
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				fmt.Fprintf(w, "Skipping %s: %v\n", p.Id, err)
				continue
			}
			if time.Since(date) < age {
				fmt.Fprintf(w, "Skipping %s: newer than %s\n", p.Id, age)
				continue
			}
		}
		out = append(out, p)
	}
	return out, nil
}
