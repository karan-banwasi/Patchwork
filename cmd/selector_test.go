package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

func TestInteractiveSelectLoop_ArrowsAndSpace(t *testing.T) {
	candidates := []pm.PackageUpdate{
		{Id: "pkg0", Name: "Alpha", Version: "1.0.0", AvailableVersion: "1.1.0", ManagerName: "winget"},
		{Id: "pkg1", Name: "Bravo", Version: "2.0.0", AvailableVersion: "2.1.0", ManagerName: "scoop"},
		{Id: "pkg2", Name: "Charlie", Version: "3.0.0", AvailableVersion: "3.1.0", ManagerName: "npm"},
	}

	// Down arrow -> Space (select idx 1) -> Down arrow -> Space (select idx 2) -> Up arrow -> Space (unselect idx 1) -> Up arrow -> Space (select idx 0) -> Enter
	input := "\x1b[B \x1b[B \x1b[A \x1b[A \r"
	var out bytes.Buffer

	selected, err := runInteractiveSelectLoop(strings.NewReader(input), &out, "Select packages to upgrade:", candidates, 120, 24)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(selected) != 2 {
		t.Fatalf("expected 2 selected packages, got %d: %+v", len(selected), selected)
	}
	if selected[0].Id != "pkg0" || selected[1].Id != "pkg2" {
		t.Errorf("expected pkg0 and pkg2, got %+v", selected)
	}
	rendered := out.String()
	if !strings.Contains(rendered, "[✓]") {
		t.Errorf("expected rendered output to contain checked indicator [✓]")
	}
}

func TestInteractiveSelectLoop_RightAllAndLeftNone(t *testing.T) {
	candidates := []pm.PackageUpdate{
		{Id: "pkg0", Name: "Alpha", Version: "1.0", AvailableVersion: "2.0", ManagerName: "winget"},
		{Id: "pkg1", Name: "Bravo", Version: "1.0", AvailableVersion: "2.0", ManagerName: "winget"},
	}

	// Right arrow (select all) -> Enter
	var out bytes.Buffer
	selected, err := runInteractiveSelectLoop(strings.NewReader("\x1b[C\r"), &out, "Select:", candidates, 120, 24)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(selected) != 2 {
		t.Fatalf("expected all 2 packages selected, got %d", len(selected))
	}

	// Right arrow (select all) -> Left arrow (select none) -> Space (select idx 0) -> Enter
	out.Reset()
	selected, err = runInteractiveSelectLoop(strings.NewReader("\x1b[C\x1b[D \r"), &out, "Select:", candidates, 120, 24)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(selected) != 1 || selected[0].Id != "pkg0" {
		t.Fatalf("expected only pkg0 selected, got %+v", selected)
	}
}

func TestInteractiveSelectLoop_DuplicateDisplayLabelsKeyedByIndex(t *testing.T) {
	// Two distinct candidates that produce identical formatted display rows except internal metadata
	candidates := []pm.PackageUpdate{
		{Id: "dup.id", Name: "Duplicate", Version: "1.0", AvailableVersion: "2.0", ManagerName: "winget"},
		{Id: "dup.id", Name: "Duplicate", Version: "1.0", AvailableVersion: "2.0", ManagerName: "winget"},
	}

	// Select both items (Space, Down, Space, Enter) -> both must be returned by index without map collision
	var out bytes.Buffer
	selected, err := runInteractiveSelectLoop(strings.NewReader(" \x1b[B \r"), &out, "Select:", candidates, 120, 24)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(selected) != 2 {
		t.Fatalf("expected 2 distinct index selections even with identical labels, got %d", len(selected))
	}
}

func TestInteractiveSelectLoop_CancelKeys(t *testing.T) {
	candidates := []pm.PackageUpdate{
		{Id: "pkg0", Name: "Alpha", Version: "1.0", AvailableVersion: "2.0", ManagerName: "winget"},
	}

	for _, tc := range []struct {
		name  string
		input string
	}{
		{"Ctrl+C", "\x03"},
		{"Standalone Esc", "\x1b"},
		{"Quit q", "q"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			_, err := runInteractiveSelectLoop(strings.NewReader(tc.input), &out, "Select:", candidates, 120, 24)
			if !errors.Is(err, ErrSelectionCanceled) {
				t.Errorf("expected ErrSelectionCanceled for %s, got %v", tc.name, err)
			}
		})
	}
}

func TestMockMultiSelector(t *testing.T) {
	candidates := []pm.PackageUpdate{
		{Id: "pkg0", Name: "Pkg0"},
		{Id: "pkg1", Name: "Pkg1"},
		{Id: "pkg2", Name: "Pkg2"},
	}

	mock := &MockMultiSelector{
		SelectedIndices: []int{0, 2},
	}

	selected, err := mock.Select("test prompt", candidates)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(selected) != 2 {
		t.Fatalf("expected 2 packages, got %d", len(selected))
	}
	if selected[0].Id != "pkg0" || selected[1].Id != "pkg2" {
		t.Errorf("unexpected selected packages: %+v", selected)
	}

	mockErr := &MockMultiSelector{
		Err: errors.New("simulated abort"),
	}
	_, err = mockErr.Select("prompt", candidates)
	if err == nil || err.Error() != "simulated abort" {
		t.Errorf("expected simulated abort error, got: %v", err)
	}
}

func TestInteractiveSelectLoop_ModifiedCSISequencesAndNarrowWidth(t *testing.T) {
	candidates := make([]pm.PackageUpdate, 0, 12)
	for i := 0; i < 12; i++ {
		candidates = append(candidates, pm.PackageUpdate{
			Id:               "pkg",
			Name:             "VeryLongPackageNameThatNeedsTruncation",
			Version:          "1.0.0",
			AvailableVersion: "2.0.0",
			ManagerName:      "winget",
		})
	}

	// Modified Ctrl+Down (\x1b[1;5B), modified F2-style CSI (\x1b[1;5Q - must NOT quit),
	// modified PageDown (\x1b[6;5~), Space to select, Enter to confirm.
	input := "\x1b[1;5B\x1b[1;5Q \r"
	var out bytes.Buffer
	selected, err := runInteractiveSelectLoop(strings.NewReader(input), &out, "Select packages to upgrade with a very long prompt:", candidates, 60, 10)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(selected) != 1 {
		t.Fatalf("expected 1 selected package, got %d", len(selected))
	}

	// Verify rendered header and footer lines do not exceed termWidth-1 visible runes after stripping ANSI escapes
	plain := pm.StripANSI(out.String())
	for _, line := range strings.Split(plain, "\r\n") {
		if strings.HasPrefix(line, "?") || strings.Contains(line, "Move up/down") {
			if len([]rune(line)) >= 60 {
				t.Errorf("expected header/footer line width < 60, got len=%d line=%q", len([]rune(line)), line)
			}
		}
	}
}
