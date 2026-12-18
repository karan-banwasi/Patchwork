//go:build !darwin && !linux && !windows

package disk

import "os"

func Available(string) (uint64, error) { return 0, os.ErrInvalid }
