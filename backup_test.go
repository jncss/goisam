package goisam

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jncss/goisam/btree"
)

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	must(t, err)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// backupName is the name that a backup from some time ago would have.
func backupName(db *DB, ago time.Duration) string {
	base := strings.TrimSuffix(filepath.Base(db.path), ".db")
	return base + "-" + time.Now().UTC().Add(-ago).Format(backupTime) + ".db"
}

func TestBackup(t *testing.T) {
	db, path := newDB(t)
	dir := t.TempDir()
	for i := range 5 { // several in the same second
		must(t, insert(db, fmt.Sprint("n", i)))
		name, err := db.Backup(dir, 0)
		must(t, err)
		if filepath.Dir(name) != dir || len(listDir(t, dir)) != i+1 {
			t.Fatal(name, listDir(t, dir))
		}
		c, err := Open(name, &Options{MustExist: true})
		must(t, err)
		if n := count(t, c); n != i+1 {
			t.Fatalf("backup %d has %d records", i, n)
		}
		must(t, c.Close())
	}
	names := listDir(t, dir)
	last, err := db.Backup(dir, 3)
	must(t, err)
	want := append(slices.Clone(names[3:]), filepath.Base(last))
	if got := listDir(t, dir); !slices.Equal(got, want) {
		t.Fatalf("%v are left, want %v", got, want)
	}
	last, err = db.Backup(dir, 1)
	must(t, err)
	if got := listDir(t, dir); !slices.Equal(got, []string{filepath.Base(last)}) {
		t.Fatal(got)
	}
	// Read-only permissions do not prevent checking it.
	if runtime.GOOS != "windows" {
		must(t, os.Chmod(path, 0o400))
		last, err = db.Backup(dir, 1)
		must(t, err)
		if fi, err := os.Stat(last); err != nil || fi.Mode().Perm() != 0o400 {
			t.Fatal(fi, err)
		}
	}
}

// The cleanup only touches the backups of this database.
func TestBackupCleansOnlyItsOwn(t *testing.T) {
	db, _ := newDB(t)
	dir := t.TempDir()
	base := strings.TrimSuffix(filepath.Base(db.path), ".db")
	write := func(name string) string {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte("mine"), 0o600))
		return name
	}
	foreign := []string{
		write(base + ".db"), write(base + "-20200101.db"), write(base + "-20209901-000000Z.db"),
		write(base + "-20200101-000000Z.db.gz"), write(base + "-20200101-000000Z"),
		write(base + "-old-20200101-000000Z.db"), write("x" + base + "-20200101-000000Z.db"),
		write(base + "-20200101-000000.5Z.db"),
		write(backupName(db, time.Hour) + ".tmp"), // maybe another process is making it
	}
	must(t, os.Mkdir(filepath.Join(dir, base+"-20200102-000000Z.db"), 0o700))
	foreign = append(foreign, base+"-20200102-000000Z.db")
	write(backupName(db, 2*time.Hour))
	future := write(backupName(db, -time.Hour)) // the clock was ahead
	abandoned := filepath.Join(dir, write(backupName(db, 50*time.Hour)+".tmp"))
	past := time.Now().Add(-2 * oldTmp)
	must(t, os.Chtimes(abandoned, past, past))

	name, err := db.Backup(dir, 2)
	must(t, err)
	want := append(foreign, future, filepath.Base(name))
	slices.Sort(want)
	if got := listDir(t, dir); !slices.Equal(got, want) {
		t.Fatalf("left\n%q, want\n%q", got, want)
	}
	// Even if there are newer ones, the one just made is not deleted.
	name, err = db.Backup(dir, 1)
	must(t, err)
	if got := listDir(t, dir); !slices.Contains(got, filepath.Base(name)) || slices.Contains(got, future) {
		t.Fatal(got)
	}
}

// If the backup fails, nothing of it is left and the old ones are not touched.
func TestBackupFailureKeepsOldOnes(t *testing.T) {
	db, _ := newDB(t)
	dir := t.TempDir()
	old := backupName(db, time.Hour)
	must(t, os.WriteFile(filepath.Join(dir, old), []byte("good"), 0o600))
	for i := range 10 {
		must(t, insert(db, fmt.Sprint("n", i)))
	}
	// An index with one entry too many: it can be copied, but it is not correct.
	damageIndex(t, db)
	name, err := db.Backup(dir, 1)
	wantErr(t, err, ErrCorrupt)
	if got := listDir(t, dir); name != "" || !slices.Equal(got, []string{old}) {
		t.Fatal(name, got)
	}

	if _, err := db.Backup(filepath.Join(dir, "no"), 1); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := db.Backup(filepath.Join(dir, old), 1); err == nil {
		t.Fatal("is not a folder")
	}
}

// Backups are made while writing: each one must be from a single moment.
func TestBackupWhileWriting(t *testing.T) {
	type account struct {
		ID      int64 `goisam:"id,key"`
		Balance int64 `goisam:"balance,index"`
	}
	db, err := Open(filepath.Join(t.TempDir(), "x.db"), nil)
	must(t, err)
	defer db.Close()
	s := store[account](t, db, "accounts")
	for i := range int64(50) {
		must(t, s.Insert(&account{i, 100}))
	}
	stop := make(chan bool)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := int64(0); ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			err := db.Update(func(tx *Tx) error {
				s := s.With(tx)
				a, err := s.Get(i % 50)
				b, err2 := s.Get((i*7 + 1) % 50)
				if a.ID == b.ID {
					return errors.Join(err, err2)
				}
				a.Balance, b.Balance = a.Balance-1, b.Balance+1
				return errors.Join(err, err2, s.Update(&a, &b))
			})
			if err != nil {
				t.Error(err)
				return
			}
		}
	}()
	dir := t.TempDir()
	for range 10 {
		name, err := db.Backup(dir, 2)
		if err != nil {
			t.Error(err)
			break
		}
		c, err := Open(name, nil)
		must(t, err)
		sum := int64(0)
		for r, err := range store[account](t, c, "accounts").All() {
			must(t, err)
			sum += r.Balance
		}
		must(t, c.Close())
		if sum != 5000 {
			t.Errorf("the backup mixes two moments: %d", sum)
		}
	}
	close(stop)
	wg.Wait()
	if n := len(listDir(t, dir)); n != 2 {
		t.Fatalf("%d backups are left", n)
	}
}

// damageIndex empties an index of table people without it being noticed when
// reading it.
func damageIndex(t *testing.T, db *DB) {
	t.Helper()
	w, err := db.p.BeginWrite()
	must(t, err)
	defer w.Rollback()
	cat := btree.Edit(w, w.Root())
	def, _, err := cat.Get([]byte("people"))
	must(t, err)
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(def))
	dec.UseNumber()
	must(t, dec.Decode(&m))
	m["Indexes"].([]any)[0].(map[string]any)["Root"] = 0
	def, err = json.Marshal(m)
	must(t, err)
	must(t, errors.Join(cat.Put([]byte("people"), def), w.SetRoot(cat.Root()), w.Commit()))
}

// Even if they finish at once, each backup has its own file.
func TestConcurrentBackups(t *testing.T) {
	db, _ := newDB(t)
	must(t, insert(db, "Anna"))
	dir := t.TempDir()
	const n, each = 4, 2
	names := make(chan string, n*each)
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range each {
				name, err := db.Backup(dir, 0)
				if err != nil {
					t.Error(err)
				}
				names <- filepath.Base(name)
			}
		}()
	}
	wg.Wait()
	close(names)
	var got []string
	for name := range names {
		got = append(got, name)
	}
	slices.Sort(got)
	if files := listDir(t, dir); !slices.Equal(got, files) {
		t.Fatalf("they say %v and there is %v", got, files)
	}
}
