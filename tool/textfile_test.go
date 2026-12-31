package tool

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestTextFileRejectsOversizedAndNonRegularFiles(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "oversized.txt")
	oversized := bytes.Repeat([]byte("x"), maxTextFileBytes+1)
	if err := os.WriteFile(path, oversized, 0o644); err != nil {
		t.Fatal(err)
	}

	folder, err := os.OpenRoot(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()

	if _, err := loadText(folder, "oversized.txt"); err == nil {
		t.Fatal("loadText accepted an oversized file")
	}
	if _, err := loadText(folder, "."); err == nil {
		t.Fatal("loadText accepted a directory")
	}
	if err := replaceText(folder, "oversized.txt", oversized, 0o644); err == nil {
		t.Fatal("replaceText accepted oversized content")
	}
}
