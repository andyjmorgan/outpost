//go:build !windows

package install

import (
	"errors"
	"os"
)

func removeFile(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
