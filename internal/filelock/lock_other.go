//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package filelock

import "os"

func tryLock(*os.File) (bool, error) { return false, os.ErrInvalid }
