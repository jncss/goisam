package goisam

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"testing"
)

// Aquests benchmarks fan fsync. Els fitxers van al directori temporal, que
// sovint és memòria: per mesurar un disc de debò cal apuntar-hi TMPDIR.
//
//	TMPDIR=$HOME go test -run xxx -bench Disc .

type benchClient struct {
	ID     int64  `goisam:"id,key,serial"`
	Nom    string `goisam:"nom"`
	Ciutat string `goisam:"ciutat,index"`
	Edat   int    `goisam:"edat"`
}

func benchStore(b *testing.B, n int) *Store[benchClient] {
	db, err := Open(filepath.Join(b.TempDir(), "bench.db"), nil)
	must(b, err)
	b.Cleanup(func() { db.Close() })
	s := store[benchClient](b, db, "clients")
	must(b, s.Insert(benchClients(n)...))
	return s
}

func benchClients(n int) []*benchClient {
	recs := make([]*benchClient, n)
	for i := range recs {
		recs[i] = &benchClient{Nom: fmt.Sprintf("Client %d", i), Ciutat: fmt.Sprintf("Ciutat %d", i%500), Edat: i % 90}
	}
	return recs
}

func BenchmarkDiscInsert(b *testing.B) {
	for _, n := range []int{1, 100, 10000} {
		b.Run(fmt.Sprintf("%d_per_commit", n), func(b *testing.B) {
			s := benchStore(b, 0)
			b.ResetTimer()
			for range b.N {
				must(b, s.Insert(benchClients(n)...))
			}
			b.ReportMetric(float64(b.N*n)/b.Elapsed().Seconds(), "reg/s")
		})
	}
}

func BenchmarkDiscGet(b *testing.B) {
	s := benchStore(b, 200000)
	b.ResetTimer()
	for range b.N {
		_, err := s.Get(1 + rand.Intn(200000))
		must(b, err)
	}
}

func BenchmarkDiscScan(b *testing.B) {
	s := benchStore(b, 200000)
	b.ResetTimer()
	for range b.N {
		for _, err := range s.All() {
			must(b, err)
		}
	}
	b.ReportMetric(float64(b.N)*200000/b.Elapsed().Seconds(), "reg/s")
}
