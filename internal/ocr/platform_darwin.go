//go:build darwin

package ocr

import (
	_ "embed"
	"path/filepath"
)

//go:embed assets/pm-ocr
var asset []byte

func platform(dir string) (*Engine, error) {
	path := filepath.Join(dir, "pm-ocr")
	if err := install(path, asset, 0700); err != nil {
		return nil, err
	}
	return &Engine{command: path, name: "vision"}, nil
}
