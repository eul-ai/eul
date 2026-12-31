// Package atomicfile replaces files so that readers see either the old or the
// new content.
package atomicfile

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
)

// Write replaces the file at path, whose directory must exist.
func Write(path string, data []byte, mode os.FileMode) error {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()

	return WriteIn(root, filepath.Base(path), data, mode)
}

// WriteIn replaces the named file in root, where its directory must exist.
func WriteIn(root *os.Root, name string, data []byte, mode os.FileMode) error {
	temporaryName := filepath.Join(filepath.Dir(name), ".eul-"+rand.Text())
	temporary, err := root.OpenFile(temporaryName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(temporaryName)

	_, err = temporary.Write(data)
	if err := errors.Join(err, temporary.Chmod(mode), temporary.Sync(), temporary.Close()); err != nil {
		return err
	}
	return root.Rename(temporaryName, name)
}
