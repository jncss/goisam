// Compare measures goisam next to other embedded databases, doing the same
// with all of them. It is a module of its own, so that goisam still has no
// dependencies.
//
//	go run . -dir $HOME
//
// All of them wait for the disk at each commit. The rest of the options are the
// default ones of each, except that SQLite uses its WAL, which is what it
// recommends for programs like this and makes it faster.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Invoice is the record of the comparison. There is an index on Client.
type Invoice struct {
	ID     int64     `goisam:"id,key"`
	Client int64     `goisam:"client,index"`
	Date   time.Time `goisam:"date"`
	Total  int64     `goisam:"total"`
	Notes  string    `goisam:"notes"`
}

// engine is a database with the invoices.
type engine interface {
	Insert([]Invoice) error                // all of them in one commit
	Get(id int64) (Invoice, error)         // by primary key
	ByClient(client int64) (int64, error)  // adds up Total, with the index
	Scan() (n int, total int64, err error) // reads all the records
	AddTotal(id, n int64) error            // reads, modifies and saves
	Close() error
}

var engines = []struct {
	name string
	open func(path string) (engine, error)
}{
	{"goisam", openGoisam},
	{"bbolt", openBolt},
	{"SQLite (C)", func(path string) (engine, error) { return openSQLite("sqlite3", path) }},
	{"SQLite (Go)", func(path string) (engine, error) { return openSQLite("sqlite", path) }},
}

const perClient = 10

func invoice(i, n int) Invoice {
	clients := max(n/perClient, 1)
	return Invoice{
		ID: int64(i + 1),
		// Scattered, as they would come in real life.
		Client: int64(i%clients*7919%clients) + 1,
		Date:   time.UnixMicro(1_700_000_000_000_000 + int64(i)*1_000_000).UTC(),
		Total:  int64(i*37%100_000) + 1,
		Notes:  fmt.Sprintf("Order %d, delivered to the door", i),
	}
}

func invoices(n int) []Invoice {
	out := make([]Invoice, n)
	for i := range out {
		out[i] = invoice(i, n)
	}
	return out
}

type result struct {
	op   string
	unit string // "" = operations per second
	vals []float64
}

func main() {
	dir := flag.String("dir", "", "folder for the files, on the disk to measure (mandatory)")
	records := flag.Int("n", 200_000, "records")
	rounds := flag.Int("rounds", 3, "rounds; the median counts")
	flag.Parse()
	if *dir == "" || *records < 10*perClient || *rounds < 1 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(*dir, *records, *rounds); err != nil {
		log.Fatal(err)
	}
}

func run(dir string, n, rounds int) error {
	dir, err := os.MkdirTemp(dir, "goisam-compare")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	var ops []string
	units := map[string]string{}
	all := map[string]map[string][]float64{} // operation -> engine -> rounds
	for round := range rounds {
		// Each round starts with another engine, so that none always has the
		// same neighbor.
		for k := range engines {
			e := engines[(k+round)%len(engines)]
			log.Printf("round %d, %s", round+1, e.name)
			err := measure(e.open, filepath.Join(dir, fmt.Sprintf("%d-%d", round, k)), n, func(op, unit string, v float64) {
				if all[op] == nil {
					ops = append(ops, op)
					all[op], units[op] = map[string][]float64{}, unit
				}
				all[op][e.name] = append(all[op][e.name], v)
			})
			if err != nil {
				return fmt.Errorf("%s: %w", e.name, err)
			}
		}
	}

	fmt.Print("| Operation |")
	for _, e := range engines {
		fmt.Printf(" %s |", e.name)
	}
	fmt.Println("\n|---|" + string(slices.Repeat([]byte("---:|"), len(engines))))
	for _, op := range ops {
		fmt.Printf("| %s |", op)
		for _, e := range engines {
			v := all[op][e.name]
			slices.Sort(v)
			fmt.Printf(" %s%s |", number(v[len(v)/2]), units[op])
		}
		fmt.Println()
	}
	return nil
}

// number rounds to two significant figures, which is as much as can be trusted.
func number(v float64) string {
	scale := 1.0
	for v/scale >= 100 {
		scale *= 10
	}
	i := int64(v/scale+0.5) * int64(scale)
	s := fmt.Sprint(i)
	for p := len(s) - 3; p > 0; p -= 3 {
		s = s[:p] + "," + s[p:]
	}
	return s
}

func measure(open func(string) (engine, error), dir string, n int, report func(op, unit string, v float64)) (err error) {
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	start := func(name string) engine {
		var e engine
		if err == nil {
			e, err = open(filepath.Join(dir, name))
		}
		return e
	}
	// time runs f count times and reports how many records go per second.
	timed := func(op string, count, records int, f func(i int) error) {
		if err != nil {
			return
		}
		t := time.Now()
		for i := range count {
			if err = f(i); err != nil {
				err = fmt.Errorf("%s: %w", op, err)
				return
			}
		}
		report(op, "", float64(count*records)/time.Since(t).Seconds())
	}
	rng := rand.New(rand.NewPCG(1, 2))
	data := invoices(n)

	// With a file of its own, to write at the end of it.
	e := start("small")
	if err != nil {
		return err
	}
	timed("Insert, 1 per commit", 300, 1, func(i int) error { return e.Insert(data[i : i+1]) })
	hundreds := min(200, n/100-3)
	timed("Insert, 100 per commit", hundreds, 100, func(i int) error { return e.Insert(data[300+100*i:][:100]) })
	// Where several commits waiting for the disk at once can share it.
	const writers, each = 8, 40
	if rest := data[300+100*max(hundreds, 0):]; len(rest) >= writers*each {
		timed("Insert, 1 per commit, 8 goroutines", 1, writers*each, func(int) error {
			return parallel(writers, func(w int) error {
				for i := range each {
					if err := e.Insert(rest[w*each+i:][:1]); err != nil {
						return err
					}
				}
				return nil
			})
		})
	}
	if err = errors.Join(err, e.Close()); err != nil {
		return err
	}

	if e = start("data"); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, e.Close()) }()
	// bbolt gets very slow with much larger transactions, and says so in its
	// documentation; the others do not.
	const batch = 10_000
	timed("Insert, 10,000 per commit", 1, n, func(int) error {
		for l := range slices.Chunk(data, batch) {
			if err := e.Insert(l); err != nil {
				return err
			}
		}
		return nil
	})
	get := func(rng *rand.Rand) error {
		i := rng.IntN(n)
		got, err := e.Get(int64(i + 1))
		if err == nil && got != data[i] {
			err = fmt.Errorf("wrong record: %+v, want %+v", got, data[i])
		}
		return err
	}
	timed("Get by key, at random", 100_000, 1, func(int) error { return get(rng) })
	const readers = 8
	timed("The same, 8 goroutines", 1, readers*50_000, func(int) error {
		return parallel(readers, func(r int) error {
			rng := rand.New(rand.NewPCG(uint64(r), 3))
			for range 50_000 {
				if err := get(rng); err != nil {
					return err
				}
			}
			return nil
		})
	})

	totals := map[int64]int64{}
	var total int64
	for _, inv := range data {
		totals[inv.Client] += inv.Total
		total += inv.Total
	}
	timed("The 10 of a client, with the index", 20_000, 1, func(int) error {
		c := rng.Int64N(int64(len(totals))) + 1
		got, err := e.ByClient(c)
		if err == nil && got != totals[c] {
			err = fmt.Errorf("client %d: %d, want %d", c, got, totals[c])
		}
		return err
	})
	timed("Read all the records", 3, n, func(int) error {
		count, got, err := e.Scan()
		if err == nil && (count != n || got != total) {
			err = fmt.Errorf("%d records with %d, want %d with %d", count, got, n, total)
		}
		return err
	})
	timed("Modify one, with its commit", 300, 1, func(i int) error {
		id := rng.Int64N(int64(n)) + 1
		if err := e.AddTotal(id, 5); err != nil || i > 0 {
			return err
		}
		got, err := e.Get(id)
		if err == nil && got.Total != data[id-1].Total+5 {
			err = fmt.Errorf("the change was not saved: %d", got.Total)
		}
		return err
	})
	if err != nil {
		return err
	}
	var size int64
	files, err := filepath.Glob(filepath.Join(dir, "data*"))
	if err != nil {
		return err
	}
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			return err
		}
		size += st.Size()
	}
	report("Size of the file", " MB", float64(size)/1e6)
	return nil
}

// parallel runs f in n goroutines, with numbers from 0 to n-1, and waits for all.
func parallel(n int, f func(i int) error) error {
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = f(i)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}
