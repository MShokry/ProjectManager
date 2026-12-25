package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"projectmanager/internal/server"
	"projectmanager/internal/store"
	"projectmanager/internal/update"
)

func runRollback(ctx context.Context, home string, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("rollback", flag.ContinueOnError)
	database := flags.Bool("database", false, "restore the matching pre-update database backup")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: pm rollback [--database]")
	}
	path, err := executable()
	if err != nil {
		return err
	}
	return rollback(ctx, home, path, version, *database, out)
}

func rollback(ctx context.Context, home, path, current string, database bool, out io.Writer) error {
	lock, err := server.AcquireInstance(home)
	if err != nil {
		return err
	}
	if lock == nil {
		return errors.New("stop pm before running rollback")
	}
	defer server.ReleaseInstance(lock)
	previous := update.Previous(path)
	oldVersion, err := update.ProgramValue(ctx, previous, "version")
	if err != nil {
		return fmt.Errorf("could not run the previous program at %s: %w", previous, err)
	}
	schema, err := update.ProgramValue(ctx, previous, "schema-version")
	// The release before schema-version was introduced used schema 1.
	if err != nil && oldVersion == "0.1.0" {
		schema = "1"
	}
	supported, err := strconv.Atoi(schema)
	if err != nil || supported < 1 {
		return fmt.Errorf("could not determine the database schema supported by pm %s", oldVersion)
	}
	pathDB := filepath.Join(home, "pm.db")
	if _, err := os.Stat(pathDB); err == nil {
		currentSchema, err := store.InspectSchema(ctx, pathDB)
		if err != nil {
			return err
		}
		if currentSchema > supported && !database {
			copied := ""
			if c := store.UpgradeCopy(pathDB); c != "" {
				copied = "; the copy made before the upgrade is " + c
			}
			return fmt.Errorf("database schema %d is newer than pm %s supports (%d); run pm rollback --database to restore the matching backup%s", currentSchema, oldVersion, supported, copied)
		}
	} else if !os.IsNotExist(err) || database {
		return err
	}
	var backup, saved string
	if database {
		if !update.ValidVersion(current) {
			return errors.New("cannot identify an update backup for this version")
		}
		backup = update.BackupPath(home, current)
		v, err := store.InspectSchema(ctx, backup)
		if err != nil {
			if c := store.UpgradeCopy(pathDB); c != "" {
				return fmt.Errorf("open matching backup %s: %w; the copy made before the upgrade is %s (stop pm, then use it in place of %s)", backup, err, c, pathDB)
			}
			return fmt.Errorf("open matching backup %s: %w", backup, err)
		}
		if v < 1 || v > supported {
			return fmt.Errorf("backup %s has schema %d, incompatible with pm %s", backup, v, oldVersion)
		}
		saved = filepath.Join(filepath.Dir(backup), "saved-"+current+"-"+time.Now().UTC().Format("20060102T150405.000000000Z")+".db")
	}
	if err := update.Swap(path); err != nil {
		return err
	}
	if database {
		if err := store.SaveAndRestore(ctx, pathDB, backup, saved); err != nil {
			return errors.Join(fmt.Errorf("restore database: %w", err), update.Swap(path))
		}
		fmt.Fprintln(out, "Current database saved to", saved)
	}
	fmt.Fprintf(out, "Restored pm %s. Run pm to start it.\n", oldVersion)
	return nil
}
