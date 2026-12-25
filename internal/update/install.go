package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

func Previous(path string) string {
	if runtime.GOOS == "windows" && strings.EqualFold(filepath.Ext(path), ".exe") {
		return path[:len(path)-4] + ".previous" + path[len(path)-4:]
	}
	return path + ".previous"
}

func ProgramValue(ctx context.Context, path, command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, command)
	cmd.WaitDelay = time.Second
	hideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func BackupPath(home, version string) string {
	return filepath.Join(home, "backups", "before-"+version+".db")
}

// Apply leaves the existing binary at Previous(path) after a verified install.
func (c *Client) Apply(ctx context.Context, offer Offer, path, home string, backup func(context.Context, string) error) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	path = resolved
	f, err := os.CreateTemp(filepath.Dir(path), ".pm-update-*.exe")
	if err != nil {
		return fmt.Errorf("cannot write to the program folder (%w). Download the update at %s", err, c.ReleasePage())
	}
	defer os.Remove(f.Name())
	hash := sha256.New()
	n, err := c.read(ctx, "/download/v"+offer.Version+"/"+offer.file.Name, io.MultiWriter(f, hash), offer.file.Size)
	if err == nil && n != offer.file.Size {
		err = errors.New("downloaded program has the wrong size")
	}
	if err == nil && !strings.EqualFold(fmt.Sprintf("%x", hash.Sum(nil)), offer.file.SHA256) {
		err = errors.New("downloaded program checksum does not match")
	}
	if err == nil {
		err = f.Chmod(0755)
	}
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if got, err := ProgramValue(ctx, f.Name(), "version"); err != nil || got != offer.Version {
		return fmt.Errorf("downloaded program failed its version self-test (expected %s)", offer.Version)
	}
	if err := saveBackup(ctx, BackupPath(home, offer.Version), backup); err != nil {
		return fmt.Errorf("back up database: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := install(path, f.Name()); err != nil {
		return fmt.Errorf("replace the program (%w). Download the update at %s", err, c.ReleasePage())
	}
	pruneBackups(home, offer.Version)
	return nil
}

func saveBackup(ctx context.Context, destination string, backup func(context.Context, string) error) error {
	dir := filepath.Dir(destination)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(dir, ".pm-backup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	tmp := filepath.Join(stage, "snapshot.db")
	if err := backup(ctx, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, destination)
}

func pruneBackups(home, installed string) {
	dir := filepath.Dir(BackupPath(home, installed))
	entries, err := os.ReadDir(dir)
	if err != nil {
		log.Printf("list update backups: %v", err)
		return
	}
	var backups []os.FileInfo
	for _, e := range entries {
		version, ok := strings.CutPrefix(e.Name(), "before-")
		if !ok || !strings.HasSuffix(version, ".db") || !ValidVersion(strings.TrimSuffix(version, ".db")) {
			continue
		}
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			backups = append(backups, info)
		}
	}
	current := filepath.Base(BackupPath(home, installed))
	slices.SortFunc(backups, func(a, b os.FileInfo) int {
		if (a.Name() == current) != (b.Name() == current) {
			if a.Name() == current {
				return -1
			}
			return 1
		}
		if n := b.ModTime().Compare(a.ModTime()); n != 0 {
			return n
		}
		return strings.Compare(a.Name(), b.Name())
	})
	for _, old := range backups[min(3, len(backups)):] {
		if err := os.Remove(filepath.Join(dir, old.Name())); err != nil {
			log.Printf("remove old update backup: %v", err)
		}
	}
}

func install(path, incoming string) error {
	previous := Previous(path)
	stage, err := os.MkdirTemp(filepath.Dir(path), ".pm-replace-")
	if err != nil {
		return err
	}
	defer os.Remove(stage) // keep the staged program if a recovery rename fails
	old := filepath.Join(stage, "older")
	err = os.Rename(previous, old)
	hadOlder := err == nil
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	restoreOlder := func(err error) error {
		if hadOlder {
			err = errors.Join(err, os.Rename(old, previous))
		}
		return err
	}
	if err := os.Rename(path, previous); err != nil {
		return restoreOlder(err)
	}
	if err := os.Rename(incoming, path); err != nil {
		if recoverErr := os.Rename(previous, path); recoverErr != nil {
			return errors.Join(err, recoverErr)
		}
		return restoreOlder(err)
	}
	if hadOlder {
		if err := os.Remove(old); err != nil {
			// The older image can still be mapped by a process on Windows.
			// Undo the install so the user can retry after it exits.
			if undoErr := os.Rename(path, incoming); undoErr != nil {
				return errors.Join(err, undoErr)
			}
			if undoErr := os.Rename(previous, path); undoErr != nil {
				return errors.Join(err, undoErr)
			}
			return restoreOlder(err)
		}
	}
	return nil
}

// Swap exchanges the current and previous programs.
func Swap(path string) error {
	stage, err := os.MkdirTemp(filepath.Dir(path), ".pm-rollback-")
	if err != nil {
		return err
	}
	defer os.Remove(stage)
	tmp, previous := filepath.Join(stage, "current"), Previous(path)
	if err := os.Rename(path, tmp); err != nil {
		return err
	}
	if err := os.Rename(previous, path); err != nil {
		return errors.Join(err, os.Rename(tmp, path))
	}
	if err := os.Rename(tmp, previous); err != nil {
		if undoErr := os.Rename(path, previous); undoErr != nil {
			return errors.Join(err, undoErr)
		}
		return errors.Join(err, os.Rename(tmp, path))
	}
	return nil
}
