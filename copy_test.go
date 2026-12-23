package goisam

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCopyTo(t *testing.T) {
	db, path := newDB(t)
	for i := range 300 {
		must(t, insert(db, fmt.Sprint("n", i)))
	}
	if runtime.GOOS != "windows" {
		must(t, os.Chmod(path, 0o400))
	}
	dst := filepath.Join(t.TempDir(), "copy.db")
	// It is also possible within an Update, and it copies the last committed state.
	undo := errors.New("rollback")
	wantErr(t, db.Update(func(tx *Tx) error {
		must(t, tx.DropTable("people"))
		must(t, db.CopyTo(dst))
		return undo
	}), undo)

	st, err := os.Stat(dst)
	must(t, err)
	if was, err := os.Stat(path); err != nil || st.Mode() != was.Mode() || st.Size() >= was.Size() {
		t.Fatalf("copy %v %d, original %v %d", st.Mode(), st.Size(), was.Mode(), was.Size())
	}
	must(t, os.Chmod(dst, 0o600))
	c, err := Open(dst, &Options{MustExist: true})
	must(t, err)
	defer c.Close()
	must(t, c.Check())
	if a, b := count(t, db), count(t, c); a != 300 || b != a {
		t.Fatalf("original %d, copy %d", a, b)
	}
	noTmp(t, dst)
}

func noTmp(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the temporary file was left behind (%v)", err)
	}
}

func TestCopyToNeverOverwrites(t *testing.T) {
	db, path := newDB(t)
	wantErr(t, db.CopyTo(path), os.ErrExist)
	dst := filepath.Join(t.TempDir(), "c.db")
	must(t, os.WriteFile(dst, []byte("mine"), 0o600))
	wantErr(t, db.CopyTo(dst), os.ErrExist)
	noTmp(t, dst)

	other := filepath.Join(t.TempDir(), "d.db")
	must(t, os.WriteFile(other+".tmp", []byte("mine"), 0o600))
	wantErr(t, db.CopyTo(other), os.ErrExist)
	for _, f := range []string{dst, other + ".tmp"} {
		if b, err := os.ReadFile(f); err != nil || string(b) != "mine" {
			t.Fatalf("%s: %q %v", f, b, err)
		}
	}
	must(t, db.Check())
}

func TestCopyToFromDamagedFile(t *testing.T) {
	db, path := newDB(t)
	for i := range 100 {
		must(t, insert(db, fmt.Sprint("n", i)))
	}
	must(t, db.Close())
	b, err := os.ReadFile(path)
	must(t, err)
	// Each page is damaged, one at a time. Either the copy fails, or the page was
	// free and the copy must be complete: it can never lose anything silently.
	failed := 0
	for off := 1024; off < len(b); off += 512 {
		b[off+100] ^= 1
		must(t, os.WriteFile(path, b, 0o600))
		b[off+100] ^= 1
		d, err := Open(path, nil)
		if err != nil {
			continue // it belonged to the free list
		}
		dst := filepath.Join(t.TempDir(), "c.db")
		err = d.CopyTo(dst)
		dir := t.TempDir()
		_, errB := d.Backup(dir, &BackupOptions{Keep: 1})
		if n := len(listDir(t, dir)); errors.Is(errB, ErrCorrupt) != errors.Is(err, ErrCorrupt) || (n == 0) != (errB != nil) {
			t.Fatalf("CopyTo: %v, Backup: %v, with %d files", err, errB, n)
		}
		d.Close()
		noTmp(t, dst)
		if err != nil {
			failed++
			wantErr(t, err, ErrCorrupt)
			if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("there must be no backup")
			}
			continue
		}
		c, err := Open(dst, nil)
		must(t, err)
		must(t, c.Check())
		if n := count(t, c); n != 100 {
			t.Fatalf("page %d: the copy has %d records out of 100", off/512, n)
		}
		must(t, c.Close())
	}
	if failed < 5 {
		t.Fatalf("only %d copies failed", failed)
	}
}

// If another program creates the destination while the copy is made, the copy
// fails and what the other program wrote stays.
func TestCopyToDoesNotReplace(t *testing.T) {
	db, _ := newDB(t)
	must(t, insert(db, "Anna"))
	dst := filepath.Join(t.TempDir(), "copy.db")
	err := db.copyTo(context.Background(), dst, func(tmp string) error {
		other, err := Open(dst, nil)
		if err != nil {
			return err
		}
		if _, err := OpenStore[struct {
			ID int64 `goisam:"id,key"`
		}](other, "theirs"); err != nil {
			return err
		}
		return other.Close()
	})
	wantErr(t, err, os.ErrExist)
	if _, err := os.Stat(dst + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the temporary file is left:", err)
	}
	other, err := Open(dst, &Options{MustExist: true})
	must(t, err)
	defer other.Close()
	must(t, other.View(func(tx *Tx) error {
		_, err := tx.Table("theirs")
		return err
	}))
}
