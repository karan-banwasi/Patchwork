package cmd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func requireJQ(t *testing.T, bashPath string) {
	t.Helper()
	if _, err := exec.LookPath("jq"); err == nil {
		return
	}
	if err := exec.CommandContext(t.Context(), bashPath, "-c", "command -v jq >/dev/null 2>&1").Run(); err == nil {
		return
	}
	t.Skip("jq is required for Dependabot Nix sync script tests")
}

func runRepoScript(t *testing.T, bashPath, scriptName string, extraEnv map[string]string, args ...string) (string, error) {
	t.Helper()
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("failed to locate repository root: %v", err)
	}
	scriptPath := filepath.ToSlash(filepath.Join(repoRoot, "scripts", scriptName))
	cmdArgs := append([]string{scriptPath}, args...)
	c := exec.CommandContext(t.Context(), bashPath, cmdArgs...)

	stripped := map[string]bool{
		"GITHUB_OUTPUT":       true,
		"GITHUB_STEP_SUMMARY": true,
		"GITHUB_ACTIONS":      true,
		"GH_CMD":              true,
		"GIT_CMD":             true,
		"GH_TOKEN":            true,
		"GH_REPO":             true,
		"HEAD_SHA":            true,
		"HEAD_BRANCH":         true,
		"HEAD_REPO":           true,
		"BASE_BRANCH":         true,
		"PR_NUMBER_HINT":      true,
		"HEAD_TREE_SHA":       true,
		"EXPECTED_HASH":       true,
	}
	baseEnv := make([]string, 0, len(os.Environ())+len(extraEnv))
	for _, entry := range os.Environ() {
		k, _, ok := strings.Cut(entry, "=")
		if !ok || stripped[strings.ToUpper(k)] {
			continue
		}
		baseEnv = append(baseEnv, entry)
	}
	for k, v := range extraEnv {
		baseEnv = append(baseEnv, k+"="+v)
	}
	c.Env = baseEnv

	out, err := c.CombinedOutput()
	return string(out), err
}

func runGitCommand(t *testing.T, dir string, args ...string) string {
	t.Helper()
	fullArgs := append([]string{"-C", dir}, args...)
	out, err := exec.CommandContext(t.Context(), "git", fullArgs...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(strings.ReplaceAll(string(out), "\r", ""))
}

type testNixRepo struct {
	dir          string
	mainSHA      string
	flakeBlob    string
	lockBlob     string
	goModBlob    string
	goSumBlob    string
	origFlake    []byte
	currentHash  string
	newHashValue string
}

func setupTestNixRepo(t *testing.T) testNixRepo {
	t.Helper()
	dir := t.TempDir()

	if out, err := exec.CommandContext(t.Context(), "git", "-c", "init.defaultBranch=main", "init", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %v\n%s", err, string(out))
	}
	runGitCommand(t, dir, "config", "core.autocrlf", "false")
	runGitCommand(t, dir, "config", "user.name", "Test User")
	runGitCommand(t, dir, "config", "user.email", "test@example.com")

	flakeBytes, err := os.ReadFile(filepath.Join("..", "flake.nix"))
	if err != nil {
		t.Fatalf("failed to read repository flake.nix: %v", err)
	}
	flakeBytes = bytes.ReplaceAll(flakeBytes, []byte("\r\n"), []byte("\n"))
	re := regexp.MustCompile(`(?m)^\s*vendorHash\s*=\s*"([^"]*)";\s*$`)
	matches := re.FindSubmatch(flakeBytes)
	if len(matches) != 2 {
		t.Fatalf("failed to parse vendorHash from repository flake.nix")
	}

	files := map[string][]byte{
		"flake.nix":  flakeBytes,
		"flake.lock": []byte("{\"version\":7}\n"),
		"go.mod":     []byte("module example.com/test\n\ngo 1.27.4\n"),
		"go.sum":     []byte("example.com/dep v1.0.0 h1:abc=\n"),
		"README.md":  []byte("# Test Repo\n"),
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0644); err != nil {
			t.Fatalf("failed to write %s: %v", name, err)
		}
	}

	runGitCommand(t, dir, "add", ".")
	runGitCommand(t, dir, "commit", "-m", "initial")

	return testNixRepo{
		dir:          dir,
		mainSHA:      runGitCommand(t, dir, "rev-parse", "HEAD"),
		flakeBlob:    runGitCommand(t, dir, "rev-parse", "HEAD:flake.nix"),
		lockBlob:     runGitCommand(t, dir, "rev-parse", "HEAD:flake.lock"),
		goModBlob:    runGitCommand(t, dir, "rev-parse", "HEAD:go.mod"),
		goSumBlob:    runGitCommand(t, dir, "rev-parse", "HEAD:go.sum"),
		origFlake:    flakeBytes,
		currentHash:  string(matches[1]),
		newHashValue: "sha256-BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=",
	}
}

func writeValidateMockGH(t *testing.T, routes map[string]any) string {
	t.Helper()
	mockDir := t.TempDir()
	var routeLines []string
	idx := 0
	for endpoint, payload := range routes {
		idx++
		filename := filepath.Join(mockDir, "resp_"+strconv.Itoa(idx)+".json")
		var raw []byte
		switch v := payload.(type) {
		case string:
			raw = []byte(v)
		default:
			var err error
			raw, err = json.Marshal(v)
			if err != nil {
				t.Fatalf("failed to marshal fixture for %s: %v", endpoint, err)
			}
		}
		if err := os.WriteFile(filename, raw, 0644); err != nil {
			t.Fatalf("failed to write fixture %s: %v", filename, err)
		}
		routeLines = append(routeLines, endpoint+"\t"+filepath.Base(filename))
	}

	routesFile := filepath.Join(mockDir, "routes.tsv")
	if err := os.WriteFile(routesFile, []byte(strings.Join(routeLines, "\n")+"\n"), 0644); err != nil {
		t.Fatalf("failed to write routes.tsv: %v", err)
	}

	mockGH := filepath.Join(mockDir, "mock-gh.sh")
	mockScript := strings.Join([]string{
		"#!/usr/bin/env bash",
		"set -euo pipefail",
		"if [ \"${1:-}\" != \"api\" ]; then",
		"  echo \"unexpected gh subcommand: ${1:-}\" >&2",
		"  exit 1",
		"fi",
		"shift",
		"ENDPOINT=\"\"",
		"while [ \"$#\" -gt 0 ]; do",
		"  case \"$1\" in",
		"    --paginate)",
		"      shift",
		"      ;;",
		"    --method|-X|--input|-H)",
		"      shift 2",
		"      ;;",
		"    -*)",
		"      shift",
		"      ;;",
		"    *)",
		"      ENDPOINT=\"$1\"",
		"      break",
		"      ;;",
		"  esac",
		"done",
		"MOCK_DIR='" + filepath.ToSlash(mockDir) + "'",
		"RESP_FILE=$(awk -F'\\t' -v ep=\"$ENDPOINT\" '$1 == ep { print $2; exit }' \"${MOCK_DIR}/routes.tsv\" | tr -d '\\r')",
		"if [ -z \"$RESP_FILE\" ] || [ ! -f \"${MOCK_DIR}/${RESP_FILE}\" ]; then",
		"  echo \"unexpected gh api endpoint: $ENDPOINT\" >&2",
		"  exit 1",
		"fi",
		"cat \"${MOCK_DIR}/${RESP_FILE}\"",
		"",
	}, "\n")
	if err := os.WriteFile(mockGH, []byte(mockScript), 0755); err != nil {
		t.Fatalf("failed to write mock-gh.sh: %v", err)
	}
	return mockGH
}

func parseGitHubOutputs(t *testing.T, path string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read GITHUB_OUTPUT %s: %v", path, err)
	}
	out := make(map[string]string)
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("malformed GITHUB_OUTPUT line %q", line)
		}
		out[k] = v
	}
	return out
}

func TestValidateDependabotNixSyncScript(t *testing.T) {
	bashPath := findWorkingBash(t)
	requireJQ(t, bashPath)

	const (
		repo          = "karan-banwasi/Patchwork"
		headSHA       = "1111111111111111111111111111111111111111"
		headBranch    = "dependabot/go_modules/golang.org/x/sys-0.51.0"
		headTreeSHA   = "2222222222222222222222222222222222222222"
		newGoModBlob  = "3333333333333333333333333333333333333333"
		newGoSumBlob  = "4444444444444444444444444444444444444444"
		mergeBaseTree = "5555555555555555555555555555555555555555"
	)

	makeValidRoutes := func(tr testNixRepo, mergeBaseSHA string) map[string]any {
		return map[string]any{
			"repos/" + repo + "/commits/" + headSHA + "/pulls": []map[string]any{
				{
					"number": 89,
					"state":  "open",
					"base": map[string]any{
						"ref":  "main",
						"repo": map[string]any{"full_name": repo},
					},
					"head": map[string]any{
						"ref":  headBranch,
						"sha":  headSHA,
						"repo": map[string]any{"full_name": repo},
					},
				},
			},
			"repos/" + repo + "/pulls/89": map[string]any{
				"number":        89,
				"state":         "open",
				"user":          map[string]any{"login": "dependabot[bot]"},
				"changed_files": 2,
				"base": map[string]any{
					"ref":  "main",
					"repo": map[string]any{"full_name": repo},
				},
				"head": map[string]any{
					"ref":  headBranch,
					"sha":  headSHA,
					"repo": map[string]any{"full_name": repo},
				},
			},
			"repos/" + repo + "/pulls/89/files": []map[string]any{
				{"filename": "go.mod", "status": "modified", "previous_filename": nil},
				{"filename": "go.sum", "status": "modified", "previous_filename": nil},
			},
			"repos/" + repo + "/compare/" + tr.mainSHA + "..." + headSHA: map[string]any{
				"merge_base_commit": map[string]any{
					"sha":    mergeBaseSHA,
					"commit": map[string]any{"tree": map[string]any{"sha": mergeBaseTree}},
				},
				"files": []map[string]any{
					{"filename": "go.mod", "status": "modified", "previous_filename": nil},
					{"filename": "go.sum", "status": "modified", "previous_filename": nil},
				},
			},
			"repos/" + repo + "/git/trees/" + mergeBaseTree: map[string]any{
				"truncated": false,
				"tree": []map[string]any{
					{"path": "flake.nix", "mode": "100644", "type": "blob", "sha": tr.flakeBlob},
					{"path": "flake.lock", "mode": "100644", "type": "blob", "sha": tr.lockBlob},
					{"path": "go.mod", "mode": "100644", "type": "blob", "sha": tr.goModBlob},
					{"path": "go.sum", "mode": "100644", "type": "blob", "sha": tr.goSumBlob},
				},
			},
			"repos/" + repo + "/git/commits/" + headSHA: map[string]any{
				"sha":  headSHA,
				"tree": map[string]any{"sha": headTreeSHA},
			},
			"repos/" + repo + "/git/trees/" + headTreeSHA: map[string]any{
				"truncated": false,
				"tree": []map[string]any{
					{"path": "flake.nix", "mode": "100644", "type": "blob", "sha": tr.flakeBlob},
					{"path": "flake.lock", "mode": "100644", "type": "blob", "sha": tr.lockBlob},
					{"path": "go.mod", "mode": "100644", "type": "blob", "sha": newGoModBlob},
					{"path": "go.sum", "mode": "100644", "type": "blob", "sha": newGoSumBlob},
				},
			},
		}
	}

	t.Run("rejects invalid CLI arguments and missing git checkout", func(t *testing.T) {
		tr := setupTestNixRepo(t)
		mockGH := writeValidateMockGH(t, map[string]any{})

		cases := []struct {
			name string
			args []string
		}{
			{
				name: "invalid repo",
				args: []string{"--root", filepath.ToSlash(tr.dir), "--repo", "bad-repo", "--head-sha", headSHA, "--head-branch", headBranch, "--head-repo", repo},
			},
			{
				name: "invalid head sha",
				args: []string{"--root", filepath.ToSlash(tr.dir), "--repo", repo, "--head-sha", "not-a-sha", "--head-branch", headBranch, "--head-repo", repo},
			},
			{
				name: "non-numeric pr hint",
				args: []string{"--root", filepath.ToSlash(tr.dir), "--repo", repo, "--head-sha", headSHA, "--head-branch", headBranch, "--head-repo", repo, "--pr-number", "abc"},
			},
			{
				name: "non-git root",
				args: []string{"--root", filepath.ToSlash(t.TempDir()), "--repo", repo, "--head-sha", headSHA, "--head-branch", headBranch, "--head-repo", repo},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				out, err := runRepoScript(t, bashPath, "validate-dependabot-nix-sync.sh", map[string]string{
					"GH_CMD": filepath.ToSlash(mockGH),
				}, tc.args...)
				if err == nil {
					t.Fatalf("expected non-zero exit for %s, got:\n%s", tc.name, out)
				}
			})
		}
	})

	t.Run("accepts valid dependabot PR when workflow_run pull_requests hint is empty", func(t *testing.T) {
		tr := setupTestNixRepo(t)
		mockGH := writeValidateMockGH(t, makeValidRoutes(tr, tr.mainSHA))
		outputFile := filepath.Join(t.TempDir(), "github.out")
		summaryFile := filepath.Join(t.TempDir(), "summary.md")

		out, err := runRepoScript(t, bashPath, "validate-dependabot-nix-sync.sh", map[string]string{
			"GH_CMD":              filepath.ToSlash(mockGH),
			"GITHUB_OUTPUT":       filepath.ToSlash(outputFile),
			"GITHUB_STEP_SUMMARY": filepath.ToSlash(summaryFile),
		},
			"--root", filepath.ToSlash(tr.dir),
			"--repo", repo,
			"--head-sha", headSHA,
			"--head-branch", headBranch,
			"--head-repo", repo,
			"--base-branch", "main",
			"--github-output",
			"--summary",
		)
		if err != nil {
			t.Fatalf("expected validation to succeed, got %v:\n%s", err, out)
		}

		got := parseGitHubOutputs(t, outputFile)
		want := map[string]string{
			"eligible":        "true",
			"pr_number":       "89",
			"head_ref":        headBranch,
			"head_sha":        headSHA,
			"head_tree_sha":   headTreeSHA,
			"go_mod_blob_sha": newGoModBlob,
			"go_sum_blob_sha": newGoSumBlob,
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("GITHUB_OUTPUT[%q] = %q, want %q (all=%v)", k, got[k], v, got)
			}
		}

		summaryBytes, err := os.ReadFile(summaryFile)
		if err != nil {
			t.Fatalf("failed to read summary: %v", err)
		}
		if !strings.Contains(string(summaryBytes), "PR #89") {
			t.Fatalf("expected PR #89 in summary, got:\n%s", string(summaryBytes))
		}
	})

	t.Run("accepts valid PR when main advanced only unrelated files since merge_base", func(t *testing.T) {
		tr := setupTestNixRepo(t)
		earlierSHA := tr.mainSHA
		if err := os.WriteFile(filepath.Join(tr.dir, "README.md"), []byte("# Updated\n"), 0644); err != nil {
			t.Fatalf("failed to update README.md: %v", err)
		}
		runGitCommand(t, tr.dir, "add", "README.md")
		runGitCommand(t, tr.dir, "commit", "-m", "docs update")
		tr.mainSHA = runGitCommand(t, tr.dir, "rev-parse", "HEAD")

		mockGH := writeValidateMockGH(t, makeValidRoutes(tr, earlierSHA))
		outputFile := filepath.Join(t.TempDir(), "github.out")

		out, err := runRepoScript(t, bashPath, "validate-dependabot-nix-sync.sh", map[string]string{
			"GH_CMD":        filepath.ToSlash(mockGH),
			"GITHUB_OUTPUT": filepath.ToSlash(outputFile),
		},
			"--root", filepath.ToSlash(tr.dir),
			"--repo", repo,
			"--head-sha", headSHA,
			"--head-branch", headBranch,
			"--head-repo", repo,
			"--github-output",
		)
		if err != nil {
			t.Fatalf("expected validation to succeed, got %v:\n%s", err, out)
		}
		if got := parseGitHubOutputs(t, outputFile); got["eligible"] != "true" {
			t.Fatalf("expected eligible=true, got %v", got)
		}
	})

	t.Run("accepts valid PR modifying only go.mod", func(t *testing.T) {
		tr := setupTestNixRepo(t)
		routes := makeValidRoutes(tr, tr.mainSHA)
		pr := routes["repos/"+repo+"/pulls/89"].(map[string]any)
		pr["changed_files"] = 1
		routes["repos/"+repo+"/pulls/89/files"] = []map[string]any{
			{"filename": "go.mod", "status": "modified", "previous_filename": nil},
		}
		compare := routes["repos/"+repo+"/compare/"+tr.mainSHA+"..."+headSHA].(map[string]any)
		compare["files"] = []map[string]any{
			{"filename": "go.mod", "status": "modified", "previous_filename": nil},
		}
		routes["repos/"+repo+"/git/trees/"+headTreeSHA] = map[string]any{
			"truncated": false,
			"tree": []map[string]any{
				{"path": "flake.nix", "mode": "100644", "type": "blob", "sha": tr.flakeBlob},
				{"path": "flake.lock", "mode": "100644", "type": "blob", "sha": tr.lockBlob},
				{"path": "go.mod", "mode": "100644", "type": "blob", "sha": newGoModBlob},
				{"path": "go.sum", "mode": "100644", "type": "blob", "sha": tr.goSumBlob},
			},
		}

		mockGH := writeValidateMockGH(t, routes)
		outputFile := filepath.Join(t.TempDir(), "github.out")

		out, err := runRepoScript(t, bashPath, "validate-dependabot-nix-sync.sh", map[string]string{
			"GH_CMD":        filepath.ToSlash(mockGH),
			"GITHUB_OUTPUT": filepath.ToSlash(outputFile),
		},
			"--root", filepath.ToSlash(tr.dir),
			"--repo", repo,
			"--head-sha", headSHA,
			"--head-branch", headBranch,
			"--head-repo", repo,
			"--github-output",
		)
		if err != nil {
			t.Fatalf("expected go.mod-only PR to succeed, got %v:\n%s", err, out)
		}
		got := parseGitHubOutputs(t, outputFile)
		if got["eligible"] != "true" || got["go_mod_blob_sha"] != newGoModBlob || got["go_sum_blob_sha"] != tr.goSumBlob {
			t.Fatalf("unexpected outputs: %v", got)
		}
	})

	t.Run("handles paginated /pulls/files JSON arrays", func(t *testing.T) {
		tr := setupTestNixRepo(t)
		routes := makeValidRoutes(tr, tr.mainSHA)
		routes["repos/"+repo+"/pulls/89/files"] = "[{\"filename\":\"go.mod\",\"status\":\"modified\",\"previous_filename\":null}]\n[{\"filename\":\"go.sum\",\"status\":\"modified\",\"previous_filename\":null}]\n"

		mockGH := writeValidateMockGH(t, routes)
		outputFile := filepath.Join(t.TempDir(), "github.out")

		out, err := runRepoScript(t, bashPath, "validate-dependabot-nix-sync.sh", map[string]string{
			"GH_CMD":        filepath.ToSlash(mockGH),
			"GITHUB_OUTPUT": filepath.ToSlash(outputFile),
		},
			"--root", filepath.ToSlash(tr.dir),
			"--repo", repo,
			"--head-sha", headSHA,
			"--head-branch", headBranch,
			"--head-repo", repo,
			"--github-output",
		)
		if err != nil {
			t.Fatalf("expected paginated /files check to succeed, got %v:\n%s", err, out)
		}
		if got := parseGitHubOutputs(t, outputFile); got["eligible"] != "true" {
			t.Fatalf("expected eligible=true, got %v", got)
		}
	})

	t.Run("skips ineligible PRs safely", func(t *testing.T) {
		skipCases := []struct {
			name       string
			headRepo   string
			headBranch string
			mutate     func(t *testing.T, tr testNixRepo, routes map[string]any)
			wantReason string
		}{
			{
				name:       "fork repository",
				headRepo:   "attacker/Patchwork",
				headBranch: headBranch,
				wantReason: "does not match",
			},
			{
				name:       "protected head branch main",
				headRepo:   repo,
				headBranch: "main",
				wantReason: "Unsafe or invalid head branch",
			},
			{
				name:       "non-dependabot author",
				headRepo:   repo,
				headBranch: headBranch,
				mutate: func(_ *testing.T, _ testNixRepo, routes map[string]any) {
					pr := routes["repos/"+repo+"/pulls/89"].(map[string]any)
					pr["user"] = map[string]any{"login": "alice"}
				},
				wantReason: "dependabot[bot]",
			},
			{
				name:       "closed PR",
				headRepo:   repo,
				headBranch: headBranch,
				mutate: func(_ *testing.T, _ testNixRepo, routes map[string]any) {
					pulls := routes["repos/"+repo+"/commits/"+headSHA+"/pulls"].([]map[string]any)
					pulls[0]["state"] = "closed"
				},
				wantReason: "No open pull request",
			},
			{
				name:       "PR closed in authoritative fetch",
				headRepo:   repo,
				headBranch: headBranch,
				mutate: func(_ *testing.T, _ testNixRepo, routes map[string]any) {
					pr := routes["repos/"+repo+"/pulls/89"].(map[string]any)
					pr["state"] = "closed"
				},
				wantReason: "is not open",
			},
			{
				name:       "stale head SHA",
				headRepo:   repo,
				headBranch: headBranch,
				mutate: func(_ *testing.T, _ testNixRepo, routes map[string]any) {
					pulls := routes["repos/"+repo+"/commits/"+headSHA+"/pulls"].([]map[string]any)
					pulls[0]["head"].(map[string]any)["sha"] = "9999999999999999999999999999999999999999"
				},
				wantReason: "No open pull request",
			},
			{
				name:       "non-default base branch",
				headRepo:   repo,
				headBranch: headBranch,
				mutate: func(_ *testing.T, _ testNixRepo, routes map[string]any) {
					pulls := routes["repos/"+repo+"/commits/"+headSHA+"/pulls"].([]map[string]any)
					pulls[0]["base"].(map[string]any)["ref"] = "release/v0.4"
				},
				wantReason: "No open pull request",
			},
			{
				name:       "PR already modified flake.nix (loop prevention)",
				headRepo:   repo,
				headBranch: headBranch,
				mutate: func(_ *testing.T, _ testNixRepo, routes map[string]any) {
					pr := routes["repos/"+repo+"/pulls/89"].(map[string]any)
					pr["changed_files"] = 3
				},
				wantReason: "changed_files",
			},
			{
				name:       "PR modifies workflow file",
				headRepo:   repo,
				headBranch: headBranch,
				mutate: func(_ *testing.T, _ testNixRepo, routes map[string]any) {
					routes["repos/"+repo+"/pulls/89/files"] = []map[string]any{
						{"filename": "go.mod", "status": "modified", "previous_filename": nil},
						{"filename": ".github/workflows/nix.yml", "status": "modified", "previous_filename": nil},
					}
				},
				wantReason: "outside allowed",
			},
			{
				name:       "changed_files count mismatch with files endpoint",
				headRepo:   repo,
				headBranch: headBranch,
				mutate: func(_ *testing.T, _ testNixRepo, routes map[string]any) {
					routes["repos/"+repo+"/pulls/89/files"] = []map[string]any{
						{"filename": "go.mod", "status": "modified", "previous_filename": nil},
					}
				},
				wantReason: "does not match changed_files",
			},
			{
				name:       "PR renames or removes go.sum",
				headRepo:   repo,
				headBranch: headBranch,
				mutate: func(_ *testing.T, _ testNixRepo, routes map[string]any) {
					routes["repos/"+repo+"/pulls/89/files"] = []map[string]any{
						{"filename": "go.mod", "status": "modified", "previous_filename": nil},
						{"filename": "go.sum", "status": "renamed", "previous_filename": "old.sum"},
					}
				},
				wantReason: "outside allowed",
			},
			{
				name:       "base branch modified flake.nix since merge_base",
				headRepo:   repo,
				headBranch: headBranch,
				mutate: func(_ *testing.T, tr testNixRepo, routes map[string]any) {
					compare := routes["repos/"+repo+"/compare/"+tr.mainSHA+"..."+headSHA].(map[string]any)
					compare["merge_base_commit"].(map[string]any)["sha"] = "6666666666666666666666666666666666666666"
					routes["repos/"+repo+"/git/trees/"+mergeBaseTree] = map[string]any{
						"truncated": false,
						"tree": []map[string]any{
							{"path": "flake.nix", "mode": "100644", "type": "blob", "sha": "7777777777777777777777777777777777777777"},
							{"path": "flake.lock", "mode": "100644", "type": "blob", "sha": tr.lockBlob},
							{"path": "go.mod", "mode": "100644", "type": "blob", "sha": tr.goModBlob},
							{"path": "go.sum", "mode": "100644", "type": "blob", "sha": tr.goSumBlob},
						},
					}
				},
				wantReason: "flake.nix changed on base branch",
			},
			{
				name:       "symlink mode in PR tree",
				headRepo:   repo,
				headBranch: headBranch,
				mutate: func(_ *testing.T, tr testNixRepo, routes map[string]any) {
					routes["repos/"+repo+"/git/trees/"+headTreeSHA] = map[string]any{
						"truncated": false,
						"tree": []map[string]any{
							{"path": "flake.nix", "mode": "100644", "type": "blob", "sha": tr.flakeBlob},
							{"path": "flake.lock", "mode": "100644", "type": "blob", "sha": tr.lockBlob},
							{"path": "go.mod", "mode": "120000", "type": "blob", "sha": newGoModBlob},
							{"path": "go.sum", "mode": "100644", "type": "blob", "sha": newGoSumBlob},
						},
					}
				},
				wantReason: "invalid git mode/type",
			},
			{
				name:       "go.mod and go.sum match main",
				headRepo:   repo,
				headBranch: headBranch,
				mutate: func(_ *testing.T, tr testNixRepo, routes map[string]any) {
					routes["repos/"+repo+"/git/trees/"+headTreeSHA] = map[string]any{
						"truncated": false,
						"tree": []map[string]any{
							{"path": "flake.nix", "mode": "100644", "type": "blob", "sha": tr.flakeBlob},
							{"path": "flake.lock", "mode": "100644", "type": "blob", "sha": tr.lockBlob},
							{"path": "go.mod", "mode": "100644", "type": "blob", "sha": tr.goModBlob},
							{"path": "go.sum", "mode": "100644", "type": "blob", "sha": tr.goSumBlob},
						},
					}
				},
				wantReason: "nothing to sync",
			},
		}

		for _, tc := range skipCases {
			t.Run(tc.name, func(t *testing.T) {
				tr := setupTestNixRepo(t)
				routes := makeValidRoutes(tr, tr.mainSHA)
				if tc.mutate != nil {
					tc.mutate(t, tr, routes)
				}
				mockGH := writeValidateMockGH(t, routes)
				outputFile := filepath.Join(t.TempDir(), "github.out")

				out, err := runRepoScript(t, bashPath, "validate-dependabot-nix-sync.sh", map[string]string{
					"GH_CMD":        filepath.ToSlash(mockGH),
					"GITHUB_OUTPUT": filepath.ToSlash(outputFile),
				},
					"--root", filepath.ToSlash(tr.dir),
					"--repo", repo,
					"--head-sha", headSHA,
					"--head-branch", tc.headBranch,
					"--head-repo", tc.headRepo,
					"--github-output",
				)
				if err != nil {
					t.Fatalf("expected clean skip (exit 0) for %s, got %v:\n%s", tc.name, err, out)
				}
				got := parseGitHubOutputs(t, outputFile)
				if got["eligible"] != "false" {
					t.Fatalf("expected eligible=false for %s, got %v", tc.name, got)
				}
				if !strings.Contains(got["skip_reason"], tc.wantReason) {
					t.Fatalf("skip_reason = %q, want substring %q", got["skip_reason"], tc.wantReason)
				}
			})
		}
	})
}

func writePushMockGH(t *testing.T, logDir string, failPatch bool) string {
	t.Helper()
	mockGH := filepath.Join(t.TempDir(), "mock-gh-push.sh")
	const (
		blobSHA   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		treeSHA   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		commitSHA = "cccccccccccccccccccccccccccccccccccccccc"
	)

	failPatchStr := "0"
	if failPatch {
		failPatchStr = "1"
	}

	script := strings.Join([]string{
		"#!/usr/bin/env bash",
		"set -euo pipefail",
		"if [ \"${1:-}\" != \"api\" ]; then",
		"  echo \"unexpected gh subcommand: ${1:-}\" >&2",
		"  exit 1",
		"fi",
		"shift",
		"METHOD=\"GET\"",
		"INPUT_FILE=\"\"",
		"ENDPOINT=\"\"",
		"while [ \"$#\" -gt 0 ]; do",
		"  case \"$1\" in",
		"    --method|-X)",
		"      METHOD=\"$2\"",
		"      shift 2",
		"      ;;",
		"    --input)",
		"      INPUT_FILE=\"$2\"",
		"      shift 2",
		"      ;;",
		"    -*)",
		"      shift",
		"      ;;",
		"    *)",
		"      ENDPOINT=\"$1\"",
		"      shift",
		"      ;;",
		"  esac",
		"done",
		"LOG_DIR='" + filepath.ToSlash(logDir) + "'",
		"SEQ_FILE=\"${LOG_DIR}/seq.txt\"",
		"N=0",
		"if [ -f \"$SEQ_FILE\" ]; then",
		"  N=$(cat \"$SEQ_FILE\")",
		"fi",
		"N=$((N + 1))",
		"printf '%s' \"$N\" > \"$SEQ_FILE\"",
		"printf '%s %s\\n' \"$METHOD\" \"$ENDPOINT\" >> \"${LOG_DIR}/calls.log\"",
		"if [ \"$INPUT_FILE\" = \"-\" ]; then",
		"  cat > \"${LOG_DIR}/payload_${N}.json\"",
		"elif [ -n \"$INPUT_FILE\" ]; then",
		"  cp \"$INPUT_FILE\" \"${LOG_DIR}/payload_${N}.json\"",
		"fi",
		"case \"$METHOD $ENDPOINT\" in",
		"  \"POST repos/\"*/git/blobs)",
		"    echo '{\"sha\":\"" + blobSHA + "\"}'",
		"    ;;",
		"  \"POST repos/\"*/git/trees)",
		"    echo '{\"sha\":\"" + treeSHA + "\"}'",
		"    ;;",
		"  \"POST repos/\"*/git/commits)",
		"    echo '{\"sha\":\"" + commitSHA + "\"}'",
		"    ;;",
		"  \"PATCH repos/\"*/git/refs/heads/*)",
		"    if [ '" + failPatchStr + "' = \"1\" ]; then",
		"      echo '{\"message\":\"Update is not a fast forward\"}' >&2",
		"      exit 1",
		"    fi",
		"    echo '{\"ref\":\"refs/heads/test\"}'",
		"    ;;",
		"  *)",
		"    echo \"unexpected API call: $METHOD $ENDPOINT\" >&2",
		"    exit 1",
		"    ;;",
		"esac",
		"",
	}, "\n")
	if err := os.WriteFile(mockGH, []byte(script), 0755); err != nil {
		t.Fatalf("failed to write mock push gh: %v", err)
	}
	return mockGH
}

func TestPushNixVendorHashScript(t *testing.T) {
	bashPath := findWorkingBash(t)
	requireJQ(t, bashPath)

	const (
		repo       = "karan-banwasi/Patchwork"
		headBranch = "dependabot/go_modules/golang.org/x/sys-0.51.0"
		parentSHA  = "1111111111111111111111111111111111111111"
		baseTree   = "2222222222222222222222222222222222222222"
	)

	updateRepoFlakeHash := func(t *testing.T, tr testNixRepo) []byte {
		t.Helper()
		updated := bytes.Replace(tr.origFlake, []byte(`vendorHash = "`+tr.currentHash+`";`), []byte(`vendorHash = "`+tr.newHashValue+`";`), 1)
		if bytes.Equal(updated, tr.origFlake) {
			t.Fatalf("failed to replace vendorHash in test flake.nix")
		}
		if err := os.WriteFile(filepath.Join(tr.dir, "flake.nix"), updated, 0644); err != nil {
			t.Fatalf("failed to write updated flake.nix: %v", err)
		}
		// Simulate overlaid go.mod/go.sum in working tree as in workflow.
		if err := os.WriteFile(filepath.Join(tr.dir, "go.mod"), []byte("module example.com/test\n\ngo 1.27.4\n// updated\n"), 0644); err != nil {
			t.Fatalf("failed to update go.mod: %v", err)
		}
		return updated
	}

	t.Run("creates blob, tree, commit, and fast-forward ref update via Git Data API", func(t *testing.T) {
		tr := setupTestNixRepo(t)
		updatedFlake := updateRepoFlakeHash(t, tr)
		logDir := t.TempDir()
		mockGH := writePushMockGH(t, logDir, false)
		outputFile := filepath.Join(t.TempDir(), "github.out")
		summaryFile := filepath.Join(t.TempDir(), "summary.md")

		out, err := runRepoScript(t, bashPath, "push-nix-vendor-hash.sh", map[string]string{
			"GH_CMD":              filepath.ToSlash(mockGH),
			"GITHUB_OUTPUT":       filepath.ToSlash(outputFile),
			"GITHUB_STEP_SUMMARY": filepath.ToSlash(summaryFile),
		},
			"--root", filepath.ToSlash(tr.dir),
			"--repo", repo,
			"--branch", headBranch,
			"--parent-sha", parentSHA,
			"--base-tree", baseTree,
			"--expected-hash", tr.newHashValue,
			"--verify-git-diff",
			"--github-output",
			"--summary",
		)
		if err != nil {
			t.Fatalf("expected push script to succeed, got %v:\n%s", err, out)
		}

		gotOut := parseGitHubOutputs(t, outputFile)
		if gotOut["commit_sha"] != "cccccccccccccccccccccccccccccccccccccccc" {
			t.Fatalf("unexpected commit_sha output: %v", gotOut)
		}

		callsRaw, err := os.ReadFile(filepath.Join(logDir, "calls.log"))
		if err != nil {
			t.Fatalf("failed to read calls.log: %v", err)
		}
		calls := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(callsRaw), "\r\n", "\n")), "\n")
		wantCalls := []string{
			"POST repos/" + repo + "/git/blobs",
			"POST repos/" + repo + "/git/trees",
			"POST repos/" + repo + "/git/commits",
			"PATCH repos/" + repo + "/git/refs/heads/" + headBranch,
		}
		if len(calls) != len(wantCalls) {
			t.Fatalf("got %d calls %v, want %v", len(calls), calls, wantCalls)
		}
		for i := range wantCalls {
			if calls[i] != wantCalls[i] {
				t.Fatalf("call[%d] = %q, want %q", i, calls[i], wantCalls[i])
			}
		}

		// Verify payload 1: blob base64 matches flake.nix exactly.
		var blobPayload struct {
			Content  string `json:"content"`
			Encoding string `json:"encoding"`
		}
		p1, err := os.ReadFile(filepath.Join(logDir, "payload_1.json"))
		if err != nil {
			t.Fatalf("failed to read payload_1.json: %v", err)
		}
		if err := json.Unmarshal(p1, &blobPayload); err != nil {
			t.Fatalf("failed to parse payload_1.json: %v", err)
		}
		if blobPayload.Encoding != "base64" {
			t.Fatalf("blob encoding = %q, want base64", blobPayload.Encoding)
		}
		decodedFlake, err := base64.StdEncoding.DecodeString(blobPayload.Content)
		if err != nil {
			t.Fatalf("failed to decode blob base64: %v", err)
		}
		if !bytes.Equal(decodedFlake, updatedFlake) {
			t.Fatalf("decoded blob content does not match updated flake.nix")
		}

		// Verify payload 2: tree updates only flake.nix on base_tree.
		var treePayload struct {
			BaseTree string `json:"base_tree"`
			Tree     []struct {
				Path string `json:"path"`
				Mode string `json:"mode"`
				Type string `json:"type"`
				SHA  string `json:"sha"`
			} `json:"tree"`
		}
		p2, err := os.ReadFile(filepath.Join(logDir, "payload_2.json"))
		if err != nil {
			t.Fatalf("failed to read payload_2.json: %v", err)
		}
		if err := json.Unmarshal(p2, &treePayload); err != nil {
			t.Fatalf("failed to parse payload_2.json: %v", err)
		}
		if treePayload.BaseTree != baseTree || len(treePayload.Tree) != 1 ||
			treePayload.Tree[0].Path != "flake.nix" ||
			treePayload.Tree[0].Mode != "100644" ||
			treePayload.Tree[0].Type != "blob" ||
			treePayload.Tree[0].SHA != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
			t.Fatalf("unexpected tree payload: %+v", treePayload)
		}

		// Verify payload 3: commit has parentSHA and omits author/committer so GitHub signs it.
		var commitPayload map[string]any
		p3, err := os.ReadFile(filepath.Join(logDir, "payload_3.json"))
		if err != nil {
			t.Fatalf("failed to read payload_3.json: %v", err)
		}
		if err := json.Unmarshal(p3, &commitPayload); err != nil {
			t.Fatalf("failed to parse payload_3.json: %v", err)
		}
		if _, hasAuthor := commitPayload["author"]; hasAuthor {
			t.Fatalf("commit payload unexpectedly set author: %v", commitPayload)
		}
		if _, hasCommitter := commitPayload["committer"]; hasCommitter {
			t.Fatalf("commit payload unexpectedly set committer: %v", commitPayload)
		}
		if commitPayload["tree"] != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
			t.Fatalf("unexpected commit tree: %v", commitPayload["tree"])
		}

		// Verify payload 4: fast-forward ref patch with force=false.
		var refPayload struct {
			SHA   string `json:"sha"`
			Force bool   `json:"force"`
		}
		p4, err := os.ReadFile(filepath.Join(logDir, "payload_4.json"))
		if err != nil {
			t.Fatalf("failed to read payload_4.json: %v", err)
		}
		if err := json.Unmarshal(p4, &refPayload); err != nil {
			t.Fatalf("failed to parse payload_4.json: %v", err)
		}
		if refPayload.SHA != "cccccccccccccccccccccccccccccccccccccccc" || refPayload.Force {
			t.Fatalf("unexpected ref payload: %+v", refPayload)
		}

		summaryBytes, err := os.ReadFile(summaryFile)
		if err != nil {
			t.Fatalf("failed to read summary: %v", err)
		}
		if !strings.Contains(string(summaryBytes), "cccccccccccccccccccccccccccccccccccccccc") {
			t.Fatalf("summary missing commit SHA:\n%s", string(summaryBytes))
		}
	})

	t.Run("rejects protected or invalid branch before calling API", func(t *testing.T) {
		for _, badBranch := range []string{"main", "master", "bad..branch", "-leading"} {
			tr := setupTestNixRepo(t)
			updateRepoFlakeHash(t, tr)
			logDir := t.TempDir()
			mockGH := writePushMockGH(t, logDir, false)

			out, err := runRepoScript(t, bashPath, "push-nix-vendor-hash.sh", map[string]string{
				"GH_CMD": filepath.ToSlash(mockGH),
			},
				"--root", filepath.ToSlash(tr.dir),
				"--repo", repo,
				"--branch", badBranch,
				"--parent-sha", parentSHA,
				"--base-tree", baseTree,
				"--expected-hash", tr.newHashValue,
			)
			if err == nil {
				t.Fatalf("expected failure for branch %q, got:\n%s", badBranch, out)
			}
			if _, statErr := os.Stat(filepath.Join(logDir, "calls.log")); !os.IsNotExist(statErr) {
				t.Fatalf("expected zero API calls for bad branch %q", badBranch)
			}
		}
	})

	t.Run("rejects flake.nix hash mismatch before calling API", func(t *testing.T) {
		tr := setupTestNixRepo(t)
		updateRepoFlakeHash(t, tr)
		logDir := t.TempDir()
		mockGH := writePushMockGH(t, logDir, false)

		out, err := runRepoScript(t, bashPath, "push-nix-vendor-hash.sh", map[string]string{
			"GH_CMD": filepath.ToSlash(mockGH),
		},
			"--root", filepath.ToSlash(tr.dir),
			"--repo", repo,
			"--branch", headBranch,
			"--parent-sha", parentSHA,
			"--base-tree", baseTree,
			"--expected-hash", "sha256-CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC=",
		)
		if err == nil {
			t.Fatalf("expected mismatch failure, got:\n%s", out)
		}
		if _, statErr := os.Stat(filepath.Join(logDir, "calls.log")); !os.IsNotExist(statErr) {
			t.Fatalf("expected zero API calls on hash mismatch")
		}
	})

	t.Run("rejects --verify-git-diff when extra lines or files changed", func(t *testing.T) {
		t.Run("extra line edit in flake.nix", func(t *testing.T) {
			tr := setupTestNixRepo(t)
			updated := updateRepoFlakeHash(t, tr)
			updated = regexp.MustCompile(`version = "[^"]+";`).ReplaceAll(updated, []byte(`version = "999.0.0-test";`))
			if err := os.WriteFile(filepath.Join(tr.dir, "flake.nix"), updated, 0644); err != nil {
				t.Fatalf("failed to write flake.nix: %v", err)
			}
			logDir := t.TempDir()
			mockGH := writePushMockGH(t, logDir, false)

			out, err := runRepoScript(t, bashPath, "push-nix-vendor-hash.sh", map[string]string{
				"GH_CMD": filepath.ToSlash(mockGH),
			},
				"--root", filepath.ToSlash(tr.dir),
				"--repo", repo,
				"--branch", headBranch,
				"--parent-sha", parentSHA,
				"--base-tree", baseTree,
				"--expected-hash", tr.newHashValue,
				"--verify-git-diff",
			)
			if err == nil {
				t.Fatalf("expected --verify-git-diff to fail, got:\n%s", out)
			}
			if _, statErr := os.Stat(filepath.Join(logDir, "calls.log")); !os.IsNotExist(statErr) {
				t.Fatalf("expected zero API calls on unexpected flake.nix diff")
			}
		})

		t.Run("unexpected modified tracked file", func(t *testing.T) {
			tr := setupTestNixRepo(t)
			updateRepoFlakeHash(t, tr)
			if err := os.WriteFile(filepath.Join(tr.dir, "README.md"), []byte("# Hijacked\n"), 0644); err != nil {
				t.Fatalf("failed to modify README.md: %v", err)
			}
			logDir := t.TempDir()
			mockGH := writePushMockGH(t, logDir, false)

			out, err := runRepoScript(t, bashPath, "push-nix-vendor-hash.sh", map[string]string{
				"GH_CMD": filepath.ToSlash(mockGH),
			},
				"--root", filepath.ToSlash(tr.dir),
				"--repo", repo,
				"--branch", headBranch,
				"--parent-sha", parentSHA,
				"--base-tree", baseTree,
				"--expected-hash", tr.newHashValue,
				"--verify-git-diff",
			)
			if err == nil {
				t.Fatalf("expected --verify-git-diff to fail on README.md edit, got:\n%s", out)
			}
			if _, statErr := os.Stat(filepath.Join(logDir, "calls.log")); !os.IsNotExist(statErr) {
				t.Fatalf("expected zero API calls on unexpected file diff")
			}
		})
	})

	t.Run("propagates failure when fast-forward ref PATCH fails", func(t *testing.T) {
		tr := setupTestNixRepo(t)
		updateRepoFlakeHash(t, tr)
		logDir := t.TempDir()
		mockGH := writePushMockGH(t, logDir, true)

		out, err := runRepoScript(t, bashPath, "push-nix-vendor-hash.sh", map[string]string{
			"GH_CMD": filepath.ToSlash(mockGH),
		},
			"--root", filepath.ToSlash(tr.dir),
			"--repo", repo,
			"--branch", headBranch,
			"--parent-sha", parentSHA,
			"--base-tree", baseTree,
			"--expected-hash", tr.newHashValue,
			"--verify-git-diff",
		)
		if err == nil {
			t.Fatalf("expected failure when PATCH ref fails, got:\n%s", out)
		}
	})
}
