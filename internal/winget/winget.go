package winget

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

var (
	_ pm.Manager             = (*WingetManager)(nil)
	_ pm.Locator             = (*WingetManager)(nil)
	_ pm.Deferrer            = (*WingetManager)(nil)
	_ pm.VersionedUpgrader   = (*WingetManager)(nil)
	_ pm.OfflineConfigurable = (*WingetManager)(nil)
	_ pm.NetworkDependent    = (*WingetManager)(nil)
	_ pm.OptionsConfigurable = (*WingetManager)(nil)
	_ pm.IOConfigurable      = (*WingetManager)(nil)
)

// WingetNoApplicableUpgradeExitCode is APPINSTALLER_CLI_ERROR_NO_APPLICABLE_UPGRADE (0x8A15002B / -1978335189).
const WingetNoApplicableUpgradeExitCode = 0x8A15002B

// WingetManager implements the pm.Manager interface for Windows Package Manager (winget).
type WingetManager struct {
	AcceptAgreements bool
	offline          bool
	runner           pm.Runner
	stdin            io.Reader
	stdout           io.Writer
	stderr           io.Writer
}

// NewWingetManager creates a new instance of WingetManager.
func NewWingetManager() *WingetManager {
	return &WingetManager{
		AcceptAgreements: true,
		runner:           pm.ExecRunner{},
		stdout:           io.Discard,
		stderr:           io.Discard,
	}
}

func (w *WingetManager) Name() string {
	return "winget"
}

func (w *WingetManager) Aliases() []string {
	return nil
}

func (w *WingetManager) SetOffline(offline bool) {
	w.offline = offline
}

func (w *WingetManager) RequiresNetwork() bool {
	return true
}

func (w *WingetManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	w.stdin = stdin
	if stdout != nil {
		w.stdout = stdout
	} else {
		w.stdout = io.Discard
	}
	if stderr != nil {
		w.stderr = stderr
	} else {
		w.stderr = io.Discard
	}
}

func (w *WingetManager) ValidateID(id string) error {
	return pm.ValidateWingetID(id)
}

// ConfigureOptions applies runtime upgrade options.
func (w *WingetManager) ConfigureOptions(opts pm.UpgradeOptions) {
	w.AcceptAgreements = opts.AcceptAgreements
}

// ShouldDefer reports whether upgrading id may close or restart the host shell or terminal.
func (w *WingetManager) ShouldDefer(id string) bool {
	return shouldOmitSilent(id)
}

// Path resolves the absolute path to the winget executable.
func (w *WingetManager) Path() (string, error) {
	return wingetPath()
}

// Version returns the installed winget version string.
func (w *WingetManager) Version(ctx context.Context) (string, error) {
	return pm.RunVersion(ctx, w.runner, w.Path, "winget", "--version")
}

func (w *WingetManager) IsAvailable(ctx context.Context) bool {
	_, err := wingetPath()
	return err == nil
}

// wingetPath resolves the absolute path to the winget executable
// in a trusted location to prevent PATH hijacking.
func wingetPath() (string, error) {
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		return exec.LookPath("winget.exe")
	}
	path := filepath.Join(localAppData, "Microsoft", "WindowsApps", "winget.exe")
	//nolint:gosec // G703: %LOCALAPPDATA%\Microsoft\WindowsApps\winget.exe lookup
	if _, err := os.Stat(path); err != nil {
		if fallbackPath, errLook := exec.LookPath("winget.exe"); errLook == nil {
			return fallbackPath, nil
		}
		return "", fmt.Errorf("winget.exe not found in trusted location or PATH: %w", err)
	}
	return path, nil
}

func isNoApplicableUpgradeExitCode(err error) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	code := uint32(exitErr.ExitCode()) //nolint:gosec // G115: intentional two's-complement HRESULT mask (0x8A15002B / -1978335189)
	return code == WingetNoApplicableUpgradeExitCode
}

// GetAvailableUpdates runs `winget upgrade` to fetch packages that have updates available.
func (w *WingetManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	if w.offline {
		return []pm.PackageUpdate{}, nil
	}
	exe, err := wingetPath()
	if err != nil {
		return nil, err
	}

	args := []string{"upgrade"}
	if w.AcceptAgreements {
		args = append(args, "--accept-source-agreements")
	}
	var stdout, stderr bytes.Buffer
	runner := w.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	err = runner.Run(ctx, exe, args, nil, &stdout, &stderr)
	outputStr := stdout.String()
	stderrStr := strings.TrimSpace(stderr.String())

	if isNoApplicableUpgradeExitCode(err) {
		return []pm.PackageUpdate{}, nil
	}

	if strings.Contains(outputStr, "No installed package found matching input criteria.") ||
		strings.Contains(outputStr, "No applicable update found.") ||
		strings.Contains(outputStr, "No packages found") {
		return []pm.PackageUpdate{}, nil
	}

	updates, parseErr := parseWingetOutput(outputStr)
	if parseErr != nil {
		return nil, parseErr
	}

	// If winget failed and we couldn't parse any updates, propagate the error.
	if err != nil && len(updates) == 0 {
		errMsg := fmt.Sprintf("winget execution failed: %v", err)
		if stderrStr != "" {
			errMsg += fmt.Sprintf(" (stderr: %s)", stderrStr)
		} else if strings.TrimSpace(outputStr) != "" {
			errMsg += fmt.Sprintf(" (stdout: %s)", strings.TrimSpace(outputStr))
		}
		return nil, fmt.Errorf("%s", errMsg)
	}

	return updates, nil
}

// runeDisplayWidth returns the terminal column width of a rune (2 for full-width CJK runes, 1 otherwise).
func runeDisplayWidth(r rune) int {
	if (r >= 0x1100 && r <= 0x115F) ||
		(r >= 0x2E80 && r <= 0xA4CF) ||
		(r >= 0xAC00 && r <= 0xD7A3) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE10 && r <= 0xFE6F) ||
		(r >= 0xFF00 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6) {
		return 2
	}
	return 1
}

// indexDisplayWidth returns the starting display column offset of sub within runes, or -1 if not found.
func indexDisplayWidth(runes []rune, sub string) int {
	subRunes := []rune(sub)
	if len(subRunes) == 0 {
		return 0
	}
	col := 0
	for i := 0; i <= len(runes)-len(subRunes); i++ {
		match := true
		for j := 0; j < len(subRunes); j++ {
			if runes[i+j] != subRunes[j] {
				match = false
				break
			}
		}
		if match {
			return col
		}
		col += runeDisplayWidth(runes[i])
	}
	return -1
}

// findWordStartDisplayWidths returns the starting display column offsets of words in runes.
func findWordStartDisplayWidths(runes []rune) []int {
	var indices []int
	inWord := false
	col := 0
	for _, r := range runes {
		if r != ' ' && r != '\t' && r != '\r' {
			if !inWord {
				inWord = true
				indices = append(indices, col)
			}
		} else {
			inWord = false
		}
		col += runeDisplayWidth(r)
	}
	return indices
}

// sliceByDisplayWidth extracts the substring of runes spanning display columns [startCol, endCol).
// If endCol < 0, slices from startCol to the end of runes.
func sliceByDisplayWidth(runes []rune, startCol, endCol int) string {
	col := 0
	startIdx := len(runes)
	endIdx := len(runes)
	started := false
	for i, r := range runes {
		if !started && col >= startCol {
			startIdx = i
			started = true
		}
		if endCol >= 0 && col >= endCol {
			endIdx = i
			break
		}
		col += runeDisplayWidth(r)
	}
	if !started || startIdx >= endIdx {
		return ""
	}
	return string(runes[startIdx:endIdx])
}

type wingetTableRow struct {
	name      string
	id        string
	version   string
	available string
	source    string
}

type wingetHeaderCols struct {
	nameIdx      int
	idIdx        int
	versionIdx   int
	availableIdx int
	sourceIdx    int
	verEndIdx    int
	minRowWidth  int
}

func isWingetHeaderLine(line string, requireAvailable bool) bool {
	return strings.Contains(line, "Name") &&
		(strings.Contains(line, "Id") || strings.Contains(line, "ID")) &&
		strings.Contains(line, "Version") &&
		(!requireAvailable || strings.Contains(line, "Available"))
}

func isWingetSeparatorLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, "---") && strings.Count(trimmed, "-") > 10
}

func parseWingetHeaderColumns(rawHeader string, requireAvailable bool) (wingetHeaderCols, bool, error) {
	headerLine := strings.TrimRight(rawHeader, "\r\n ")
	if lastCR := strings.LastIndex(headerLine, "\r"); lastCR != -1 {
		headerLine = headerLine[lastCR+1:]
	}
	headerRunes := []rune(headerLine)

	cols := wingetHeaderCols{
		nameIdx:      indexDisplayWidth(headerRunes, "Name"),
		idIdx:        indexDisplayWidth(headerRunes, "Id"),
		versionIdx:   indexDisplayWidth(headerRunes, "Version"),
		availableIdx: indexDisplayWidth(headerRunes, "Available"),
		sourceIdx:    indexDisplayWidth(headerRunes, "Source"),
	}
	if cols.idIdx == -1 {
		cols.idIdx = indexDisplayWidth(headerRunes, "ID")
	}

	missingCols := cols.nameIdx == -1 || cols.idIdx == -1 || cols.versionIdx == -1
	if requireAvailable {
		missingCols = missingCols || cols.availableIdx == -1 || cols.sourceIdx == -1
	}

	if missingCols {
		// Use word boundary offsets for localized headers
		wordIndices := findWordStartDisplayWidths(headerRunes)
		if requireAvailable {
			if len(wordIndices) < 5 {
				return wingetHeaderCols{}, false, nil
			}
			// If a progress spinner character (e.g. "/", "-", "\") precedes the 5 column headers, use the last 5 words
			offset := 0
			if len(wordIndices) == 6 && wordIndices[1]-wordIndices[0] <= 3 {
				offset = 1
			}
			cols.nameIdx = wordIndices[offset]
			cols.idIdx = wordIndices[offset+1]
			cols.versionIdx = wordIndices[offset+2]
			cols.availableIdx = wordIndices[offset+3]
			cols.sourceIdx = wordIndices[offset+4]
		} else {
			if len(wordIndices) < 3 {
				return wingetHeaderCols{}, false, nil
			}
			offset := 0
			if len(wordIndices) >= 4 && wordIndices[1]-wordIndices[0] <= 3 {
				offset = 1
			}
			if len(wordIndices)-offset < 3 {
				return wingetHeaderCols{}, false, nil
			}
			cols.nameIdx = wordIndices[offset]
			cols.idIdx = wordIndices[offset+1]
			cols.versionIdx = wordIndices[offset+2]
			if len(wordIndices)-offset >= 5 {
				cols.availableIdx = wordIndices[offset+3]
				cols.sourceIdx = wordIndices[offset+4]
			} else if len(wordIndices)-offset == 4 {
				cols.sourceIdx = wordIndices[offset+3]
			}
		}
	}

	// Validate that columns are in the expected order
	validOrder := cols.nameIdx >= 0 && cols.idIdx > cols.nameIdx && cols.versionIdx > cols.idIdx
	if requireAvailable {
		validOrder = validOrder && cols.availableIdx > cols.versionIdx && cols.sourceIdx > cols.availableIdx
	}
	if !validOrder {
		if requireAvailable {
			return wingetHeaderCols{}, false, fmt.Errorf("winget header columns are in an unexpected order")
		}
		return wingetHeaderCols{}, false, fmt.Errorf("winget list header columns are in an unexpected order")
	}

	// Normalize column indices relative to column 0 where "Name" starts in data rows.
	if cols.nameIdx > 0 {
		cols.idIdx -= cols.nameIdx
		cols.versionIdx -= cols.nameIdx
		if cols.availableIdx > 0 {
			cols.availableIdx -= cols.nameIdx
		}
		if cols.sourceIdx > 0 {
			cols.sourceIdx -= cols.nameIdx
		}
	}

	cols.verEndIdx = -1
	if cols.availableIdx > cols.versionIdx {
		cols.verEndIdx = cols.availableIdx
	} else if cols.sourceIdx > cols.versionIdx {
		cols.verEndIdx = cols.sourceIdx
	}

	cols.minRowWidth = cols.versionIdx
	if requireAvailable {
		cols.minRowWidth = cols.availableIdx
	}
	return cols, true, nil
}

func parseWingetTable(output string, requireAvailable bool) ([]wingetTableRow, error) {
	return parseWingetTableWithOptions(output, requireAvailable, false)
}

func parseWingetTableWithOptions(output string, requireAvailable, allowTruncatedID bool) ([]wingetTableRow, error) {
	var rows []wingetTableRow

	cleanOutput := pm.StripANSI(output)
	cleanOutput = strings.ReplaceAll(cleanOutput, "\r\n", "\n")
	lines := strings.Split(cleanOutput, "\n")

	headerLineIdx := -1
	for i, line := range lines {
		if isWingetHeaderLine(line, requireAvailable) {
			headerLineIdx = i
			break
		}
	}

	// Fallback for localized Winget output: look for the table separator line of dashes
	if headerLineIdx == -1 {
		for i, line := range lines {
			if isWingetSeparatorLine(line) && i > 0 {
				headerLineIdx = i - 1
				break
			}
		}
	}

	if headerLineIdx == -1 || headerLineIdx+1 >= len(lines) {
		return rows, nil
	}

	cols, ok, err := parseWingetHeaderColumns(lines[headerLineIdx], requireAvailable)
	if err != nil {
		return nil, err
	}
	if !ok {
		return rows, nil
	}

	// The row after headers should be a line of dashes, so we start at +2
	for i := headerLineIdx + 2; i < len(lines); i++ {
		line := strings.TrimRight(lines[i], "\r\n ")
		if line == "" {
			continue
		}
		if lastCR := strings.LastIndex(line, "\r"); lastCR != -1 {
			line = line[lastCR+1:]
		}
		if strings.HasPrefix(strings.TrimSpace(line), "---") {
			continue
		}

		// Recompute column offsets when encountering a subsequent table header (e.g., explicit-targeting section).
		hasNextSeparator := i+1 < len(lines) && isWingetSeparatorLine(lines[i+1])
		if isWingetHeaderLine(line, requireAvailable) || hasNextSeparator {
			if nextCols, ok, _ := parseWingetHeaderColumns(line, requireAvailable); ok {
				cols = nextCols
				if hasNextSeparator {
					i++
				}
				continue
			}
		}

		runes := []rune(line)
		totalWidth := 0
		for _, r := range runes {
			totalWidth += runeDisplayWidth(r)
		}
		if totalWidth < cols.minRowWidth {
			continue
		}

		name := strings.TrimSpace(sliceByDisplayWidth(runes, 0, cols.idIdx))
		id := strings.TrimSpace(sliceByDisplayWidth(runes, cols.idIdx, cols.versionIdx))
		ver := strings.TrimSpace(sliceByDisplayWidth(runes, cols.versionIdx, cols.verEndIdx))

		var avail, src string
		if requireAvailable {
			if totalWidth > cols.sourceIdx {
				avail = strings.TrimSpace(sliceByDisplayWidth(runes, cols.availableIdx, cols.sourceIdx))
				src = strings.TrimSpace(sliceByDisplayWidth(runes, cols.sourceIdx, -1))
			} else {
				avail = strings.TrimSpace(sliceByDisplayWidth(runes, cols.availableIdx, -1))
			}
		}

		isRepeatHeader := (strings.EqualFold(name, "Name") && (strings.EqualFold(id, "Id") || strings.EqualFold(id, "ID"))) ||
			strings.EqualFold(id, "ID")
		if name == "" || id == "" || strings.HasPrefix(name, "-") || strings.Contains(id, " ") || isRepeatHeader {
			continue
		}
		if strings.ContainsRune(id, '\u2026') && !(allowTruncatedID && strings.HasSuffix(id, "\u2026")) {
			continue
		}
		if strings.ContainsRune(ver, '\u2026') || strings.ContainsRune(avail, '\u2026') {
			if requireAvailable {
				continue
			}
			if strings.ContainsRune(ver, '\u2026') {
				ver = ""
			}
		}
		checkID := id
		if allowTruncatedID && strings.HasSuffix(id, "\u2026") {
			checkID = strings.TrimSuffix(id, "\u2026")
		}
		if pm.ValidateWingetID(checkID) != nil {
			continue
		}
		if strings.EqualFold(ver, "Unknown") {
			if requireAvailable {
				continue
			}
			ver = ""
		}

		rows = append(rows, wingetTableRow{
			name:      name,
			id:        id,
			version:   ver,
			available: avail,
			source:    src,
		})
	}

	return rows, nil
}

// parseWingetOutput parses the tabular output from winget.
// Winget outputs variable-spaced columns, so we find the column offsets from the header.
func parseWingetOutput(output string) ([]pm.PackageUpdate, error) {
	rows, err := parseWingetTable(output, true)
	if err != nil {
		return nil, err
	}
	updates := make([]pm.PackageUpdate, 0, len(rows))
	for _, r := range rows {
		updates = append(updates, pm.PackageUpdate{
			Name:             r.name,
			Id:               r.id,
			Version:          r.version,
			AvailableVersion: r.available,
			Source:           r.source,
			ManagerName:      "winget",
		})
	}
	return updates, nil
}
