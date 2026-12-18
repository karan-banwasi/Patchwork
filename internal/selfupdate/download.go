// Package selfupdate stages release artifacts for verification before installation.
package selfupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
)

const MaxBinarySize int64 = 256 << 20

func Stage(f *os.File, src io.Reader) (string, error) {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(src, MaxBinarySize+1))
	if err == nil && (n == 0 || n > MaxBinarySize) {
		err = errors.New("invalid update size (expected 1 byte to 256 MiB)")
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return "", err
	}
	return strings.ToUpper(hex.EncodeToString(h.Sum(nil))), nil
}
