package cmd

import (
	"bytes"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
)

func TestVersionCmd(t *testing.T) {
	buf := new(bytes.Buffer)
	cmd := NewRootCmd()
	cmd.SetOut(buf)
	cmd.SetArgs([]string{"version"})

	err := cmd.Execute()
	if err != nil {
		t.Fatalf("unexpected error executing version command: %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "pw version") {
		t.Errorf("expected output to contain 'pw version', got %q", output)
	}
}

func TestVersionCmd_JSON(t *testing.T) {
	buf := new(bytes.Buffer)
	cmd := NewRootCmd()
	cmd.SetOut(buf)
	cmd.SetArgs([]string{"version", "--json"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error executing version --json: %v", err)
	}

	var parsed versionJSONOutput
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid version JSON: %v\n%s", err, buf.String())
	}
	if parsed.SchemaVersion != "1.0.0" || parsed.OS != runtime.GOOS || parsed.Arch != runtime.GOARCH || parsed.GoVersion == "" {
		t.Errorf("unexpected version JSON payload: %+v", parsed)
	}
}

func TestCompletionCmd_HelpIncludesAllShells(t *testing.T) {
	buf := new(bytes.Buffer)
	cmd := NewRootCmd()
	cmd.SetOut(buf)
	cmd.SetArgs([]string{"completion", "--help"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("completion --help failed: %v", err)
	}
	out := buf.String()
	for _, shell := range []string{"PowerShell", "Bash", "Zsh", "Fish"} {
		if !strings.Contains(out, shell) {
			t.Errorf("expected completion help to document %s, got:\n%s", shell, out)
		}
	}
}
