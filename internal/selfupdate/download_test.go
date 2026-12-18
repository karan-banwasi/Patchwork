package selfupdate

import (
	"errors"
	"os"
	"strings"
	"testing"
	"testing/iotest"
)

func TestStage(t *testing.T) {
	for _, fail := range []bool{false, true} {
		f, err := os.CreateTemp(t.TempDir(), "stage")
		if err != nil {
			t.Fatal(err)
		}
		if fail {
			if _, err := Stage(f, iotest.ErrReader(errors.New("broken"))); err == nil {
				t.Fatal("read error lost")
			}
		} else if digest, err := Stage(f, strings.NewReader("abc")); err != nil || digest != "BA7816BF8F01CFEA414140DE5DAE2223B00361A396177A9CB410FF61F20015AD" {
			t.Fatal(digest, err)
		}
		if _, err := f.Stat(); err == nil {
			t.Fatal("staging file still open")
		}
	}
}
