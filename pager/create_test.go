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
		t.Fatalf("només hi havia d'haver %s: %v (%v)", filepath.Base(path), ents, err)
	}
}

// Qui obre un fitxer mentre un altre el crea no l'ha de trobar mai a mitges.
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
		if e := <-done; e != nil {
			t.Fatalf("volta %d: %v", i, e)
		}
		if err == nil {
			p.Close()
		} else if !errors.Is(err, ErrLocked) { // l'altre l'ha obert primer
			t.Fatal(err)
		}
		onlyFile(t, path)
		os.Remove(path)
	}
}

func TestCreateLeavesExistingFile(t *testing.T) {
	path := tmpPath(t)
	if err := os.WriteFile(path, []byte("meu"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(path, nil); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	onlyFile(t, path)
	if b, _ := os.ReadFile(path); string(b) != "meu" {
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

// Un temporal d'una creació interrompuda no ha de destorbar.
func TestCreateAfterInterruption(t *testing.T) {
	path := tmpPath(t)
	if err := os.WriteFile(path+".0123456789abcdef.tmp", []byte("a mitges"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	commitOne(t, mustCreate(t, path, nil), 1)
}

func TestCreateKeepsOptions(t *testing.T) {
	for _, c := range []struct{ pages, want int }{{0, DefaultCachePages}, {-1, 0}, {7, 7}} {
		p := mustCreate(t, tmpPath(t), &Options{CachePages: c.pages})
		if p.cache.cap != c.want {
			t.Errorf("CachePages %d: %d, volia %d", c.pages, p.cache.cap, c.want)
		}
	}
	path := tmpPath(t)
	if _, err := Create(path, &Options{FileMode: 0o400}); err == nil {
		t.Error("un fitxer que no es pot escriure")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("ha quedat el fitxer")
	}
}
