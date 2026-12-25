package vault

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"time"

	"projectmanager/internal/filelock"
)

func lockVault(ctx context.Context, root *os.Root) (*os.File, error) {
	const name = ".pm-sync.lock"
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if errors.Is(err, fs.ErrExist) {
		info, err := root.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fs.ErrInvalid
		}
		f, err = root.OpenFile(name, os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		current, err := f.Stat()
		if err != nil || !os.SameFile(info, current) {
			_ = f.Close()
			return nil, fs.ErrInvalid
		}
		return waitLock(ctx, f)
	}
	if err != nil {
		return nil, err
	}
	return waitLock(ctx, f)
}

func waitLock(ctx context.Context, f *os.File) (*os.File, error) {
	for ctx.Err() == nil {
		ok, err := filelock.Try(f)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		if ok {
			return f, nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(50 * time.Millisecond):
		}
	}
	_ = f.Close()
	return nil, ctx.Err()
}
