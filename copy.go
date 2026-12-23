package goisam

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/jncss/goisam/internal/pager"
	"github.com/jncss/goisam/internal/table"
)

// CopyTo copies the database to a new, compact file: without the free space
// that has built up and with full pages. It is useful for making backups while
// the database is in use, and for recovering space.
//
// It copies the state at the time of the call and does not block writes; while
// it lasts it counts as a View. path must not exist (os.ErrExist). The data is
// first written to path + ".tmp", and path only appears when the copy is
// complete and on disk.
func (db *DB) CopyTo(path string) error { return db.copyTo(context.Background(), path, nil) }

// CopyToContext is CopyTo, but it stops with ctx.Err() when ctx ends, and then
// it leaves no file.
func (db *DB) CopyToContext(ctx context.Context, path string) error { return db.copyTo(ctx, path, nil) }

// copyTo is CopyToContext. If check is not nil, it is called with the finished
// temporary file, which it can replace, and the copy is only kept if it returns
// no error.
func (db *DB) copyTo(ctx context.Context, path string, check func(tmp string) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := absent(path); err != nil {
		return err
	}
	tx, err := table.BeginReadContext(ctx, db.p, &db.defs)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	mode, err := db.p.FileMode()
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	p, err := pager.Create(tmp, &pager.Options{PageSize: db.p.PageSize(), FileMode: mode | 0o600})
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("goisam: another copy is running, or one was left halfway: %w", err)
	}
	if err != nil {
		return err
	}
	// Another copy could have had tmp until just now and have created path. While
	// tmp is ours, no other one can finish any more.
	if err = absent(path); err == nil {
		err = table.Copy(tx, p)
	}
	if e := p.Close(); err == nil {
		err = e
	}
	if err == nil && check != nil {
		err = check(tmp)
	}
	if err == nil {
		err = ctx.Err() // from here on it is quick, and it is finished
	}
	if err == nil {
		err = os.Chmod(tmp, mode) // at the end: they can be read-only
	}
	if err == nil {
		err = pager.Publish(tmp, path) // another program could have created path meanwhile
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	pager.SyncDir(path)
	return nil
}

// absent returns ErrExist if there is already something at path.
func absent(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return &fs.PathError{Op: "copy", Path: path, Err: os.ErrExist}
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
