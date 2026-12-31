package tool

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"unicode/utf8"

	"github.com/eul-ai/eul/atomicfile"
)

const maxTextFileBytes = 16 * 1024 * 1024

// fileMutation serializes file changes so concurrent edits within one tool
// round apply in turn instead of overwriting each other.
var fileMutation sync.Mutex

type textSnapshot struct {
	data []byte
	mode os.FileMode
}

func loadText(folder *os.Root, name string) (textSnapshot, error) {
	file, err := folder.Open(name)
	if err != nil {
		return textSnapshot{}, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return textSnapshot{}, err
	}
	if !info.Mode().IsRegular() {
		return textSnapshot{}, fmt.Errorf("%s is not a regular file", filepath.ToSlash(name))
	}
	data, err := io.ReadAll(io.LimitReader(file, maxTextFileBytes+1))
	if err != nil {
		return textSnapshot{}, err
	}
	if err := validateText(data); err != nil {
		return textSnapshot{}, err
	}
	return textSnapshot{data: data, mode: info.Mode()}, nil
}

func replaceText(folder *os.Root, name string, data []byte, mode os.FileMode) error {
	if err := validateText(data); err != nil {
		return err
	}
	return atomicfile.WriteIn(folder, name, data, mode)
}

func validateText(data []byte) error {
	if len(data) > maxTextFileBytes {
		return fmt.Errorf("text file exceeds %d bytes", maxTextFileBytes)
	}
	if isBinary(data) {
		return errors.New("binary file is not supported")
	}
	return nil
}

func isBinary(data []byte) bool {
	return !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0
}
