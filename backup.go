package goisam

import (
	"bufio"
	"compress/flate"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jncss/goisam/internal/pager"
	"github.com/jncss/goisam/internal/table"
)

// backupTime is the date in the name of a backup. It is in UTC so that
// alphabetical order is the order of time, also when the clocks change.
const backupTime = "20060102-150405Z"

// oldTmp is how long a temporary file must have been untouched to be considered
// abandoned.
const oldTmp = 24 * time.Hour

// backupExt is added to the extension of the database: backups are compressed.
const backupExt = ".gz"

// BackupOptions configures Backup. nil is the same as the default values.
type BackupOptions struct {
	// Keep > 0 deletes, once the new backup is done, the oldest ones of this
	// database until Keep are left, counting the new one (0 = delete none).
	// It only touches files with a name like these, compressed or not; if two
	// databases have the same name, each one needs its own folder. If the cleanup
	// fails, Backup returns the error and the path too: the backup is there.
	Keep int
}

// Backup makes a compressed backup in the folder dir, which must exist, and
// returns the path of the new file. Its name is that of the database with the
// date, in UTC: for data.db, data-20261231-235959Z.db.gz. Restore gets the
// database back from it. Like CopyTo, it does not stop writes.
//
// Before compressing it, it checks all of it as Check does. If it is not correct
// it returns ErrCorrupt and does not keep it: most likely it is the original
// that is damaged. It also reads the compressed file back. While it is being
// made, the folder needs room for the copy without compressing too.
//
// opts can be nil: then no old backup is deleted. See BackupOptions.
func (db *DB) Backup(dir string, opts *BackupOptions) (string, error) {
	return db.BackupContext(context.Background(), dir, opts)
}

// BackupContext is Backup, but it stops with ctx.Err() when ctx ends, and then it
// leaves no file and deletes no old backup.
func (db *DB) BackupContext(ctx context.Context, dir string, opts *BackupOptions) (string, error) {
	var keep int
	if opts != nil {
		keep = opts.Keep
	}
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
		plain := filepath.Join(dir, prefix+at.Format(backupTime)+ext)
		path = plain + backupExt
		err := db.copyTo(ctx, path, func(tmp string) error {
			if err := checkCopy(ctx, tmp); err != nil {
				if ctx.Err() != nil {
					return err // it has not been checked whole
				}
				return fmt.Errorf("goisam: the backup is not correct, and it is not kept: %w", err)
			}
			// tmp keeps its name all the time: it is what reserves path.
			return compress(ctx, tmp, plain+".tmp")
		})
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

// checkCopy opens a finished copy and checks all of it.
func checkCopy(ctx context.Context, path string) error {
	c, err := Open(path, &Options{MustExist: true})
	if err != nil {
		return err
	}
	err = c.CheckContext(ctx)
	if e := c.Close(); err == nil {
		err = e
	}
	return err
}

// compress replaces the file with its compressed version, which it writes to tmp
// and reads back before replacing anything.
func compress(ctx context.Context, path, tmp string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	err = writeNew(tmp, fi.Mode(), func(out *os.File) error {
		z := gzip.NewWriter(out)
		if _, err := io.Copy(z, ctxReader{ctx, in}); err != nil {
			return err
		}
		if err := z.Close(); err != nil {
			return err
		}
		if _, err := out.Seek(0, io.SeekStart); err != nil {
			return err
		}
		n, err := decompress(io.Discard, ctxReader{ctx, out}) // it has its own checksum
		if err == nil && n != fi.Size() {
			err = fmt.Errorf("%w: the compressed copy has %d bytes instead of %d", ErrCorrupt, n, fi.Size())
		}
		return err
	})
	if err != nil {
		return err
	}
	in.Close() // on Windows an open file cannot be replaced
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// ctxReader reads from r until ctx ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

// writeNew creates a file with what write puts in it, and leaves it on disk. If
// anything fails, nothing is left of it.
func writeNew(path string, mode os.FileMode, write func(*os.File) error) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

// decompress writes to w what r has, which can also be a file that is not
// compressed. If r is damaged or cut short, it returns ErrCorrupt.
func decompress(w io.Writer, r io.Reader) (int64, error) {
	b := bufio.NewReader(r)
	if !isCompressed(b) {
		return io.Copy(w, b)
	}
	z, err := gzip.NewReader(b)
	var n int64
	if err == nil {
		n, err = io.Copy(w, z)
	}
	var damaged flate.CorruptInputError
	if errors.Is(err, gzip.ErrHeader) || errors.Is(err, gzip.ErrChecksum) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.As(err, &damaged) {
		err = fmt.Errorf("%w: the compressed backup is damaged: %w", ErrCorrupt, err)
	}
	return n, err
}

// isCompressed tells whether what comes next is gzip. No database begins like
// that.
func isCompressed(b *bufio.Reader) bool {
	start, _ := b.Peek(2)
	return string(start) == "\x1f\x8b"
}

func compressedFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return isCompressed(bufio.NewReader(f))
}

// Restore creates the database path from a backup made by Backup. It can also be
// one that is not compressed, such as a copy made by CopyTo.
//
// path must not exist: Restore never overwrites anything. To go back to a backup
// of a database, close it and rename its file first. All of it is checked before
// giving it its name, and if it is not correct it returns ErrCorrupt and leaves
// nothing. The backup is not modified. A backup of the previous version of the
// format is converted to the current one, as Upgrade does.
func Restore(backup, path string) error {
	return RestoreContext(context.Background(), backup, path)
}

// RestoreContext is Restore, but it stops with ctx.Err() when ctx ends, and then
// it leaves no file.
func RestoreContext(ctx context.Context, backup, path string) error {
	if err := restore(ctx, backup, path); err != nil {
		return fmt.Errorf("goisam: restoring %s: %w", backup, err)
	}
	return nil
}

func restore(ctx context.Context, backup, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	in, err := os.Open(backup)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	if fi.Size() == 0 {
		return fmt.Errorf("%w: it is empty", ErrCorrupt)
	}
	if err := absent(path); err != nil {
		return err
	}
	// The backup can be read-only, but the database is to be written.
	tmp := path + ".tmp"
	if err := writeNew(tmp, fi.Mode()|0o600, func(out *os.File) error {
		_, err := decompress(out, ctxReader{ctx, in})
		return err
	}); err != nil {
		return err
	}
	err = checkCopy(ctx, tmp)
	if pager.IsOld(err) {
		// Upgrade makes its copy at tmp: this one has to move aside.
		old := path + ".old.tmp"
		if err = os.Rename(tmp, old); err == nil {
			err = UpgradeContext(ctx, old, path) // it checks and publishes the new one
			os.Remove(old)
		}
		if err != nil {
			os.Remove(tmp)
			return err
		}
		pager.SyncDir(path)
		return nil
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = pager.Publish(tmp, path) // something could have appeared at path meanwhile
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	pager.SyncDir(path)
	return nil
}

// RestoreMemory opens a backup in memory, without writing any file: to look at
// it, or to try something with real data. What is changed is lost with Close, and
// the backup is not modified.
//
// It takes the same as Restore, and checks it in the same way: if it is not
// correct it returns ErrCorrupt, and one of the previous version of the format is
// converted. The rest is as in OpenMemory, also the options; PageSize is that of
// the backup. All of it has to fit in memory, without compressing.
func RestoreMemory(backup string, opts *Options) (*DB, error) {
	db, err := restoreMemory(backup, opts)
	if err != nil {
		return nil, fmt.Errorf("goisam: restoring %s in memory: %w", backup, err)
	}
	return db, nil
}

func restoreMemory(backup string, opts *Options) (*DB, error) {
	po, err := memoryOptions(opts)
	if err != nil {
		return nil, err
	}
	in, err := os.Open(backup)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	r, w := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := decompress(w, in)
		w.CloseWithError(err) // nil is io.EOF
	}()
	from := *po
	from.ReadOld = true
	p, err := pager.ReadMemory(r, &from)
	r.Close() // if it has not read everything, decompress stops
	<-done
	if err != nil {
		return nil, err
	}
	db := &DB{p: p, path: memoryName}
	if p.Old() {
		if db, err = db.convertMemory(po); err != nil {
			return nil, err
		}
	}
	if err := db.Check(); err != nil {
		db.Close()
		return nil, err
	}
	db.watch = opts.watcher()
	return db, nil
}

// convertMemory copies db, of the previous version of the format, to a new
// database in memory, and closes it.
func (db *DB) convertMemory(po *pager.Options) (*DB, error) {
	defer db.Close()
	o := *po
	o.PageSize = db.p.PageSize()
	p, err := pager.NewMemory(&o)
	if err != nil {
		return nil, err
	}
	tx, err := table.BeginRead(db.p, &db.defs)
	if err == nil {
		err = table.Copy(tx, p)
		tx.Rollback()
	}
	if err != nil {
		p.Close()
		return nil, err
	}
	return &DB{p: p, path: memoryName}, nil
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
		if ok { // they were not compressed before, and one is for a moment
			date, ok = strings.CutSuffix(strings.TrimSuffix(date, backupExt), ext)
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
