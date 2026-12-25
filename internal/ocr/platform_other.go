//go:build !darwin && !windows

package ocr

import (
	"os/exec"
)

func platform(string) (*Engine, error) {
	path, err := exec.LookPath("tesseract")
	if err != nil {
		return nil, nil
	}
	return &Engine{command: path, name: "tesseract"}, nil
}
