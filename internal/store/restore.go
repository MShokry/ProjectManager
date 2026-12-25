package store

import (
	"context"
	"database/sql"
	"errors"

	"modernc.org/sqlite"
)

// InspectSchema reads the version without migrating the database.
func InspectSchema(ctx context.Context, path string) (int, error) {
	db, err := sql.Open("sqlite", databaseURL(path, "ro", false))
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var version int
	err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version)
	return version, err
}

// SaveAndRestore takes a snapshot first, then restores through SQLite so WAL
// and database pages remain consistent. The caller holds the instance lock.
func SaveAndRestore(ctx context.Context, path, backup, saved string) error {
	db, err := sql.Open("sqlite", databaseURL(path, "rw", false))
	if err != nil {
		return err
	}
	defer db.Close()
	d := &DB{db: db}
	if err := d.Backup(ctx, saved); err != nil {
		return err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	return conn.Raw(func(driver any) error {
		r, err := driver.(interface {
			NewRestore(string) (*sqlite.Backup, error)
		}).NewRestore(databaseURL(backup, "ro", false))
		if err != nil {
			return err
		}
		_, err = r.Step(-1)
		return errors.Join(err, r.Finish())
	})
}
