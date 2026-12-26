// Package extension holds the browser extension that reads an open e-mail
// thread. pm carries its files and writes them to the data folder, so an
// update of pm also updates the extension.
package extension

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
)

// ID is the extension's fixed id; it follows from the public key in the
// manifest. It is not a secret: the pairing token is.
const ID = "jgpbomgcldhjhkhfmpfomljbhnedkjbi"

//go:embed files
var files embed.FS

// Unpack writes the extension to dir, changing only the files that differ.
func Unpack(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return fs.WalkDir(files, "files", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := files.ReadFile(path)
		if err != nil {
			return err
		}
		target := filepath.Join(dir, d.Name())
		if old, err := os.ReadFile(target); err == nil && bytes.Equal(old, data) {
			return nil
		}
		return os.WriteFile(target, data, 0o600)
	})
}

// Version changes whenever a file of the extension changes.
func Version() string {
	h := sha256.New()
	_ = fs.WalkDir(files, "files", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, _ := files.ReadFile(path)
			h.Write(data)
		}
		return err
	})
	return hex.EncodeToString(h.Sum(nil))[:12]
}
