package goisam

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// backupTime is the date in the name of a backup. It is in UTC so that
// alphabetical order is the order of time, also when the clocks change.
const backupTime = "20060102-150405Z"

// oldTmp is how long a temporary file must have been untouched to be considered
// abandoned.
const oldTmp = 24 * time.Hour

// Backup makes a backup in the folder dir, which must exist, and returns the
// path of the new file. It is named after the database, with the date and time
// in UTC: for data.db, data-20261231-235959Z.db. Like CopyTo, it does not stop
// writes.
//
// Before accepting it, it checks all of it as Check does. If it is not correct
// it returns ErrCorrupt and does not keep it: most likely it is the original
// that is damaged.
//
// With keep > 0, once the new backup is done it deletes the oldest ones of this
// database until keep are left, counting the new one. It only touches files
// with a name like these; if two databases have the same name, each one needs
// its own folder. If the cleanup fails, it returns the error and the path too:
// the backup is there.
func (db *DB) Backup(dir string, keep int) (string, error) {
	// Without creating the folder: if it is on a disk that is not mounted, the
	// backups would end up on this one without anybody noticing.
	if fi, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("goisam: backup folder: %w", err)
	} else if !fi.IsDir() {
		return "", fmt.Errorf("goisam: %s is not a folder", dir)
	}
	ext := filepath.Ext(db.path)
	prefix := strings.TrimSuffix(filepath.Base(db.path), ext) + "-"

	var path string
	at := time.Now().UTC()
	for try := 0; ; try++ {
		path = filepath.Join(dir, prefix+at.Format(backupTime)+ext)
		err := db.copyTo(path, checkBackup)
		if err == nil {
			break
		}
		if try == 10 || !errors.Is(err, os.ErrExist) {
			return "", err
		}
		at = at.Add(time.Second) // there is another one from this very second
	}
	if err := cleanBackups(dir, prefix, ext, filepath.Base(path), keep); err != nil {
		return path, fmt.Errorf("goisam: the backup was made, but the old ones could not be deleted: %w", err)
	}
	return path, nil
}

func checkBackup(path string) error {
	c, err := Open(path, &Options{MustExist: true})
	if err != nil {
		return err
	}
	err = c.Check()
	if e := c.Close(); err == nil {
		err = e
	}
	if err != nil {
		return fmt.Errorf("goisam: the backup is not correct, and it is not kept: %w", err)
	}
	return nil
}

// cleanBackups leaves the keep newest backups, counting newest, which is never
// deleted even if the clock has gone backwards. It also removes the temporary
// files left by a process that died halfway through a backup.
func cleanBackups(dir, prefix, ext, newest string, keep int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var old []string
	var errs []error
	remove := func(name string) {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	for _, e := range entries {
		name, isTmp := strings.CutSuffix(e.Name(), ".tmp")
		date, ok := strings.CutPrefix(name, prefix)
		if ok {
			date, ok = strings.CutSuffix(date, ext)
		}
		if !ok || !e.Type().IsRegular() || name == newest {
			continue
		}
		if _, err := time.Parse(backupTime, date); err != nil || len(date) != len(backupTime) {
			continue
		}
		if !isTmp {
			old = append(old, name)
		} else if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > oldTmp {
			remove(e.Name())
		}
	}
	if keep > 0 {
		slices.Sort(old)
		for _, name := range old[:max(0, len(old)-(keep-1))] {
			remove(name)
		}
	}
	return errors.Join(errs...)
}
