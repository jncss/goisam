package goisam

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// Volume test: it fills a large file and measures what each operation costs. It
// only runs on request, with the number of clients (each one has 10 invoices of
// 4 lines, that is, 51 records):
//
//	GOISAM_VOLUME=100000 TMPDIR=$HOME go test -run Volume -v -timeout 2h .
//
// GOISAM_CACHE changes Options.CachePages. It needs about 8 KB of disk per
// client, and 3 KB of memory. /tmp is usually memory: that is why TMPDIR is
// there.

type vClient struct {
	ID    int64  `goisam:"id,key,serial"`
	Name  string `goisam:"name,index:text"`
	Email string `goisam:"email,unique"`
	Notes string `goisam:"notes"`
}

type vInvoice struct {
	Num    int64     `goisam:"num,key,serial"`
	Client int64     `goisam:"client,index,ref=clients:cascade"`
	Date   time.Time `goisam:"date,index"`
	Total  float64   `goisam:"total"`
}

type vLine struct {
	Invoice int64   `goisam:"invoice,key:1,ref=invoices:cascade"`
	N       int64   `goisam:"n,key:2"`
	Product string  `goisam:"product"`
	Price   float64 `goisam:"price"`
}

// vLineIx is vLine with one more index.
type vLineIx struct {
	Invoice int64   `goisam:"invoice,key:1,ref=invoices:cascade"`
	N       int64   `goisam:"n,key:2"`
	Product string  `goisam:"product,index"`
	Price   float64 `goisam:"price"`
}

// vLineIx2 adds one with values that are all different and random, the worst
// case.
type vLineIx2 struct {
	Invoice int64   `goisam:"invoice,key:1,ref=invoices:cascade"`
	N       int64   `goisam:"n,key:2"`
	Product string  `goisam:"product,index"`
	Price   float64 `goisam:"price,index"`
}

type vDB struct {
	Tables[vDB]
	Clients  *Store[vClient]  `goisam:"clients"`
	Invoices *Store[vInvoice] `goisam:"invoices"`
	Lines    *Store[vLine]    `goisam:"lines"`
}

func TestVolume(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("GOISAM_VOLUME"))
	if n <= 0 {
		t.Skip("only with GOISAM_VOLUME")
	}
	cache, _ := strconv.Atoi(os.Getenv("GOISAM_CACHE"))
	opts := &Options{CachePages: cache}
	path := filepath.Join(t.TempDir(), "volume.db")
	db, err := Open(path, opts)
	must(t, err)
	defer func() { db.Close() }()
	s, err := OpenAll[vDB](db)
	must(t, err)

	size := func() string {
		fi, err := os.Stat(path)
		must(t, err)
		return fmt.Sprintf("%.0f MB", float64(fi.Size())/1e6)
	}
	// step measures f, which does ops operations, and the maximum memory it takes.
	step := func(name string, ops int, f func() error) {
		t.Helper()
		runtime.GC()
		var peak atomic.Uint64
		stop, done := make(chan bool), make(chan bool)
		go func() {
			defer close(done)
			for {
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				peak.Store(max(peak.Load(), m.HeapInuse))
				select {
				case <-stop:
					return
				case <-time.After(50 * time.Millisecond):
				}
			}
		}()
		start := time.Now()
		err := f()
		d := time.Since(start)
		close(stop)
		<-done
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		st := db.Stats()
		t.Logf("%-34s %10v  %10v/op  memory %5d MB  file %s, free %d", name, d.Round(time.Millisecond),
			(d / time.Duration(max(ops, 1))).Round(100*time.Nanosecond), peak.Load()>>20, size(), st.FreePages)
	}

	rng := rand.New(rand.NewPCG(1, 2))
	names := []string{"Anna", "Bernat", "Carla", "Dídac", "Èlia", "Ferran", "Gemma", "Hug", "Irene", "Joan"}
	day0 := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	// add adds clients with their invoices and lines, in one transaction.
	add := func(count int) error {
		return s.Update(func(s *vDB) error {
			cs := make([]*vClient, count)
			for i := range cs {
				cs[i] = &vClient{
					Name:  fmt.Sprintf("%s %s %d", names[rng.IntN(10)], names[rng.IntN(10)], rng.IntN(1e6)),
					Email: fmt.Sprintf("%016x@example.com", rng.Uint64()),
					Notes: "Test client, with a text that takes up some space",
				}
			}
			if err := s.Clients.Insert(cs...); err != nil {
				return err
			}
			var fs []*vInvoice
			for _, c := range cs {
				for range 10 {
					fs = append(fs, &vInvoice{Client: c.ID, Date: day0.Add(time.Duration(rng.IntN(5*365*24)) * time.Hour), Total: rng.Float64() * 1000})
				}
			}
			if err := s.Invoices.Insert(fs...); err != nil {
				return err
			}
			var ls []*vLine
			for _, f := range fs {
				for l := range int64(4) {
					ls = append(ls, &vLine{f.Num, l + 1, fmt.Sprintf("product %d", rng.IntN(5000)), rng.Float64() * 100})
				}
			}
			return s.Lines.Insert(ls...)
		})
	}
	const batch = 200 // clients per transaction
	for i := range 10 {
		step(fmt.Sprintf("child, part %d of 10 (records)", i+1), n/10*51, func() error {
			for left := n / 10; left > 0; left -= batch {
				if err := add(min(batch, left)); err != nil {
					return err
				}
			}
			return nil
		})
	}
	total := int64(n / 10 * 10)
	id := func() int64 { return rng.Int64N(total) + 1 }

	must(t, db.Close())
	step("open", 1, func() (err error) {
		if db, err = Open(path, opts); err == nil {
			s, err = OpenAll[vDB](db)
		}
		return err
	})
	step("random Get", 20000, func() error {
		for range 20000 {
			if _, err := s.Clients.Get(id()); err != nil {
				return err
			}
		}
		return nil
	})
	step("invoices of a client", 5000, func() error {
		for range 5000 {
			if fs, err := s.Invoices.By("client").Eq(id()).Slice(); err != nil || len(fs) != 10 {
				return fmt.Errorf("%d invoices: %w", len(fs), err)
			}
		}
		return nil
	})
	step("first 20 by name prefix", 2000, func() error {
		for range 2000 {
			if _, err := s.Clients.By("name").Prefix(names[rng.IntN(10)][:3]).Limit(20).Slice(); err != nil {
				return err
			}
		}
		return nil
	})
	step("walk all the lines", n/10*400, func() error {
		var err error
		got := 0
		for _, err = range s.Lines.All() {
			if err != nil {
				return err
			}
			got++
		}
		if got != n/10*400 {
			return fmt.Errorf("%d lines", got)
		}
		return nil
	})
	small := func(name string) {
		step(name, 300, func() error {
			for range 300 {
				c, err := s.Clients.Get(id())
				if errors.Is(err, ErrNotFound) {
					continue
				}
				c.Notes = "changed"
				if err == nil {
					err = s.Clients.Update(&c)
				}
				if err != nil {
					return err
				}
			}
			return nil
		})
	}
	small("change a client (commit)")
	step("delete a client, in cascade", 100, func() error {
		for range 100 {
			if err := s.Clients.Delete(id()); err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
		}
		return nil
	})
	step("delete 10% at once (clients)", n/10, func() error {
		_, err := s.Clients.By("").To(total / 10).Delete()
		return err
	})
	small("change a client, with free pages")
	step("delete 40% in chunks", n/10*4, func() error {
		for lo := total / 10; lo < total/2; lo += batch {
			if _, err := s.Clients.By("").From(lo + 1).To(min(lo+batch, total/2)).Delete(); err != nil {
				return err
			}
		}
		return nil
	})
	small("change a client, with more free pages")
	step("child 10% again (records)", n/10*51, func() error {
		for left := n / 10; left > 0; left -= batch {
			if err := add(min(batch, left)); err != nil {
				return err
			}
		}
		return nil
	})
	step("new index on the lines", 1, func() error {
		_, err := OpenStore[vLineIx](db, "lines")
		return err
	})
	step("new index, random values", 1, func() error {
		_, err := OpenStore[vLineIx2](db, "lines")
		return err
	})
	step("Check", 1, db.Check)
	step("CopyTo", 1, func() error {
		cp := path + ".copy"
		if err := db.CopyTo(cp); err != nil {
			return err
		}
		fi, err := os.Stat(cp)
		if err == nil {
			t.Logf("the copy takes %.0f MB", float64(fi.Size())/1e6)
		}
		return err
	})
}
