package pager

import (
	"errors"
	"fmt"
	"io"
	"sync"
)

// NewMemory creates a file of pages in memory, which Close loses. Everything
// works as in a new file, but there is nothing to lock or to wait for. Shared,
// ReadOnly and ReadOld make no sense here, and are an error.
func NewMemory(opts *Options) (*Pager, error) {
	o := opts.resolve()
	if o.Shared || o.ReadOnly || o.ReadOld {
		return nil, errors.New("goisam: a database in memory cannot be opened with Shared or ReadOnly")
	}
	if err := o.check(); err != nil {
		return nil, err
	}
	m, buf := firstMeta(o)
	d := &memDisk{pageSize: o.PageSize}
	if err := d.Truncate(int64(len(buf))); err != nil {
		return nil, err
	}
	if _, err := d.WriteAt(buf, 0); err != nil {
		return nil, err
	}
	p := newPager(nil, d, o, m, int64(len(buf)))
	p.mem, p.mode = d, o.FileMode
	return p, nil
}

// memDisk is a disk in memory. It is kept in separate pages: growing copies
// none, and shrinking lets go of them.
type memDisk struct {
	pageSize int

	mu    sync.RWMutex
	pages [][]byte // nil = all zeros
}

// each calls f with the piece of b that goes in each page, and where in it. It
// returns the number of bytes for which there were pages.
func (d *memDisk) each(b []byte, off int64, f func(piece []byte, page, at int)) int {
	n := 0
	for n < len(b) {
		pos := off + int64(n)
		page, at := int(pos/int64(d.pageSize)), int(pos%int64(d.pageSize))
		if page >= len(d.pages) {
			break
		}
		piece := b[n:min(len(b), n+d.pageSize-at)]
		f(piece, page, at)
		n += len(piece)
	}
	return n
}

func (d *memDisk) ReadAt(b []byte, off int64) (int, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	n := d.each(b, off, func(piece []byte, page, at int) {
		if d.pages[page] == nil {
			clear(piece)
			return
		}
		copy(piece, d.pages[page][at:])
	})
	if n < len(b) {
		return n, io.EOF
	}
	return n, nil
}

// WriteAt does not grow the file: the pager calls Truncate first.
func (d *memDisk) WriteAt(b []byte, off int64) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := d.each(b, off, func(piece []byte, page, at int) {
		if d.pages[page] == nil {
			d.pages[page] = make([]byte, d.pageSize)
		}
		copy(d.pages[page][at:], piece)
	})
	if n < len(b) {
		return n, io.ErrShortWrite
	}
	return n, nil
}

func (d *memDisk) Truncate(size int64) error {
	if size < 0 || size%int64(d.pageSize) != 0 {
		return fmt.Errorf("goisam: %d bytes are not whole pages", size)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	n := int(size / int64(d.pageSize))
	if n <= len(d.pages) {
		clear(d.pages[n:]) // so that they can be released
		d.pages = d.pages[:n]
		return nil
	}
	d.pages = append(d.pages, make([][]byte, n-len(d.pages))...)
	return nil
}

func (d *memDisk) Sync() error { return nil }

// free releases the memory. Reading afterwards gives io.EOF.
func (d *memDisk) free() {
	d.mu.Lock()
	d.pages = nil
	d.mu.Unlock()
}
