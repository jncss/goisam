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

// Prova de volum: omple un fitxer gran i mesura què costa cada operació. Només
// s'executa si es demana, amb el nombre de clients (cada un té 10 factures de 4
// línies, o sigui 51 registres):
//
//	GOISAM_VOLUM=100000 TMPDIR=$HOME go test -run Volume -v -timeout 2h .
//
// GOISAM_CACHE canvia Options.CachePages. Necessita uns 8 KB de disc per client, i
// 3 KB de memòria. /tmp sol ser memòria: per això el TMPDIR.

type vClient struct {
	ID    int64  `goisam:"id,key,serial"`
	Nom   string `goisam:"nom,index:text"`
	Email string `goisam:"email,unique"`
	Notes string `goisam:"notes"`
}

type vFactura struct {
	Num    int64     `goisam:"num,key,serial"`
	Client int64     `goisam:"client,index,ref=clients:cascade"`
	Data   time.Time `goisam:"data,index"`
	Total  float64   `goisam:"total"`
}

type vLinia struct {
	Factura  int64   `goisam:"factura,key:1,ref=factures:cascade"`
	N        int64   `goisam:"n,key:2"`
	Producte string  `goisam:"producte"`
	Preu     float64 `goisam:"preu"`
}

// vLiniaIx és vLinia amb un índex més.
type vLiniaIx struct {
	Factura  int64   `goisam:"factura,key:1,ref=factures:cascade"`
	N        int64   `goisam:"n,key:2"`
	Producte string  `goisam:"producte,index"`
	Preu     float64 `goisam:"preu"`
}

// vLiniaIx2 n'hi afegeix un de valors tots diferents i a l'atzar, el pitjor cas.
type vLiniaIx2 struct {
	Factura  int64   `goisam:"factura,key:1,ref=factures:cascade"`
	N        int64   `goisam:"n,key:2"`
	Producte string  `goisam:"producte,index"`
	Preu     float64 `goisam:"preu,index"`
}

type vDB struct {
	Tables[vDB]
	Clients  *Store[vClient]  `goisam:"clients"`
	Factures *Store[vFactura] `goisam:"factures"`
	Linies   *Store[vLinia]   `goisam:"linies"`
}

func TestVolume(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("GOISAM_VOLUM"))
	if n <= 0 {
		t.Skip("només amb GOISAM_VOLUM")
	}
	cache, _ := strconv.Atoi(os.Getenv("GOISAM_CACHE"))
	opts := &Options{CachePages: cache}
	path := filepath.Join(t.TempDir(), "volum.db")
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
	// step mesura f, que fa ops operacions, i la memòria màxima que ocupa.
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
		t.Logf("%-34s %10v  %10v/op  memòria %5d MB  fitxer %s, lliures %d", name, d.Round(time.Millisecond),
			(d / time.Duration(max(ops, 1))).Round(100*time.Nanosecond), peak.Load()>>20, size(), st.FreePages)
	}

	rng := rand.New(rand.NewPCG(1, 2))
	noms := []string{"Anna", "Bernat", "Carla", "Dídac", "Èlia", "Ferran", "Gemma", "Hug", "Irene", "Joan"}
	day0 := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	// add afegeix clients amb les factures i les línies, en una transacció.
	add := func(count int) error {
		return s.Update(func(s *vDB) error {
			cs := make([]*vClient, count)
			for i := range cs {
				cs[i] = &vClient{
					Nom:   fmt.Sprintf("%s %s %d", noms[rng.IntN(10)], noms[rng.IntN(10)], rng.IntN(1e6)),
					Email: fmt.Sprintf("%016x@example.com", rng.Uint64()),
					Notes: "Client de prova, amb un text que ocupa una mica de lloc",
				}
			}
			if err := s.Clients.Insert(cs...); err != nil {
				return err
			}
			var fs []*vFactura
			for _, c := range cs {
				for range 10 {
					fs = append(fs, &vFactura{Client: c.ID, Data: day0.Add(time.Duration(rng.IntN(5*365*24)) * time.Hour), Total: rng.Float64() * 1000})
				}
			}
			if err := s.Factures.Insert(fs...); err != nil {
				return err
			}
			var ls []*vLinia
			for _, f := range fs {
				for l := range int64(4) {
					ls = append(ls, &vLinia{f.Num, l + 1, fmt.Sprintf("producte %d", rng.IntN(5000)), rng.Float64() * 100})
				}
			}
			return s.Linies.Insert(ls...)
		})
	}
	const batch = 200 // clients per transacció
	for i := range 10 {
		step(fmt.Sprintf("omplir, part %d de 10 (registres)", i+1), n/10*51, func() error {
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
	step("obrir", 1, func() (err error) {
		if db, err = Open(path, opts); err == nil {
			s, err = OpenAll[vDB](db)
		}
		return err
	})
	step("Get a l'atzar", 20000, func() error {
		for range 20000 {
			if _, err := s.Clients.Get(id()); err != nil {
				return err
			}
		}
		return nil
	})
	step("factures d'un client", 5000, func() error {
		for range 5000 {
			if fs, err := s.Factures.By("client").Eq(id()).Slice(); err != nil || len(fs) != 10 {
				return fmt.Errorf("%d factures: %w", len(fs), err)
			}
		}
		return nil
	})
	step("primers 20 per prefix de nom", 2000, func() error {
		for range 2000 {
			if _, err := s.Clients.By("nom").Prefix(noms[rng.IntN(10)][:3]).Limit(20).Slice(); err != nil {
				return err
			}
		}
		return nil
	})
	step("recórrer totes les línies", n/10*400, func() error {
		var err error
		got := 0
		for _, err = range s.Linies.All() {
			if err != nil {
				return err
			}
			got++
		}
		if got != n/10*400 {
			return fmt.Errorf("%d línies", got)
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
				c.Notes = "canviat"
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
	small("canviar un client (commit)")
	step("esborrar un client, en cascada", 100, func() error {
		for range 100 {
			if err := s.Clients.Delete(id()); err != nil && !errors.Is(err, ErrNotFound) {
				return err
			}
		}
		return nil
	})
	step("esborrar el 10% de cop (clients)", n/10, func() error {
		_, err := s.Clients.By("").To(total / 10).Delete()
		return err
	})
	small("canviar un client, amb lliures")
	step("esborrar un 40% per trossos", n/10*4, func() error {
		for lo := total / 10; lo < total/2; lo += batch {
			if _, err := s.Clients.By("").From(lo + 1).To(min(lo+batch, total/2)).Delete(); err != nil {
				return err
			}
		}
		return nil
	})
	small("canviar un client, amb més lliures")
	step("tornar a omplir un 10% (registres)", n/10*51, func() error {
		for left := n / 10; left > 0; left -= batch {
			if err := add(min(batch, left)); err != nil {
				return err
			}
		}
		return nil
	})
	step("índex nou a les línies", 1, func() error {
		_, err := OpenStore[vLiniaIx](db, "linies")
		return err
	})
	step("índex nou, valors a l'atzar", 1, func() error {
		_, err := OpenStore[vLiniaIx2](db, "linies")
		return err
	})
	step("Check", 1, db.Check)
	step("CopyTo", 1, func() error {
		cp := path + ".copia"
		if err := db.CopyTo(cp); err != nil {
			return err
		}
		fi, err := os.Stat(cp)
		if err == nil {
			t.Logf("la còpia ocupa %.0f MB", float64(fi.Size())/1e6)
		}
		return err
	})
}
