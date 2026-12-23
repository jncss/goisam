package goisam

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// stopAfter is a context that ends the nth time it is looked at.
type stopAfter struct {
	left int
	done chan struct{}
}

func newStopAfter(n int) *stopAfter { return &stopAfter{n, make(chan struct{})} }

func (c *stopAfter) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *stopAfter) Done() <-chan struct{}       { return c.done }
func (c *stopAfter) Value(any) any               { return nil }
func (c *stopAfter) Err() error {
	if c.left > 0 {
		c.left--
		return nil
	}
	return context.Canceled
}

// TestStopAnywhere stops each long operation at every place where it looks at the
// context. It must always say so and leave the folder as it was, and once it is
// not stopped any more it must finish.
func TestStopAnywhere(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.db")
	db, err := Open(path, &Options{NoSync: true, PageSize: 512, CachePages: -1})
	must(t, err)
	defer db.Close()
	clients := store[client](t, db, "clients")
	must(t, db.Update(func(tx *Tx) error {
		for range 60 {
			must(t, clients.With(tx).Insert(&client{Name: "Anna", City: "Vic"}))
		}
		return nil
	}))
	copies := filepath.Join(dir, "copies")
	must(t, os.Mkdir(copies, 0o700))
	older := filepath.Join(copies, "data-20200101-000000Z.db.gz")
	must(t, os.WriteFile(older, nil, 0o600))
	from := t.TempDir()
	backup, err := db.Backup(from, nil)
	must(t, err)
	plain := filepath.Join(from, "plain.db")
	must(t, db.CopyTo(plain))
	old := oldFile(t)

	list := func() []string { return append(listDir(t, dir), listDir(t, copies)...) }
	made := filepath.Join(dir, "new.db")
	for _, c := range []struct {
		name string
		do   func(ctx context.Context) error
	}{
		{"check", db.CheckContext},
		{"copy", func(ctx context.Context) error { return db.CopyToContext(ctx, made) }},
		{"backup", func(ctx context.Context) error {
			path, err := db.BackupContext(ctx, copies, &BackupOptions{Keep: 1})
			if (path == "") != (err != nil) {
				t.Fatal("path and error", path, err)
			}
			return err
		}},
		{"restore", func(ctx context.Context) error { return RestoreContext(ctx, backup, made) }},
		{"restore plain", func(ctx context.Context) error { return RestoreContext(ctx, plain, made) }},
		{"restore old", func(ctx context.Context) error { return RestoreContext(ctx, old, made) }},
		{"upgrade", func(ctx context.Context) error { return UpgradeContext(ctx, old, made) }},
	} {
		before := list()
		stops := 0
		for n := 0; ; n++ {
			err := c.do(newStopAfter(n))
			if err == nil {
				break
			}
			if stops++; !errors.Is(err, context.Canceled) || errors.Is(err, ErrCorrupt) {
				t.Fatal(c.name, n, err)
			}
			if after := list(); !slices.Equal(before, after) {
				t.Fatalf("%s, stopped at %d: %q, and before %q", c.name, n, after, before)
			}
			if n > 200 && n%7 != 0 { // most of them are pages, all alike
				n += 5
			}
		}
		if stops < 10 {
			t.Errorf("%s: only %d places to stop at", c.name, stops)
		}
		if c.name == "backup" {
			if _, err := os.Stat(older); !errors.Is(err, os.ErrNotExist) {
				t.Error("the old backup is still there:", err)
			}
		} else if c.name != "check" {
			good, err := Open(made, nil)
			must(t, err)
			must(t, good.Check())
			must(t, good.Close())
			must(t, os.Remove(made))
		}
	}
}
