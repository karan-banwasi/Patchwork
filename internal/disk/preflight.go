// Package disk checks space on an explicitly selected staging filesystem.
package disk

import "fmt"

func Require(path string, bytes uint64) error {
	if bytes == 0 {
		return nil
	}
	n, err := Available(path)
	if err != nil {
		return fmt.Errorf("check available disk space: %w", err)
	}
	if n < bytes {
		return fmt.Errorf("insufficient space at %s: %d bytes available, %d required", path, n, bytes)
	}
	return nil
}
