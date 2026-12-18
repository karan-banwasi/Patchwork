//go:build darwin || linux

package disk

import (
	"errors"
	"math/bits"

	"golang.org/x/sys/unix"
)

func Available(path string) (uint64, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return 0, err
	}
	if s.Bsize <= 0 {
		return 0, errors.New("invalid filesystem block size")
	}
	high, available := bits.Mul64(uint64(s.Bavail), uint64(s.Bsize))
	if high != 0 {
		return 0, errors.New("available filesystem space exceeds uint64")
	}
	return available, nil
}
