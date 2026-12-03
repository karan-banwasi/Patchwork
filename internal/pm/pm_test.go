package pm

import (
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"testing"
)

func TestWrapSudoNonInteractive(t *testing.T) {
	gotExe, gotArgs := WrapSudoNonInteractive("/usr/bin/apt-get", []string{"update"})
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		if sudoPath, err := exec.LookPath("sudo"); err == nil {
			if gotExe != sudoPath {
				t.Fatalf("got exe %q, want %q", gotExe, sudoPath)
			}
			wantArgs := []string{"-n", "/usr/bin/apt-get", "update"}
			if !reflect.DeepEqual(gotArgs, wantArgs) {
				t.Fatalf("got args %v, want %v", gotArgs, wantArgs)
			}
			return
		}
	}

	if gotExe != "/usr/bin/apt-get" {
		t.Fatalf("got exe %q, want /usr/bin/apt-get", gotExe)
	}
	if !reflect.DeepEqual(gotArgs, []string{"update"}) {
		t.Fatalf("got args %v, want [update]", gotArgs)
	}
}

func TestStripANSI(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "dec private mode cursor hide and show",
			in:   "\x1b[?25lLoading...\x1b[?25h",
			want: "Loading...",
		},
		{
			name: "colors and cursor movement",
			in:   "\x1b[1;32mOK\x1b[0m \x1b[2Kdone\x1b[1A",
			want: "OK done",
		},
		{
			name: "osc title sequence with bel and st",
			in:   "\x1b]0;Winget\x07Package\x1b]9;4;0\x1b\\",
			want: "Package",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripANSI(tc.in); got != tc.want {
				t.Errorf("StripANSI(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestLookPathCandidates(t *testing.T) {
	linuxGot := lookPathCandidates("linux", []string{"npm"}, []string{"npm.cmd", "npm.exe", "npm"})
	if !reflect.DeepEqual(linuxGot, []string{"npm"}) {
		t.Errorf("linux candidates = %v, want [npm]", linuxGot)
	}

	winGot := lookPathCandidates("windows", []string{"npm"}, []string{"npm.cmd", "npm.exe", "npm"})
	if !reflect.DeepEqual(winGot, []string{"npm.cmd", "npm.exe", "npm"}) {
		t.Errorf("windows candidates = %v, want [npm.cmd npm.exe npm]", winGot)
	}
}
