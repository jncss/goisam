package goisam

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jncss/goisam/internal/pager"
	"github.com/jncss/goisam/internal/table"
)

type fzCity struct {
	Name string `goisam:"name,key"`
	Zone *int64 `goisam:"zone,index:desc"`
}

type fzPerson struct {
	ID    int64     `goisam:"id,key,serial"`
	Name  string    `goisam:"name,index:text"`
	City  *string   `goisam:"city,index,ref=cities:cascade"`
	Nick  *string   `goisam:"nick,unique"`
	Tags  []string  `goisam:"tags,json"`
	Photo []byte    `goisam:"photo"`
	Born  time.Time `goisam:"born,index=born_score:1:desc"`
	Score float64   `goisam:"score,index=born_score:2"`
	OK    bool      `goisam:"ok"`
}

// fuzzPageSize is small so that the file has many pages of every kind.
const fuzzPageSize = 512

// fuzzBase makes a small database with every kind of page: two tables with a
// reference, indexes of every kind, values in overflow pages, records of two
// versions of the schema and a free list.
func fuzzBase(t testing.TB) []byte {
	path := filepath.Join(t.TempDir(), "base.db")
	db, err := Open(path, &Options{PageSize: fuzzPageSize, NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	type oldPerson struct {
		ID   int64  `goisam:"id,key,serial"`
		Name string `goisam:"name"`
		Old  int64  `goisam:"old"`
	}
	old, err := OpenStore[oldPerson](db, "people")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if err := old.Insert(&oldPerson{Name: "old " + string(rune('a'+i)), Old: int64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	cities, err := OpenStore[fzCity](db, "cities")
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"Girona", "Vic", "Àger", "Lleida"} {
		z := int64(i % 2)
		if err := cities.Insert(&fzCity{Name: name, Zone: &z}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Update(func(tx *Tx) error {
		t, err := tx.Table("people")
		if err != nil {
			return err
		}
		return t.Update(int64(1), "Old one", int64(0)) // a record of the first version
	}); err != nil {
		t.Fatal(err)
	}
	people, err := OpenStore[fzPerson](db, "people")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 40 {
		p := fzPerson{Name: "Person " + string(rune('A'+i%26)), City: &[]string{"Girona", "Vic", "Àger"}[i%3],
			Tags: []string{"x", strings.Repeat("y", i)}, Born: time.Unix(int64(i)*86400, 0),
			Score: float64(i) / 3, OK: i%2 == 0}
		if i%4 == 0 {
			p.Photo = []byte(strings.Repeat("photo", 200+i)) // in overflow pages
		}
		if i%3 == 0 {
			n := "nick" + string(rune('a'+i))
			p.Nick = &n
		}
		if err := people.Insert(&p); err != nil {
			t.Fatal(err)
		}
	}
	// Some free pages, in the free list.
	if _, err := people.Where(func(p *fzPerson) bool { return p.ID%5 == 0 }).Delete(); err != nil {
		t.Fatal(err)
	}
	if err := cities.Delete("Lleida"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// FuzzFile changes a page of a valid file, with a correct checksum, and reads
// and modifies the database. Whatever the page says, goisam must give an error
// and never panic, hang or use up the memory. Without the checksum, almost any
// change would be caught before the page is looked at.
//
//	go test -run xxx -fuzz FuzzFile -fuzztime 5m
func FuzzFile(f *testing.F) {
	base := fuzzBase(f)
	for i := range len(base) / fuzzPageSize {
		f.Add(uint32(i), base[i*fuzzPageSize:(i+1)*fuzzPageSize])
	}
	f.Fuzz(func(t *testing.T, page uint32, data []byte) {
		file := append([]byte(nil), base...)
		id := int(page) % (len(file) / fuzzPageSize)
		p := file[id*fuzzPageSize : (id+1)*fuzzPageSize]
		copy(p, data)
		fixChecksum(pager.PageID(id), p)
		path := filepath.Join(t.TempDir(), "data.db")
		if err := os.WriteFile(path, file, 0o600); err != nil {
			t.Fatal(err)
		}
		hang := time.AfterFunc(20*time.Second, func() { panic(fmt.Sprintf("page %d: it does not finish", id)) })
		defer hang.Stop()
		exercise(t, path)
	})
}

// fixChecksum writes the checksum of a page as the pager does.
func fixChecksum(id pager.PageID, p []byte) {
	le := binary.LittleEndian
	crc := crc32.MakeTable(crc32.Castagnoli)
	if id < pager.MetaPages {
		le.PutUint32(p[72:], crc32.Checksum(p[:72], crc))
		if len(p) >= 144 {
			le.PutUint32(p[140:], crc32.Checksum(p[76:140], crc)) // the features, from version 4 on
		}
		return
	}
	var b [8]byte
	le.PutUint64(b[:], uint64(id))
	le.PutUint32(p, crc32.Update(crc32.Checksum(b[:], crc), crc, p[pager.PageHeader:]))
}

// exercise does with a file all that a program could do, and ignores the
// errors: only panics and hangs matter.
func exercise(t *testing.T, path string) {
	salvage(t, path)
	db, err := Open(path, &Options{MustExist: true, NoSync: true, CachePages: 16})
	if err != nil {
		return
	}
	defer db.Close()
	_ = db.Check()
	_ = db.View(func(tx *Tx) error {
		names, _ := tx.Tables()
		for _, name := range names {
			tb, err := tx.Table(name)
			if err != nil {
				continue
			}
			d, err := tb.Def()
			if err != nil {
				continue
			}
			indexes := []string{""}
			for _, ix := range d.Indexes {
				indexes = append(indexes, ix.Name)
			}
			for _, ix := range indexes {
				c, err := tb.Cursor(ix)
				if err != nil {
					continue
				}
				n := 0
				for ok := c.First(); ok && n < 1000; ok = c.Next() {
					k, _ := c.Key()
					_, _ = c.Row()
					if k != nil {
						c.Matches(k...)
						_, _ = c.Compare(k...)
					}
					n++
				}
				for ok := c.Last(); ok && n < 2000; ok = c.Prev() {
					n++
				}
				c.Seek(int64(3))
				c.SeekLT("Vic")
				c.Seek(Prefix("Pe"))
			}
			for _, k := range [][]any{{int64(1)}, {int64(7)}, {"Vic"}} {
				_, _ = tb.Get(k...)
			}
		}
		return nil
	})
	people, err := OpenStore[fzPerson](db, "people")
	if err != nil {
		return
	}
	cities, err := OpenStore[fzCity](db, "cities")
	if err != nil {
		return
	}
	for range people.All() {
	}
	for _, ix := range []string{"name", "born_score", "nick", "city"} {
		_, _ = people.By(ix).Limit(100).Slice()
		for range people.By(ix).Keys() {
		}
	}
	_, _ = people.By("name").Prefix("per").Count()
	_, _ = cities.By("zone").Eq(int64(1)).Slice()
	for range JoinMany(cities.By(""), people, "city") {
	}
	_, _ = people.Get(int64(7))
	_, _ = people.Exists(int64(8))

	// Writing over damaged pages must fail cleanly too.
	_ = people.Insert(&fzPerson{Name: "New", City: ptr("Vic"), Photo: make([]byte, 3000)})
	_ = people.Modify(func(p *fzPerson) { p.Score++ }, int64(2))
	_ = people.Delete(int64(3))
	_, _ = people.By("born_score").Limit(5).Update(func(p *fzPerson) { p.OK = !p.OK })
	_ = cities.Delete("Àger")
	_ = db.CopyTo(filepath.Join(filepath.Dir(path), "copy.db"))
	_ = people.Clear()
	_ = db.Check()
}

// TestFuzzBase checks that the file of FuzzFile is correct and has what it
// promises, so that the fuzzing starts from every kind of page.
func TestFuzzBase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	if err := os.WriteFile(path, fuzzBase(t), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path, &Options{MustExist: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Check(); err != nil {
		t.Fatal(err)
	}
	if st := db.Stats(); st.FreelistPages == 0 || st.FreePages+st.PendingPages == 0 {
		t.Fatalf("no free list: %+v", st)
	}
	people, err := OpenStore[fzPerson](db, "people")
	if err != nil {
		t.Fatal(err)
	}
	n, err := people.By("").Count()
	if err != nil || n != 36 {
		t.Fatal(n, err)
	}
	old, err := people.Get(int64(1))
	if err != nil || old.Name != "Old one" || old.City != nil {
		t.Fatal(old, err)
	}
	p, err := people.Get(int64(14))
	if err != nil || len(p.Photo) < fuzzPageSize {
		t.Fatal(len(p.Photo), err)
	}
}

// salvage saves what it can of a file, as goisam recover does. If it finishes,
// the new file must be correct.
func salvage(t *testing.T, path string) {
	src, err := pager.OpenSalvage(path)
	if err != nil {
		return
	}
	defer src.Close()
	to := path + ".saved"
	dst, err := pager.Create(to, &pager.Options{PageSize: src.States()[0].PageSize(), NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = table.Salvage(src, dst)
	dst.Close()
	if err != nil {
		t.Fatalf("a damaged page must not stop it: %v", err)
	}
	db, err := Open(to, &Options{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Check(); err != nil {
		t.Fatal(err)
	}
}
