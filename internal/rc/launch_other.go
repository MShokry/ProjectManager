//go:build !windows

package rc

import "errors"

func launchWindows(Plan) error { return errors.New("Windows terminal unavailable") }
