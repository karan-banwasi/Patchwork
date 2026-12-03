package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/karan-banwasi/patchwork/internal/pm"
	"golang.org/x/term"
)

var (
	// ErrSelectionCanceled is returned when the user cancels package selection.
	ErrSelectionCanceled = errors.New("selection canceled by user")
	// ErrNonInteractive is returned when interactive selection is attempted in a non-TTY environment.
	ErrNonInteractive = errors.New("interactive selection requires an interactive terminal (TTY); pass --all or specify package IDs")
)

// MultiSelector abstracts interactive package update checklist selection.
type MultiSelector interface {
	Select(message string, candidates []pm.PackageUpdate) ([]pm.PackageUpdate, error)
}

// IndexMultiSelector prompts the user with an interactive arrow-key/spacebar TUI checklist,
// tracking selections internally by candidate slice index.
type IndexMultiSelector struct {
	Stdin  io.Reader
	Stdout io.Writer
}

func NewIndexMultiSelector(stdin io.Reader, stdout io.Writer) *IndexMultiSelector {
	return &IndexMultiSelector{
		Stdin:  stdin,
		Stdout: stdout,
	}
}

// isInteractive reports whether r is connected to a terminal.
func isInteractive(r io.Reader) bool {
	if f, ok := r.(*os.File); ok {
		return term.IsTerminal(int(f.Fd()))
	}
	return false
}

// Select renders an interactive arrow-key and spacebar checkbox selector in the terminal
// and returns the chosen packages keyed by their candidate slice index.
func (s *IndexMultiSelector) Select(message string, candidates []pm.PackageUpdate) ([]pm.PackageUpdate, error) {
	if len(candidates) == 0 {
		return nil, nil
	}

	stdin := s.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	stdout := s.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}

	if !isInteractive(stdin) {
		return nil, ErrNonInteractive
	}
	inFile := stdin.(*os.File)

	var outFile *os.File
	if f, ok := stdout.(*os.File); ok {
		outFile = f
	}
	if outFile != nil && !isInteractive(outFile) {
		return nil, ErrNonInteractive
	}

	restore, width, height, err := prepareInteractiveTerminal(inFile, outFile)
	if err != nil {
		return nil, ErrNonInteractive
	}
	defer restore()

	return runInteractiveSelectLoop(stdin, stdout, message, candidates, width, height)
}

func truncateRow(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	if maxRunes <= 3 {
		return string([]rune(s)[:maxRunes])
	}
	return string([]rune(s)[:maxRunes-3]) + "..."
}

// runInteractiveSelectLoop drives the arrow-key and spacebar multi-select UI over r and w.
// Selections are tracked strictly by 0-based index into candidates.
func runInteractiveSelectLoop(r io.Reader, w io.Writer, message string, candidates []pm.PackageUpdate, termWidth, termHeight int) ([]pm.PackageUpdate, error) {
	total := len(candidates)
	if total == 0 {
		return nil, nil
	}

	maxNameLen, maxIdLen, maxVersionLen, maxAvailLen := getDefaultPackageColumnWidths(candidates)
	rows := make([]string, total)
	for i, pkg := range candidates {
		rows[i] = formatUpdateRow(pkg, maxNameLen, maxIdLen, maxVersionLen, maxAvailLen)
	}

	pageSize := 15
	if termHeight > 6 && termHeight-4 < pageSize {
		pageSize = termHeight - 4
	}
	if pageSize < 3 {
		pageSize = 3
	}

	maxRowWidth := 0
	if termWidth > 10 {
		maxRowWidth = termWidth - 8
	}

	checked := make([]bool, total)
	cursor := 0
	renderedLines := 0

	// Hide cursor while the interactive menu is active; always restore on return.
	fmt.Fprint(w, "\x1b[?25l")
	defer fmt.Fprint(w, "\x1b[?25h")

	clearMenu := func() {
		if renderedLines > 0 {
			fmt.Fprintf(w, "\x1b[%dA\r\x1b[J", renderedLines)
			renderedLines = 0
		}
	}

	renderFrame := func() {
		if renderedLines > 0 {
			fmt.Fprintf(w, "\x1b[%dA\r", renderedLines)
		}

		var b strings.Builder
		lines := 0

		// Header prompt line clamped to terminal width to prevent line-wrapping corruption
		headerText := message + "  [Use arrows to move, space to select, <right> to all, <left> to none, enter to confirm]"
		if termWidth > 4 {
			headerText = truncateRow(headerText, termWidth-3)
		}
		b.WriteString("\x1b[2K\x1b[1;32m?\x1b[0m \x1b[1m")
		if idx := strings.Index(headerText, "  ["); idx >= 0 {
			b.WriteString(headerText[:idx])
			b.WriteString("\x1b[0m\x1b[36m")
			b.WriteString(headerText[idx:])
		} else {
			b.WriteString(headerText)
		}
		b.WriteString("\x1b[0m\r\n")
		lines++

		// Calculate visible slice window [startIdx, endIdx)
		startIdx := 0
		endIdx := total
		if total > pageSize {
			startIdx = cursor - pageSize/2
			if startIdx < 0 {
				startIdx = 0
			}
			endIdx = startIdx + pageSize
			if endIdx > total {
				endIdx = total
				startIdx = endIdx - pageSize
			}
		}

		for i := startIdx; i < endIdx; i++ {
			b.WriteString("\x1b[2K")
			if i == cursor {
				b.WriteString("\x1b[1;36m>\x1b[0m")
			} else {
				b.WriteString(" ")
			}
			if checked[i] {
				b.WriteString("\x1b[32m [✓] \x1b[0m")
			} else {
				b.WriteString(" [ ] ")
			}
			b.WriteString(" ")
			b.WriteString(truncateRow(rows[i], maxRowWidth))
			b.WriteString("\r\n")
			lines++
		}

		if total > pageSize {
			footer := fmt.Sprintf("  (Move up/down to reveal more items — %d/%d)", cursor+1, total)
			if termWidth > 1 {
				footer = truncateRow(footer, termWidth-1)
			}
			fmt.Fprintf(&b, "\x1b[2K\x1b[90m%s\x1b[0m\r\n", footer)
			lines++
		}

		fmt.Fprint(w, b.String())
		renderedLines = lines
	}

	renderConfirmed := func() {
		clearMenu()
		var b strings.Builder
		b.WriteString("\x1b[1;32m?\x1b[0m \x1b[1m")
		b.WriteString(message)
		b.WriteString("\x1b[0m\r\n")
		for i := 0; i < total; i++ {
			if checked[i] {
				b.WriteString("  \x1b[36m")
				b.WriteString(rows[i])
				b.WriteString("\x1b[0m\r\n")
			}
		}
		fmt.Fprint(w, b.String())
	}

	renderFrame()

	var buf [32]byte
	for {
		n, err := r.Read(buf[:])
		if n == 0 {
			if err != nil {
				clearMenu()
				if errors.Is(err, io.EOF) {
					return nil, ErrSelectionCanceled
				}
				return nil, err
			}
			continue
		}

		data := buf[:n]
		for i := 0; i < len(data); {
			ch := data[i]

			// ANSI escape sequences (\x1b[A, \x1b[1;5A, \x1bOA, etc.) or standalone Esc
			if ch == 0x1b {
				rem := data[i:]
				if len(rem) >= 2 && rem[1] == '[' {
					j := i + 2
					for j < len(data) && data[j] >= 0x30 && data[j] <= 0x3f {
						j++
					}
					for j < len(data) && data[j] >= 0x20 && data[j] <= 0x2f {
						j++
					}
					if j < len(data) && data[j] >= 0x40 && data[j] <= 0x7e {
						params := string(data[i+2 : j])
						final := data[j]
						i = j + 1
						switch final {
						case 'A': // Up arrow
							cursor = (cursor - 1 + total) % total
						case 'B': // Down arrow
							cursor = (cursor + 1) % total
						case 'C': // Right arrow -> select all
							for idx := range checked {
								checked[idx] = true
							}
						case 'D': // Left arrow -> select none
							for idx := range checked {
								checked[idx] = false
							}
						case 'H': // Home
							cursor = 0
						case 'F': // End
							cursor = total - 1
						case '~':
							keyCode, _, _ := strings.Cut(params, ";")
							switch keyCode {
							case "5": // PageUp
								cursor -= pageSize
								if cursor < 0 {
									cursor = 0
								}
							case "6": // PageDown
								cursor += pageSize
								if cursor >= total {
									cursor = total - 1
								}
							case "1", "7": // Home
								cursor = 0
							case "4", "8": // End
								cursor = total - 1
							}
						}
						renderFrame()
					} else {
						// Consume incomplete CSI sequence safely without leaking parameter bytes
						i = j
					}
					continue
				}
				if len(rem) >= 3 && rem[1] == 'O' {
					code := rem[2]
					i += 3
					switch code {
					case 'A':
						cursor = (cursor - 1 + total) % total
					case 'B':
						cursor = (cursor + 1) % total
					case 'C':
						for idx := range checked {
							checked[idx] = true
						}
					case 'D':
						for idx := range checked {
							checked[idx] = false
						}
					case 'H':
						cursor = 0
					case 'F':
						cursor = total - 1
					}
					renderFrame()
					continue
				}
				// Standalone Esc cancels selection
				clearMenu()
				return nil, ErrSelectionCanceled
			}

			// Windows legacy scan-code prefix (0xE0 or 0x00)
			if ch == 0xE0 || ch == 0x00 {
				if rem := data[i:]; len(rem) >= 2 {
					scan := rem[1]
					i += 2
					switch scan {
					case 0x48: // Up
						cursor = (cursor - 1 + total) % total
					case 0x50: // Down
						cursor = (cursor + 1) % total
					case 0x4D: // Right -> select all
						for idx := range checked {
							checked[idx] = true
						}
					case 0x4B: // Left -> select none
						for idx := range checked {
							checked[idx] = false
						}
					}
					renderFrame()
					continue
				}
			}

			i++
			switch ch {
			case 0x03, 0x04, 'q', 'Q': // Ctrl+C, Ctrl+D, q
				clearMenu()
				return nil, ErrSelectionCanceled
			case ' ': // Space toggles current item
				checked[cursor] = !checked[cursor]
				renderFrame()
			case 'k', 'K': // Vim up
				cursor = (cursor - 1 + total) % total
				renderFrame()
			case 'j', 'J': // Vim down
				cursor = (cursor + 1) % total
				renderFrame()
			case 'a', 'A': // Select all
				for idx := range checked {
					checked[idx] = true
				}
				renderFrame()
			case 'n', 'N': // Select none
				for idx := range checked {
					checked[idx] = false
				}
				renderFrame()
			case '\r', '\n': // Enter confirms selection
				renderConfirmed()
				var selected []pm.PackageUpdate
				for idx, isChecked := range checked {
					if isChecked {
						selected = append(selected, candidates[idx])
					}
				}
				return selected, nil
			}
		}
	}
}

// MockMultiSelector is a mock MultiSelector for headless automated tests.
type MockMultiSelector struct {
	SelectedIndices []int
	Err             error
}

func (m *MockMultiSelector) Select(message string, candidates []pm.PackageUpdate) ([]pm.PackageUpdate, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	var out []pm.PackageUpdate
	for _, idx := range m.SelectedIndices {
		if idx >= 0 && idx < len(candidates) {
			out = append(out, candidates[idx])
		}
	}
	return out, nil
}

var defaultMultiSelector MultiSelector = NewIndexMultiSelector(nil, nil)

// SetDefaultSelectorForTest overrides the default selector for unit testing.
func SetDefaultSelectorForTest(sel MultiSelector) {
	if sel == nil {
		defaultMultiSelector = NewIndexMultiSelector(nil, nil)
	} else {
		defaultMultiSelector = sel
	}
}
