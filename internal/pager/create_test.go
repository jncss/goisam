package pager

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func onlyFile(t *testing.T, path string) {
	t.Helper()
	ents, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(ents) != 1 || ents[0].Name() != filepath.Base(path) {
		t.Fatalf("there should only be %s: %v (%v)", filepath.Base(path), ents, err)
	}
}

// Whoever opens a file while another creates it must never find it half done.
func TestCreateIsAtomic(t *testing.T) {
	dir := t.TempDir()
	for i := range 200 {
		path := filepath.Join(dir, "a.db")
		stop, done := make(chan struct{}), make(chan error, 1)
		go func() {
			for {
				select {
				case <-stop:
					done <- nil
					return
				default:
				}
				p, err := Open(path, nil)
				if err == nil {
					p.Close()
				} else if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, ErrLocked) {
					done <- err
					return
				}
			}
		}()
		p, err := Create(path, &Options{NoSync: true})
		close(stop)
		e := <-done
		if err == nil {
			p.Close() // before any Fatal: on Windows an open file cannot be deleted
		}
		if e != nil {
			t.Fatalf("round %d: %v", i, e)
		}
		if err != nil && !errors.Is(err, ErrLocked) { // the other one opened it first
			t.Fatal(err)
		}
		onlyFile(t, path)
		os.Remove(path)
	}
}

func TestCreateLeavesExistingFile(t *testing.T) {
	path := tmpPath(t)
	if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(path, nil); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	onlyFile(t, path)
	if b, _ := os.ReadFile(path); string(b) != "mine" {
		t.Fatalf("%q", b)
	}
}

func TestCreateWithoutHardLinks(t *testing.T) {
	defer func() { publishFile = publish }()
	publishFile = func(a, b string) error { return &os.LinkError{Op: "link", Old: a, New: b, Err: errors.ErrUnsupported} }
	path := tmpPath(t)
	p := mustCreate(t, path, &Options{PageSize: 1024, FileMode: 0o640})
	commitOne(t, p, 5)
	p.Close()
	onlyFile(t, path)
	if st, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o640 {
		t.Fatal(st.Mode(), err)
	}
	if _, err := Create(path, nil); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	if p := mustOpen(t, path, nil); p.PageSize() != 1024 || p.Stats().TxID != 1 {
		t.Fatalf("%+v", p.Stats())
	}
}

// A temporary file from an interrupted creation must not get in the way.
func TestCreateAfterInterruption(t *testing.T) {
	path := tmpPath(t)
	if err := os.WriteFile(path+".0123456789abcdef.tmp", []byte("half done"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	commitOne(t, mustCreate(t, path, nil), 1)
}

func TestCreateKeepsOptions(t *testing.T) {
	for _, c := range []struct{ size, pages, want int }{{0, 0, 8192}, {512, 0, 65536}, {65536, 0, 512}, {0, -1, 0}, {0, 7, 7}} {
		path := tmpPath(t)
		p := mustCreate(t, path, &Options{PageSize: c.size, CachePages: c.pages})
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		// When opening, the page size comes from the file.
		for _, p := range []*Pager{p, mustOpen(t, path, &Options{CachePages: c.pages})} {
			if p.cache.cap != c.want {
				t.Errorf("%+v: %d pages", c, p.cache.cap)
			}
		}
	}
	path := tmpPath(t)
	if _, err := Create(path, &Options{FileMode: 0o400}); err == nil {
		t.Error("a file that cannot be written")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("the file was left behind")
	}
}

// Publish never replaces what another program has just put at path, with links
// or without them.
func TestPublish(t *testing.T) {
	defer func() { publishFile = publish }()
	for _, links := range []bool{true, false} {
		if !links {
			publishFile = func(a, b string) error { return &os.LinkError{Op: "link", Old: a, New: b, Err: errors.ErrUnsupported} }
		}
		path := tmpPath(t)
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, []byte("new"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("theirs"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Publish(tmp, path); !errors.Is(err, os.ErrExist) {
			t.Fatal(links, err)
		}
		if b, _ := os.ReadFile(path); string(b) != "theirs" {
			t.Fatalf("links %v: %q", links, b)
		}
		if _, err := os.Stat(tmp); err != nil {
			t.Fatal(links, "tmp must still be there:", err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := Publish(tmp, path); err != nil {
			t.Fatal(links, err)
		}
		if b, _ := os.ReadFile(path); string(b) != "new" {
			t.Fatalf("links %v: %q", links, b)
		}
		if _, err := os.Stat(tmp); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(links, "tmp is left:", err)
		}
	}
}
