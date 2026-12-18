package cmd

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/advisory"
	"github.com/karan-banwasi/patchwork/internal/apt"
	"github.com/karan-banwasi/patchwork/internal/asdf"
	"github.com/karan-banwasi/patchwork/internal/brew"
	"github.com/karan-banwasi/patchwork/internal/bun"
	"github.com/karan-banwasi/patchwork/internal/cargo"
	"github.com/karan-banwasi/patchwork/internal/choco"
	"github.com/karan-banwasi/patchwork/internal/dnf"
	"github.com/karan-banwasi/patchwork/internal/dotnet"
	"github.com/karan-banwasi/patchwork/internal/flatpak"
	"github.com/karan-banwasi/patchwork/internal/gem"
	"github.com/karan-banwasi/patchwork/internal/mas"
	"github.com/karan-banwasi/patchwork/internal/mise"
	"github.com/karan-banwasi/patchwork/internal/npm"
	"github.com/karan-banwasi/patchwork/internal/pacman"
	"github.com/karan-banwasi/patchwork/internal/pipx"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/pnpm"
	"github.com/karan-banwasi/patchwork/internal/psresource"
	"github.com/karan-banwasi/patchwork/internal/rustup"
	"github.com/karan-banwasi/patchwork/internal/scoop"
	"github.com/karan-banwasi/patchwork/internal/snap"
	"github.com/karan-banwasi/patchwork/internal/uv"
	"github.com/karan-banwasi/patchwork/internal/vscode"
	"github.com/karan-banwasi/patchwork/internal/winget"
	"github.com/karan-banwasi/patchwork/internal/zypper"
	"github.com/spf13/cobra"
)

var updateDocs = flag.Bool("update", false, "update CLI markdown documentation in docs/cli")

// genMarkdownTree produces Cobra-standard markdown documentation tree for a command hierarchy.
func genMarkdownTree(cmd *cobra.Command, dir string) error {
	for _, c := range cmd.Commands() {
		if !c.IsAvailableCommand() || c.IsAdditionalHelpTopicCommand() {
			continue
		}
		if err := genMarkdownTree(c, dir); err != nil {
			return err
		}
	}

	basename := strings.ReplaceAll(cmd.CommandPath(), " ", "_") + ".md"
	filename := filepath.Join(dir, basename)
	f, err := os.Create(filename)
	if err != nil {
		return err
	}

	if err := genMarkdownCustom(cmd, f); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func genMarkdownCustom(cmd *cobra.Command, w io.Writer) error {
	cmd.InitDefaultHelpCmd()
	cmd.InitDefaultHelpFlag()

	buf := new(bytes.Buffer)
	name := cmd.CommandPath()

	buf.WriteString("## " + name + "\n\n")
	buf.WriteString(cmd.Short + "\n\n")
	if len(cmd.Long) > 0 {
		buf.WriteString("### Synopsis\n\n")
		buf.WriteString(cmd.Long + "\n\n")
	}

	if cmd.Runnable() {
		fmt.Fprintf(buf, "```\n%s\n```\n\n", cmd.UseLine())
	}

	if len(cmd.Example) > 0 {
		buf.WriteString("### Examples\n\n")
		fmt.Fprintf(buf, "```\n%s\n```\n\n", cmd.Example)
	}

	if err := printOptions(buf, cmd); err != nil {
		return err
	}

	if hasSeeAlso(cmd) {
		buf.WriteString("### SEE ALSO\n\n")
		if cmd.HasParent() {
			parent := cmd.Parent()
			pname := parent.CommandPath()
			link := strings.ReplaceAll(pname, " ", "_") + ".md"
			fmt.Fprintf(buf, "* [%s](%s)\t - %s\n", pname, link, parent.Short)
		}

		children := cmd.Commands()
		sort.Slice(children, func(i, j int) bool {
			return children[i].Name() < children[j].Name()
		})

		for _, child := range children {
			if !child.IsAvailableCommand() || child.IsAdditionalHelpTopicCommand() {
				continue
			}
			cname := name + " " + child.Name()
			link := strings.ReplaceAll(cname, " ", "_") + ".md"
			fmt.Fprintf(buf, "* [%s](%s)\t - %s\n", cname, link, child.Short)
		}
		buf.WriteString("\n")
	}

	_, err := buf.WriteTo(w)
	return err
}

func printOptions(buf *bytes.Buffer, cmd *cobra.Command) error {
	flags := cmd.NonInheritedFlags()
	flags.SetOutput(buf)
	if flags.HasAvailableFlags() {
		buf.WriteString("### Options\n\n```\n")
		flags.PrintDefaults()
		buf.WriteString("```\n\n")
	}

	parentFlags := cmd.InheritedFlags()
	parentFlags.SetOutput(buf)
	if parentFlags.HasAvailableFlags() {
		buf.WriteString("### Options inherited from parent commands\n\n```\n")
		parentFlags.PrintDefaults()
		buf.WriteString("```\n\n")
	}
	return nil
}

func hasSeeAlso(cmd *cobra.Command) bool {
	if cmd.HasParent() {
		return true
	}
	for _, c := range cmd.Commands() {
		if !c.IsAvailableCommand() || c.IsAdditionalHelpTopicCommand() {
			continue
		}
		return true
	}
	return false
}

func findOrphanedMarkdownFiles(dir string, generatedSet map[string]bool) ([]string, error) {
	existingFiles, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		return nil, err
	}
	var orphans []string
	for _, f := range existingFiles {
		base := filepath.Base(f)
		if !generatedSet[base] {
			orphans = append(orphans, f)
		}
	}
	sort.Strings(orphans)
	return orphans, nil
}

func TestCLIDocumentationUpToDate(t *testing.T) {
	docsDir := filepath.Join("..", "docs", "cli")
	tempDir := t.TempDir()

	rootCmd := NewRootCmd()
	rootCmd.DisableAutoGenTag = true

	if err := genMarkdownTree(rootCmd, tempDir); err != nil {
		t.Fatalf("failed to generate markdown documentation: %v", err)
	}

	generatedFiles, err := filepath.Glob(filepath.Join(tempDir, "*.md"))
	if err != nil {
		t.Fatalf("failed to glob generated doc files: %v", err)
	}
	if len(generatedFiles) == 0 {
		t.Fatalf("no markdown doc files were generated in %s", tempDir)
	}

	generatedSet := make(map[string]bool, len(generatedFiles))
	for _, genFile := range generatedFiles {
		generatedSet[filepath.Base(genFile)] = true
	}

	if *updateDocs {
		if err := os.MkdirAll(docsDir, 0755); err != nil {
			t.Fatalf("failed to create docsDir %s: %v", docsDir, err)
		}
		for _, genFile := range generatedFiles {
			destFile := filepath.Join(docsDir, filepath.Base(genFile))
			content, err := os.ReadFile(genFile)
			if err != nil {
				t.Fatalf("failed to read generated file %s: %v", genFile, err)
			}
			if err := os.WriteFile(destFile, content, 0644); err != nil {
				t.Fatalf("failed to write %s: %v", destFile, err)
			}
		}
		orphans, err := findOrphanedMarkdownFiles(docsDir, generatedSet)
		if err != nil {
			t.Fatalf("failed to check for orphaned docs in %s: %v", docsDir, err)
		}
		for _, orphan := range orphans {
			if err := os.Remove(orphan); err != nil {
				t.Fatalf("failed to remove orphaned doc %s: %v", orphan, err)
			}
		}
		return
	}

	// Compare generated docs against committed docs
	for _, genFile := range generatedFiles {
		baseName := filepath.Base(genFile)
		committedFile := filepath.Join(docsDir, baseName)

		genContent, err := os.ReadFile(genFile)
		if err != nil {
			t.Fatalf("failed to read generated file %s: %v", genFile, err)
		}

		committedContent, err := os.ReadFile(committedFile)
		if err != nil {
			t.Fatalf("missing CLI doc file %s. Run 'go test ./cmd -update' to generate.", committedFile)
		}

		normGen := strings.ReplaceAll(string(genContent), "\r\n", "\n")
		normCommitted := strings.ReplaceAll(string(committedContent), "\r\n", "\n")

		if normGen != normCommitted {
			t.Errorf("CLI doc %s is out of date. Run 'go test ./cmd -update' to regenerate.", baseName)
		}
	}

	orphans, err := findOrphanedMarkdownFiles(docsDir, generatedSet)
	if err != nil {
		t.Fatalf("failed to check for orphaned docs in %s: %v", docsDir, err)
	}
	for _, orphan := range orphans {
		t.Errorf("orphaned CLI doc file %s is no longer generated. Run 'go test ./cmd -update' to prune.", filepath.Base(orphan))
	}
}

func TestFindOrphanedMarkdownFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"pw.md", "pw_old_removed.md", "README.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("test"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	orphans, err := findOrphanedMarkdownFiles(dir, map[string]bool{"pw.md": true})
	if err != nil {
		t.Fatalf("findOrphanedMarkdownFiles failed: %v", err)
	}
	if len(orphans) != 1 || filepath.Base(orphans[0]) != "pw_old_removed.md" {
		t.Fatalf("expected only pw_old_removed.md as orphan, got: %v", orphans)
	}
}

type documentedManager struct {
	manager   pm.Manager
	platforms string
}

func allDocumentedManagers() []documentedManager {
	entries := []documentedManager{
		{apt.NewAptManager(), "Linux"},
		{asdf.NewAsdfManager(), "macOS, Linux, Windows"},
		{brew.NewBrewManager(), "macOS, Linux"},
		{bun.NewBunManager(), "macOS, Linux, Windows"},
		{cargo.NewCargoManager(), "macOS, Linux, Windows"},
		{choco.NewChocoManager(), "Windows"},
		{dnf.NewDnfManager(), "Linux"},
		{dotnet.NewDotnetManager(), "macOS, Linux, Windows"},
		{flatpak.NewFlatpakManager(), "Linux"},
		{gem.NewGemManager(), "macOS, Linux, Windows"},
		{mas.NewMasManager(), "macOS"},
		{mise.NewMiseManager(), "macOS, Linux, Windows"},
		{npm.NewNpmManager(), "macOS, Linux, Windows"},
		{pacman.NewPacmanManager(), "Linux"},
		{pipx.NewPipxManager(), "macOS, Linux, Windows"},
		{pnpm.NewPnpmManager(), "macOS, Linux, Windows"},
		{psresource.NewPSResourceManager(), "macOS, Linux, Windows"},
		{rustup.NewRustupManager(), "macOS, Linux, Windows"},
		{scoop.NewScoopManager(), "Windows"},
		{snap.NewSnapManager(), "Linux"},
		{uv.NewUvManager(), "macOS, Linux, Windows"},
		{vscode.NewVSCodeManager(), "macOS, Linux, Windows"},
		{winget.NewWingetManager(), "Windows"},
		{zypper.NewZypperManager(), "Linux"},
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].manager.Name() < entries[j].manager.Name()
	})
	return entries
}

func yesNo(b bool) string {
	if b {
		return "Yes"
	}
	return "No"
}

func renderCapabilityMatrix() string {
	var buf strings.Builder
	buf.WriteString("| Manager | Platforms | Exact Upgrade | Install | Rollback | Bulk | Offline Upgrade | Inventory | Advisories | May Elevate |\n")
	buf.WriteString("| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |\n")
	for _, entry := range allDocumentedManagers() {
		name := entry.manager.Name()
		c := pm.Describe(entry.manager)
		eco := advisory.Ecosystem(name)
		adv := "No"
		switch {
		case c.NativeSecurity && eco != "":
			adv = fmt.Sprintf("Native + OSV (%s)", eco)
		case c.NativeSecurity:
			adv = "Native"
		case eco != "":
			adv = fmt.Sprintf("OSV (%s)", eco)
		}
		fmt.Fprintf(&buf, "| `%s` | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n",
			name,
			entry.platforms,
			yesNo(c.Exact),
			yesNo(c.Install),
			yesNo(c.Rollback),
			yesNo(c.Bulk),
			yesNo(c.Offline),
			yesNo(c.Inventory),
			adv,
			yesNo(c.Elevation),
		)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func TestCapabilityMatrixDocumentationUpToDate(t *testing.T) {
	const (
		startMarker = "<!-- BEGIN CAPABILITY MATRIX -->"
		endMarker   = "<!-- END CAPABILITY MATRIX -->"
	)

	documented := make(map[string]bool)
	for _, entry := range allDocumentedManagers() {
		name := entry.manager.Name()
		if documented[name] {
			t.Fatalf("duplicate manager %q in allDocumentedManagers", name)
		}
		documented[name] = true
	}
	for _, m := range defaultManagers() {
		if !documented[m.Name()] {
			t.Fatalf("active default manager %q missing from allDocumentedManagers", m.Name())
		}
	}

	docPath := filepath.Join("..", "docs", "upgrade-safety.md")
	raw, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("failed to read %s: %v", docPath, err)
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")
	startIdx := strings.Index(content, startMarker)
	endIdx := strings.Index(content, endMarker)
	if startIdx == -1 || endIdx == -1 || endIdx <= startIdx {
		t.Fatalf("capability matrix markers not found in %s", docPath)
	}

	expected := renderCapabilityMatrix()
	innerStart := startIdx + len(startMarker)
	actual := strings.TrimSpace(content[innerStart:endIdx])

	if *updateDocs {
		updated := content[:innerStart] + "\n" + expected + "\n" + content[endIdx:]
		if err := os.WriteFile(docPath, []byte(updated), 0644); err != nil {
			t.Fatalf("failed to update %s: %v", docPath, err)
		}
		return
	}

	if actual != expected {
		t.Errorf("capability matrix in %s is out of date. Run 'go test ./cmd -run TestCapabilityMatrixDocumentationUpToDate -update' to regenerate.", docPath)
	}
}
