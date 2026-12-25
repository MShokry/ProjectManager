//go:build windows

package ocr

import (
	_ "embed"
	"os/exec"
	"path/filepath"
)

//go:embed assets/ocr.ps1
var asset []byte

func platform(dir string) (*Engine, error) {
	path, err := filepath.Abs(filepath.Join(dir, "ocr.ps1"))
	if err != nil {
		return nil, err
	}
	powershell, err := exec.LookPath("powershell.exe")
	if err != nil {
		return nil, err
	}
	if err := install(path, asset, 0600); err != nil {
		return nil, err
	}
	return &Engine{command: powershell, prefix: []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", path}, name: "windows"}, nil
}
