package version

import (
	"os/exec"
	"testing"
)

// Use the installed package manager as an independent oracle when available.
func TestNativeVersionOrder(t *testing.T) {
	if _, err := exec.LookPath("dpkg"); err != nil {
		t.Skip("dpkg unavailable")
	}
	for _, pair := range [][2]string{{"1.0~rc1", "1.0"}, {"1.0A", "1.0a"}, {"2:0.1", "1:3.0"}, {"1.0-01", "1.0-1"}, {"1.0", "1.0-0"}} {
		a, b := pair[0], pair[1]
		op := map[int]string{-1: "lt", 0: "eq", 1: "gt"}[Compare("apt", a, b)]
		if err := exec.CommandContext(t.Context(), "dpkg", "--compare-versions", a, op, b).Run(); err != nil {
			t.Errorf("dpkg disagrees with %s %s %s: %v", a, op, b, err)
		}
	}
}
