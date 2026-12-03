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
