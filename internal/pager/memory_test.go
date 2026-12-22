package pager

import (
	"bytes"
	"errors"
	"io"
	"math/rand"
	"os"
	"testing"
)

// memDisk must do the same as a file.
func TestMemDisk(t *testing.T) {
	const ps = 512
	f, err := os.Create(tmpPath(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d := &memDisk{pageSize: ps}
	rng := rand.New(rand.NewSource(1))
	size := int64(0)
	for step := range 20000 {
		switch n := rng.Intn(20); {
		case n == 0:
			size = ps * rng.Int63n(20)
			if err := errors.Join(d.Truncate(size), f.Truncate(size)); err != nil {
				t.Fatal(err)
			}
		case n < 10 && size > 0:
			off := rng.Int63n(size)
			b := make([]byte, rng.Int63n(min(3*ps, size-off)+1))
			rng.Read(b)
			_, err1 := d.WriteAt(b, off)
			_, err2 := f.WriteAt(b, off)
			clear(b) // it must have kept a copy
			if err := errors.Join(err1, err2); err != nil {
				t.Fatal(err)
			}
		default: // also beyond the end
			off := rng.Int63n(size + ps)
			got, want := make([]byte, rng.Intn(3*ps)+1), make([]byte, 3*ps)
			rng.Read(got)
			want = want[:len(got)]
			n1, err1 := d.ReadAt(got, off)
			n2, err2 := f.ReadAt(want, off)
			if n1 != n2 || err1 != err2 || !bytes.Equal(got[:n1], want[:n2]) {
				t.Fatalf("step %d: ReadAt(%d, %d) gives %d, %v; the file, %d, %v", step, len(got), off, n1, err1, n2, err2)
			}
		}
	}
	if _, err := d.WriteAt(make([]byte, 1), size); err != io.ErrShortWrite {
		t.Errorf("writing beyond the end: %v", err)
	}
	if d.Truncate(ps+1) == nil || d.Truncate(-ps) == nil {
		t.Error("Truncate accepts pieces of pages")
	}
}

func TestMemoryPager(t *testing.T) {
	for _, o := range []*Options{{Shared: true}, {ReadOnly: true}, {ReadOld: true}, {PageSize: 1000}, {FileMode: 0o400}} {
		if _, err := NewMemory(o); err == nil {
			t.Errorf("%+v is accepted", *o)
		}
	}
	p, err := NewMemory(&Options{PageSize: 512, CachePages: -1})
	if err != nil {
		t.Fatal(err)
	}
	id := commitOne(t, p, 7)

	// A discarded transaction gives its memory back.
	n := len(p.mem.pages)
	tx := mustBegin(t, p)
	for range 100 {
		mustAlloc(t, tx, 1)
	}
	tx.p.txPages = 1
	if err := tx.Spill(); err != nil {
		t.Fatal(err)
	}
	if len(p.mem.pages) < 100 {
		t.Errorf("Spill has only left %d pages", len(p.mem.pages))
	}
	tx.Rollback()
	if len(p.mem.pages) != n {
		t.Errorf("there are %d pages after the Rollback, and there were %d", len(p.mem.pages), n)
	}

	r, err := p.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	if b, err := r.Read(id); err != nil || b[PageHeader] != 7 {
		t.Errorf("read %v", err)
	}
	r.Close()
	if err := errors.Join(p.Close(), p.Close()); err != nil {
		t.Error(err)
	}
	if p.mem.pages != nil {
		t.Error("Close does not release the memory")
	}
	if _, err := p.BeginRead(); err != ErrClosed {
		t.Errorf("BeginRead after Close: %v", err)
	}
}
