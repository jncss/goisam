package goisam

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"testing"
	"time"
)

// These benchmarks call fsync. The files go to the temporary directory, which
// is often memory: to measure a real disk, point TMPDIR to it.
//
//	TMPDIR=$HOME go test -run xxx -bench Disk .

type benchClient struct {
	ID   int64  `goisam:"id,key,serial"`
	Name string `goisam:"name"`
	City string `goisam:"city,index"`
	Age  int    `goisam:"age"`
}

func benchStore(b *testing.B, n int, opts *Options) *Store[benchClient] {
	db, err := Open(filepath.Join(b.TempDir(), "bench.db"), opts)
	must(b, err)
	b.Cleanup(func() { db.Close() })
	s := store[benchClient](b, db, "clients")
	must(b, s.Insert(benchClients(n)...))
	return s
}

func benchClients(n int) []*benchClient {
	recs := make([]*benchClient, n)
	for i := range recs {
		recs[i] = &benchClient{Name: fmt.Sprintf("Client %d", i), City: fmt.Sprintf("City %d", i%500), Age: i % 90}
	}
	return recs
}

func BenchmarkDiskInsert(b *testing.B) {
	for _, n := range []int{1, 100, 10000} {
		b.Run(fmt.Sprintf("%d_per_commit", n), func(b *testing.B) {
			s := benchStore(b, 0, nil)
			b.ResetTimer()
			for range b.N {
				must(b, s.Insert(benchClients(n)...))
			}
			b.ReportMetric(float64(b.N*n)/b.Elapsed().Seconds(), "rec/s")
		})
	}
}

func BenchmarkDiskSyncEvery(b *testing.B) {
	s := benchStore(b, 0, &Options{SyncEvery: 100 * time.Millisecond})
	b.ResetTimer()
	for range b.N {
		must(b, s.Insert(benchClients(1)...))
	}
	must(b, s.db.Sync())
	b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "rec/s")
}

func BenchmarkDiskGet(b *testing.B) {
	s := benchStore(b, 200000, nil)
	b.ResetTimer()
	for range b.N {
		_, err := s.Get(1 + rand.Intn(200000))
		must(b, err)
	}
}

func BenchmarkDiskScan(b *testing.B) {
	s := benchStore(b, 200000, nil)
	b.ResetTimer()
	for range b.N {
		for _, err := range s.All() {
			must(b, err)
		}
	}
	b.ReportMetric(float64(b.N)*200000/b.Elapsed().Seconds(), "rec/s")
}

// Ten records that are in different pages.
func BenchmarkDiskIndex(b *testing.B) {
	s := benchStore(b, 200000, nil)
	find := func() error {
		l, err := s.By("city").Eq(fmt.Sprintf("City %d", rand.Intn(500))).Limit(10).Slice()
		if err == nil && len(l) != 10 {
			err = fmt.Errorf("there are %d", len(l))
		}
		return err
	}
	b.Run("1_goroutine", func(b *testing.B) {
		for range b.N {
			must(b, find())
		}
	})
	b.Run("parallel", func(b *testing.B) {
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				if err := find(); err != nil {
					b.Error(err)
					return
				}
			}
		})
	})
}
