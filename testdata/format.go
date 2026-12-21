// This program made the v0.9.0.* files of this folder, with the published
// version 0.9.0. They must never be made again with a later one: they are here
// to check that what an old goisam wrote can always be read. For another version
// of the format, make new files with other names, next to these.
//
//	mkdir /tmp/format && cp testdata/format.go /tmp/format/main.go && cd /tmp/format
//	go mod init format && go get github.com/jncss/goisam@v0.9.0
//	go run . v0.9.0.goisam
//	go run github.com/jncss/goisam/cmd/goisam@v0.9.0 dump v0.9.0.goisam > v0.9.0.json
package main

import (
	"math"
	"os"
	"strings"
	"time"

	"github.com/jncss/goisam"
)

type City struct {
	Name string `goisam:"name,key"`
	Zone *int64 `goisam:"zone,index:desc"`
}

// OldPerson is the first version of the table people.
type OldPerson struct {
	ID   int64  `goisam:"id,key,serial"`
	Name string `goisam:"name"`
	Gone int64  `goisam:"gone"`
}

type Person struct {
	ID    int64             `goisam:"id,key,serial"`
	Name  string            `goisam:"name,index:text"`
	City  *string           `goisam:"city,index,ref=cities"`
	Nick  *string           `goisam:"nick,unique"`
	Extra map[string]string `goisam:"extra,json"`
	Photo []byte            `goisam:"photo"`
	Born  time.Time         `goisam:"born,index=born_score:1:desc"`
	Score float64           `goisam:"score,index=born_score:2"`
	OK    bool              `goisam:"ok"`
}

// Key has a primary key with every kind of field, in both directions.
type Key struct {
	I int64   `goisam:"i,key:1"`
	U uint64  `goisam:"u,key:2:desc"`
	F float64 `goisam:"f,key:3"`
	S string  `goisam:"s,key:4:desc"`
	B []byte  `goisam:"b,key:5"`
	T bool    `goisam:"t,key:6:desc"`
	P int64   `goisam:"p,index,ref=people:cascade"`
}

func check(err error) {
	if err != nil {
		panic(err)
	}
}

func open[T any](db *goisam.DB, name string) *goisam.Store[T] {
	s, err := goisam.OpenStore[T](db, name)
	check(err)
	return s
}

func main() {
	path := os.Args[1]
	db, err := goisam.Open(path, &goisam.Options{PageSize: 512})
	check(err)
	old := open[OldPerson](db, "people")
	for _, name := range []string{"Old", "Older", "Oldest"} {
		check(old.Insert(&OldPerson{Name: name, Gone: 7}))
	}
	cities := open[City](db, "cities")
	one, two := int64(1), int64(-2)
	check(cities.Insert(&City{"Girona", &one}, &City{"Vic", &two}, &City{"Àger", nil}))
	people := open[Person](db, "people")
	check(db.Update(func(tx *goisam.Tx) error {
		t, err := tx.Table("people")
		if err != nil {
			return err
		}
		return t.DropField("gone")
	}))
	names := []string{"Àngel", "angela", "Çelik", "Núria", "NURIA", "Straße", "Ωmega", "日本", "", "l·l"}
	for i := range 60 {
		p := Person{Name: names[i%len(names)], Score: float64(i-30) / 4, OK: i%2 == 0,
			Born: time.Date(1950+i, 1, 1, 0, 0, i, 1000*i, time.UTC)}
		if i%3 != 0 {
			p.City = &[]string{"Girona", "Vic", "Àger"}[i/3%3]
			p.Extra = map[string]string{"n": strings.Repeat("x", i)}
		}
		if i%5 == 0 {
			nick := "nick\x00" + string(rune('a'+i))
			p.Nick = &nick
			p.Photo = []byte(strings.Repeat("\x00photo\xff", 50+20*i)) // in overflow pages
		}
		check(people.Insert(&p))
	}
	keys := open[Key](db, "keys")
	for i, v := range []int64{math.MinInt64, -1, 0, 1, math.MaxInt64} {
		for j, f := range []float64{math.Inf(-1), -1.5, 0, 1e-300, math.Inf(1), math.NaN()} {
			check(keys.Insert(&Key{I: v, U: math.MaxUint64 - uint64(j%2), F: f, S: []string{"a", "a\x00", "b"}[j%3],
				B: []byte{0, 255, byte(i)}[:j%4], T: j%2 == 0, P: int64(10 + i)}))
		}
	}
	// So that there are free pages, in the free list.
	_, err = people.Where(func(p *Person) bool { return p.ID > 50 && p.ID%2 == 0 }).Delete()
	check(err)
	check(db.Check())

	backup, err := db.Backup(".", nil)
	check(err)
	check(os.Rename(backup, path+".gz"))
	check(db.Close())
}
