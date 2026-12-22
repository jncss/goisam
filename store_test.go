package goisam

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func emptyDB(t testing.TB) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "t.db"), &Options{NoSync: true})
	must(t, err)
	t.Cleanup(func() {
		if err := db.Check(); err != nil {
			t.Error(err)
		}
		db.Close()
	})
	return db
}

func store[T any](t testing.TB, db *DB, name string) *Store[T] {
	t.Helper()
	s, err := OpenStore[T](db, name)
	must(t, err)
	return s
}

func ptr[T any](v T) *T { return &v }

type client struct {
	ID     int64   `goisam:"id,key,serial"`
	Name   string  `goisam:"name,index=city_name:2"`
	City   string  `goisam:"city,index=city_name:1"`
	TaxID  *string `goisam:"taxid,unique"`
	Age    int     `goisam:"age,index:desc"`
	hidden int
}

func clientStore(t testing.TB) *Store[client] {
	s := store[client](t, emptyDB(t), "clients")
	must(t, s.Insert(
		&client{Name: "Carla", City: "Girona", Age: 30, TaxID: ptr("C")},
		&client{Name: "Bernat", City: "Reus", Age: 50},
		&client{Name: "Anna", City: "Girona", Age: 40},
		&client{Name: "David", City: "Vic", Age: 30},
	))
	return s
}

func TestStoreCRUD(t *testing.T) {
	s := clientStore(t)
	c := client{Name: "Emma", City: "Vic", TaxID: ptr("E"), hidden: 7}
	must(t, s.Insert(&c))
	if c.ID != 5 || c.hidden != 7 {
		t.Fatalf("%+v", c)
	}
	got, err := s.Get(5)
	if c.hidden = 0; err != nil || !reflect.DeepEqual(got, c) {
		t.Fatalf("%+v, %v", got, err)
	}
	got.Age = 33
	must(t, s.Update(&got))
	if again, _ := s.Get(int8(5)); again.Age != 33 {
		t.Fatalf("%+v", again)
	}
	wantErr(t, s.Update(&client{ID: 99}), ErrNotFound)
	wantErr(t, s.Update(&client{}), ErrNotFound)
	must(t, s.Upsert(&client{ID: 5, Name: "Emma2"}, &client{ID: 50, Name: "new"}))
	f := client{Name: "Ferran"}
	must(t, s.Upsert(&f))
	if f.ID != 51 {
		t.Fatalf("%+v", f)
	}
	must(t, s.Delete(5))
	wantErr(t, s.Delete(5), ErrNotFound)
	_, err = s.Get(5)
	wantErr(t, err, ErrNotFound)
	_, err = s.Get("five")
	wantErr(t, err, ErrKeyType)
	_, err = s.Get(struct{}{})
	wantErr(t, err, ErrKeyType)
	_, err = s.Get()
	wantErr(t, err, ErrBadRow)
	wantErr(t, s.Insert(nil), ErrBadRow)
}

func TestStoreInsertIsAllOrNothing(t *testing.T) {
	s := clientStore(t)
	a, b := client{Name: "X"}, client{Name: "Y", TaxID: ptr("C")}
	wantErr(t, s.Insert(&a, &b), ErrDuplicate)
	if n, err := s.By("").Count(); n != 4 || err != nil || a.ID != 0 || b.ID != 0 {
		t.Fatal(n, err, a.ID, b.ID)
	}
	b.TaxID = nil
	must(t, s.Insert(&a, &b))
	if a.ID != 5 || b.ID != 6 {
		t.Fatal(a.ID, b.ID)
	}
}

func names(t testing.TB, q Query[client]) string {
	t.Helper()
	cs, err := q.Slice()
	must(t, err)
	n, err := q.Count()
	must(t, err)
	if n != len(cs) {
		t.Fatalf("Count %d, Slice %d", n, len(cs))
	}
	var out []string
	for _, c := range cs {
		out = append(out, c.Name[:1])
	}
	return strings.Join(out, "")
}

func TestStoreQueries(t *testing.T) {
	s := clientStore(t)
	city, age, id := s.By("city_name"), s.By("age"), s.By("")
	for i, tc := range []struct {
		q    Query[client]
		want string
	}{
		{id, "CBAD"},
		{id.Reverse(), "DABC"},
		{id.Reverse().Reverse(), "CBAD"},
		{id.After(1).Before(4), "BA"},
		{id.From(2).To(3).Reverse(), "AB"},
		{id.Limit(2), "CB"},
		{id.Limit(0), ""},
		{id.Reverse().Limit(1), "D"},
		{city, "ACBD"},
		{city.Eq("Girona"), "AC"},
		{city.Eq("Girona").Reverse(), "CA"},
		{city.Eq("Girona", "Carla"), "C"},
		{city.After("Girona"), "BD"},
		{city.After("Girona").Reverse(), "DB"},
		{city.Before("Reus"), "AC"},
		{city.Before("Reus").Reverse(), "CA"},
		{city.From("H").To("S"), "B"},
		{city.Eq("Lleida"), ""},
		{age, "BACD"}, // descending
		{age.From(40), "ACD"},
		{age.From(45).To(30), "ACD"},
		{age.After(40.0 - 10), ""},
	} {
		if i == 21 { // a float is not valid for an integer field
			_, err := tc.q.Slice()
			wantErr(t, err, ErrKeyType)
			_, err = tc.q.Count()
			wantErr(t, err, ErrKeyType)
			continue
		}
		if got := names(t, tc.q); got != tc.want {
			t.Errorf("case %d: %q, expected %q", i, got, tc.want)
		}
	}
	if c, err := s.By("taxid").Eq("C").First(); err != nil || c.Name != "Carla" {
		t.Fatal(c, err)
	}
	if got := names(t, s.By("taxid").Eq(nil)); got != "BAD" {
		t.Fatal(got)
	}
	_, err := s.By("taxid").Eq("Z").First()
	wantErr(t, err, ErrNotFound)
	_, err = s.By("nothing").First()
	wantErr(t, err, ErrNoIndex)
	_, err = id.To("x").Slice()
	wantErr(t, err, ErrKeyType)
}

func TestStoreModifyInsideLoop(t *testing.T) {
	s := clientStore(t)
	loop := func(s *Store[client]) {
		for c, err := range s.All() {
			must(t, err)
			c.Age++
			must(t, s.Update(&c))
		}
	}
	loop(s)
	must(t, s.db.Update(func(tx *Tx) error { loop(s.With(tx)); return nil }))
	for range s.All() {
		break
	}
	if c, _ := s.Get(1); c.Age != 32 {
		t.Fatal(c)
	}
}

func TestStoreWith(t *testing.T) {
	s := clientStore(t)
	boom := errors.New("boom")
	wantErr(t, s.db.Update(func(tx *Tx) error {
		s := s.With(tx)
		must(t, s.Delete(1))
		must(t, s.Insert(&client{Name: "Z"}))
		if n, _ := s.By("").Count(); n != 4 {
			t.Fatal(n)
		}
		_, err := s.Get(1)
		wantErr(t, err, ErrNotFound)
		return boom
	}), boom)
	if _, err := s.Get(1); err != nil {
		t.Fatal(err)
	}
	wantErr(t, s.db.View(func(tx *Tx) error { return s.With(tx).Delete(1) }), ErrReadOnly)
}

type state string

type base struct {
	Created time.Time
}

type address struct {
	Street string
	Num    int
}

type everything struct {
	base
	K1  uint16 `goisam:",key:2"`
	K2  state  `goisam:",key:1:desc"`
	I   int
	I8  int8
	U   uint64
	F32 float32
	F64 float64
	S   string
	B   bool
	Y   []byte
	D   time.Duration
	PI  *int32
	PT  *time.Time
	PY  *[]byte
	PB  *bool
	J   []address         `goisam:"addresses,json"`
	M   map[string]int    `goisam:",json"`
	Any any               `goisam:",json"`
	Out map[string]string `goisam:"-"`
}

func TestStoreAllTypesRoundTrip(t *testing.T) {
	s := store[everything](t, emptyDB(t), "everything")
	rng := rand.New(rand.NewSource(1))
	randTime := func() time.Time { return time.UnixMicro(rng.Int63n(1 << 52)).UTC() }
	var want []everything
	for i := range 200 {
		v := everything{
			base: base{randTime()}, K1: uint16(i), K2: state(fmt.Sprint(rng.Intn(3))),
			I: -rng.Int(), I8: int8(rng.Intn(256)), U: rng.Uint64(), F32: rng.Float32(), F64: rng.NormFloat64(),
			S: fmt.Sprint(rng.Int()), B: rng.Intn(2) == 0, Y: []byte{byte(i)}, D: time.Duration(i) * time.Hour,
			J: []address{{"Major", i}}, M: map[string]int{"a": i}, Any: "x",
		}
		if i%2 == 0 {
			v.PI, v.PT, v.PY, v.PB = ptr(int32(i)), ptr(randTime()), ptr([]byte("p")), ptr(false)
		}
		want = append(want, v)
		must(t, s.Insert(&v))
	}
	for _, w := range want {
		if got, err := s.Get(w.K2, w.K1); err != nil || !reflect.DeepEqual(got, w) {
			t.Fatalf("%v\n%+v\n%+v", err, got, w)
		}
	}
	slices.SortFunc(want, func(a, b everything) int {
		if c := strings.Compare(string(b.K2), string(a.K2)); c != 0 {
			return c
		}
		return int(a.K1) - int(b.K1)
	})
	if got, err := s.By("").Slice(); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal("wrong order", err)
	}
	// Zero values: only a nil []byte comes back different (empty).
	must(t, s.Insert(&everything{}))
	got, err := s.Get("", 0)
	if !got.Created.IsZero() || got.Y == nil {
		t.Fatalf("%+v", got)
	}
	if got.Y = nil; err != nil || !reflect.DeepEqual(got, everything{}) {
		t.Fatalf("%+v, %v", got, err)
	}
	wantErr(t, s.Insert(&everything{K1: 999, Any: func() {}}), ErrBadRow)
}

func TestStoreKeyArgs(t *testing.T) {
	type r struct {
		U uint64    `goisam:",key"`
		F float64   `goisam:",index"`
		T time.Time `goisam:",index"`
		I int64     `goisam:",index"`
	}
	s := store[r](t, emptyDB(t), "r")
	now := time.Now()
	must(t, s.Insert(&r{7, 2, now, 3}))
	for name, q := range map[string]Query[r]{
		"uint with int":       s.By("").Eq(7),
		"float with int":      s.By("F").Eq(2),
		"float with uint":     s.By("F").Eq(uint(2)),
		"time":                s.By("T").Eq(now),
		"int with uint":       s.By("I").Eq(uint8(3)),
		"pointer":             s.By("I").Eq(ptr(3)),
		"with key at the end": s.By("I").Eq(3, 7),
	} {
		if n, err := q.Count(); n != 1 || err != nil {
			t.Errorf("%s: %d, %v", name, n, err)
		}
	}
	_, err := s.Get(-7)
	wantErr(t, err, ErrKeyType)
	_, err = s.By("I").Eq(uint64(math.MaxUint64)).Count()
	wantErr(t, err, ErrKeyType)
}

func TestBadModels(t *testing.T) {
	db := emptyDB(t)
	open := map[string]func() error{
		"not a struct": func() error { _, err := OpenStore[int](db, "x"); return err },
		"time":         func() error { _, err := OpenStore[time.Time](db, "x"); return err },
		"no key": func() error {
			_, err := OpenStore[struct{ A int }](db, "x")
			return err
		},
		"option": func() error {
			_, err := OpenStore[struct {
				A int `goisam:",kye"`
			}](db, "x")
			return err
		},
		"empty option": func() error {
			_, err := OpenStore[struct {
				A int `goisam:",key,"`
			}](db, "x")
			return err
		},
		"not exported": func() error {
			_, err := OpenStore[struct {
				A int `goisam:",key"`
				b int `goisam:"b"`
			}](db, "x")
			return err
		},
		"repeated": func() error {
			_, err := OpenStore[struct {
				A int `goisam:",key"`
				B int `goisam:"A"`
			}](db, "x")
			return err
		},
		"type": func() error {
			_, err := OpenStore[struct {
				A int `goisam:",key"`
				B []string
			}](db, "x")
			return err
		},
		"string serial": func() error {
			_, err := OpenStore[struct {
				A string `goisam:",key,serial"`
			}](db, "x")
			return err
		},
		"two serials": func() error {
			_, err := OpenStore[struct {
				A int `goisam:",key,serial"`
				B int `goisam:",serial"`
			}](db, "x")
			return err
		},
		"json key": func() error {
			_, err := OpenStore[struct {
				A int `goisam:",key,json"`
			}](db, "x")
			return err
		},
		"index and unique": func() error {
			_, err := OpenStore[struct {
				A int `goisam:",key,index=i"`
				B int `goisam:",unique=i"`
			}](db, "x")
			return err
		},
		"was and still is": func() error {
			_, err := OpenStore[struct {
				A int `goisam:",key"`
				B int `goisam:",was=A"`
			}](db, "x")
			return err
		},
		"was twice": func() error {
			_, err := OpenStore[struct {
				A int `goisam:",key,was=old"`
				B int `goisam:",was=old"`
			}](db, "x")
			return err
		},
		"pointer key": func() error {
			_, err := OpenStore[struct {
				A *int `goisam:",key"`
			}](db, "x")
			return err
		},
	}
	for name, f := range open {
		if err := f(); !errors.Is(err, ErrSchema) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, s := range []string{"", "key=x", "index=", "serial:1", "json:desc", "key:0", "key:1:2", "key:desc:desc", "key:asc", "was", "was="} {
		if _, err := parseOption(s); err == nil {
			t.Errorf("%q should not be valid", s)
		}
	}
}

func TestStoreMigration(t *testing.T) {
	type v1 struct {
		ID   int    `goisam:",key,serial"`
		Name string `goisam:",index"`
		Code string `goisam:",unique"`
		Old  int
	}
	type v2 struct {
		New  string `goisam:",index"`
		ID   int    `goisam:",key,serial"`
		Name string `goisam:",index:desc"` // the index changes
		Code string // it is no longer unique
		Opt  *int
		When time.Time
		Data []byte
		J    []int `goisam:",json"`
	}
	db := emptyDB(t)
	old := store[v1](t, db, "t")
	must(t, old.Insert(&v1{Name: "Anna", Code: "a", Old: 9}, &v1{Name: "Bernat", Code: "b", Old: 8}))

	s := store[v2](t, db, "t")
	want := v2{ID: 1, Name: "Anna", Code: "a", Data: []byte{}}
	got, err := s.Get(1)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v, %v", got, err)
	}
	if r, err := s.By("Name").First(); err != nil || r.Name != "Bernat" {
		t.Fatal(r, err)
	}
	if n, err := s.By("New").Eq("").Count(); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	_, err = s.By("Code").Count()
	wantErr(t, err, ErrNoIndex)

	// "Old" is not in v2, but it is not lost when updating.
	got.Name = "Anna M."
	got.New = "x"
	must(t, s.Update(&got))
	must(t, s.Upsert(&got))
	third := v2{Name: "Carla", Code: "b"}
	must(t, s.Insert(&third))
	if r, err := old.Get(1); err != nil || r != (v1{1, "Anna M.", "a", 9}) {
		t.Fatalf("%+v, %v", r, err)
	}
	if r, err := old.Get(3); err != nil || r != (v1{3, "Carla", "b", 0}) {
		t.Fatalf("%+v, %v", r, err)
	}
	// Opening again with the same struct writes nothing.
	before := db.Stats().TxID
	store[v2](t, db, "t")
	if after := db.Stats().TxID; after != before {
		t.Fatal("there was no need to write")
	}
	// Going back to v1 asks for the unique index, and now there are duplicates:
	// nothing changes.
	_, err = OpenStore[v1](db, "t")
	wantErr(t, err, ErrDuplicate)
	if db.Stats().TxID != before {
		t.Fatal("a failed migration must leave no trace")
	}
	// An index on unknown fields is kept.
	type short struct {
		ID int `goisam:",key,serial"`
	}
	c := store[short](t, db, "t")
	must(t, c.Insert(&short{}))
	if n, err := s.By("New").Count(); n != 4 || err != nil {
		t.Fatal(n, err)
	}

	for name, f := range map[string]func() error{
		"type": func() error {
			_, err := OpenStore[struct {
				ID   int `goisam:",key,serial"`
				Name int
			}](db, "t")
			return err
		},
		"pointer": func() error {
			_, err := OpenStore[struct {
				ID   int `goisam:",key,serial"`
				Name *string
			}](db, "t")
			return err
		},
		"serial": func() error {
			_, err := OpenStore[struct {
				ID int `goisam:",key"`
			}](db, "t")
			return err
		},
		"new serial": func() error {
			store[struct {
				K string `goisam:",key"`
			}](t, db, "u")
			_, err := OpenStore[struct {
				K string `goisam:",key"`
				N int    `goisam:",serial"`
			}](db, "u")
			return err
		},
		"key": func() error {
			_, err := OpenStore[struct {
				Name string `goisam:",key"`
			}](db, "t")
			return err
		},
	} {
		if err := f(); !errors.Is(err, ErrSchema) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestStoreRename(t *testing.T) {
	type boss struct {
		ID int `goisam:"id,key"`
	}
	type v1 struct {
		ID    int64   `goisam:"id,key,serial"`
		Mail  *string `goisam:"mail,unique"`
		City  string  `goisam:"city,index=place:1"`
		Name  string  `goisam:"name,index=place:2"`
		Boss  int     `goisam:"boss,index,ref=bosses"`
		Extra int     `goisam:"extra"`
	}
	type v2 struct {
		Number int64   `goisam:"number,key,serial,was=id"`
		Email  *string `goisam:"email,unique,was=e-mail,was=mail"` // from any of them
		Town   string  `goisam:"town,index=place:1,was=city"`
		Name   string  `goisam:"name,index=place:2"`
		Chief  int     `goisam:"chief,index,ref=bosses,was=boss"`
		New    string  `goisam:"new,was=never"`
	}
	db := emptyDB(t)
	must(t, store[boss](t, db, "bosses").Insert(&boss{1}, &boss{2}))

	// In a new table, was does nothing.
	if d := store[v2](t, db, "fresh"); d.Insert(&v2{Chief: 1}) != nil {
		t.Fatal("cannot insert")
	}

	old := store[v1](t, db, "t")
	must(t, old.Insert(
		&v1{Mail: ptr("a@x"), City: "Vic", Name: "Anna", Boss: 1, Extra: 7},
		&v1{City: "Reus", Name: "Biel", Boss: 2}))
	index := func(name string) Index {
		t.Helper()
		var d Def
		must(t, db.View(func(tx *Tx) error {
			tb, err := tx.Table("t")
			if err == nil {
				d, err = tb.Def()
			}
			return err
		}))
		i := slices.IndexFunc(d.Indexes, func(ix Index) bool { return ix.Name == name })
		if i < 0 {
			t.Fatalf("there is no index %q in %+v", name, d.Indexes)
		}
		return d.Indexes[i]
	}

	s := store[v2](t, db, "t")
	want := v2{1, ptr("a@x"), "Vic", "Anna", 1, ""}
	for name, q := range map[string]Query[v2]{
		"key": s.By("").Eq(1), "email": s.By("email").Eq("a@x"),
		"place": s.By("place").Eq("Vic", "Anna"), "chief": s.By("chief").Eq(1),
	} {
		if got, err := q.First(); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	if ix := index("email"); !ix.Unique || ix.Fields[0].Name != "email" {
		t.Fatal(ix)
	}
	wantErr(t, s.Insert(&v2{Email: ptr("a@x"), Chief: 1}), ErrDuplicate)
	wantErr(t, s.Insert(&v2{Chief: 9}), ErrNoRef)
	third := v2{Chief: 2}
	must(t, s.Insert(&third))
	if third.Number != 3 {
		t.Fatal("the numbering has been lost: ", third.Number)
	}
	_, err := old.Get(1) // open since before: it cannot find its fields
	wantErr(t, err, ErrSchema)

	// Opening again writes nothing.
	before := db.Stats().TxID
	store[v2](t, db, "t")
	if db.Stats().TxID != before {
		t.Fatal("there was no need to write")
	}

	// The old program cannot go on: its primary key is not there.
	_, err = OpenStore[v1](db, "t")
	wantErr(t, err, ErrSchema)

	// With another type it does not fit, and the name does not change either.
	type bad struct {
		Number int64 `goisam:"number,key,serial"`
		Word   int   `goisam:"word,was=name"`
	}
	_, err = OpenStore[bad](db, "t")
	wantErr(t, err, ErrSchema)
	if got, err := s.Get(1); err != nil || got.Name != "Anna" {
		t.Fatal(got, err)
	}

	// If both names are there, the current one counts and nothing is touched.
	type mixed struct {
		Number int64  `goisam:"number,key,serial"`
		Town   string `goisam:"town,was=extra"`
	}
	if got, err := store[mixed](t, db, "t").Get(1); err != nil || got.Town != "Vic" {
		t.Fatal(got, err)
	}
}

// An older program opens the table after the renaming, and then the new one has
// to be able to go on.
func TestStoreRenameAndOldProgram(t *testing.T) {
	type other struct {
		ID int `goisam:"id,key"`
	}
	type v1 struct {
		ID    int    `goisam:"id,key,serial"`
		Mail  string `goisam:"mail,unique,index=both:1"`
		Other *int   `goisam:"other,index=both:2,index,ref=others"`
	}
	type v2 struct {
		ID    int    `goisam:"id,key,serial"`
		Email string `goisam:"email,unique,index=both:1,was=mail"`
		Link  *int   `goisam:"link,index=both:2,index,ref=others,was=other"`
	}
	db := emptyDB(t)
	must(t, store[other](t, db, "others").Insert(&other{1}))
	must(t, store[v1](t, db, "t").Insert(&v1{Mail: "a", Other: ptr(1)}))
	store[v2](t, db, "t")
	old := store[v1](t, db, "t")
	must(t, old.Modify(func(r *v1) { r.Mail = "old" }, 1))

	s := store[v2](t, db, "t")
	must(t, s.Insert(&v2{Email: "b", Link: ptr(1)}, &v2{Email: "c"}))
	wantErr(t, s.Insert(&v2{Email: "a"}), ErrDuplicate)
	if r := must2(s.By("both").Eq("a", 1).First()); r.ID != 1 {
		t.Fatal(r)
	}
	// What the old one wrote is still there.
	type both struct {
		ID   int    `goisam:"id,key,serial"`
		Mail string `goisam:"mail"`
	}
	if r := must2(store[both](t, db, "t").Get(1)); r.Mail != "old" {
		t.Fatal(r)
	}
}

// Without a field that is unique or ref it is only possible to insert what does
// not repeat its zero value: the error has to tell why.
func TestStoreInsertWithoutField(t *testing.T) {
	type v1 struct {
		ID   int    `goisam:"id,key,serial"`
		Code string `goisam:"code,unique"`
		Boss int    `goisam:"boss"`
	}
	type ref struct {
		ID   int    `goisam:"id,key,serial"`
		Code string `goisam:"code"`
		Boss int    `goisam:"boss,index,ref=t"`
	}
	type short struct {
		ID int `goisam:"id,key,serial"`
	}
	db := emptyDB(t)
	store[v1](t, db, "t")
	s := store[short](t, db, "t")
	must(t, s.Insert(&short{}))
	hint := func(err error, is error, field string) {
		t.Helper()
		wantErr(t, err, is)
		if !strings.Contains(err.Error(), fmt.Sprintf("does not have field %q", field)) {
			t.Error(err)
		}
	}
	hint(s.Insert(&short{}), ErrDuplicate, "code")
	hint(s.Insert(&short{ID: 9}), ErrDuplicate, "code")
	if err := s.Insert(&short{ID: 1}); !errors.Is(err, ErrDuplicate) || strings.Contains(err.Error(), "does not have") {
		t.Error(err)
	}
	store[ref](t, db, "r")
	hint(store[short](t, db, "r").Insert(&short{}), ErrNoRef, "boss")

	// The remedy that the error gives.
	type fixed struct {
		ID   int    `goisam:"id,key,serial"`
		Code string `goisam:"code"`
		Boss int    `goisam:"boss"`
	}
	for _, name := range []string{"t", "r"} {
		store[fixed](t, db, name)
		must(t, store[short](t, db, name).Insert(&short{}, &short{}))
	}
}

func TestStoreIndexRedefined(t *testing.T) {
	type v1 struct {
		K int `goisam:",key"`
		A int `goisam:",index=x"`
		B int `goisam:",index=x"`
	}
	type v2 struct {
		K int `goisam:",key"`
		A int `goisam:",unique=x"`
		B int `goisam:",unique=x"`
	}
	type v3 struct { // it does not know A, but it uses the name x
		K int `goisam:",key"`
		B int `goisam:",index=x"`
	}
	db := emptyDB(t)
	must(t, store[v1](t, db, "t").Insert(&v1{1, 1, 1}, &v1{2, 1, 2}))
	s := store[v2](t, db, "t")
	wantErr(t, s.Insert(&v2{3, 1, 2}), ErrDuplicate)
	if r, err := store[v3](t, db, "t").By("x").Eq(2).First(); err != nil || r.K != 2 {
		t.Fatal(r, err)
	}
}

// A serial outside the key is kept if the struct has it set to zero.
func TestStoreSerialOutsideKey(t *testing.T) {
	type r struct {
		K string `goisam:",key"`
		N int    `goisam:",serial"`
		V int
	}
	s := store[r](t, emptyDB(t), "r")
	a, b := r{K: "a"}, r{K: "b"}
	must(t, s.Insert(&a, &b))
	u := r{K: "b", V: 5}
	must(t, s.Update(&u))
	w := r{K: "b", V: 6}
	must(t, s.Upsert(&w))
	x := r{K: "c"}
	must(t, s.Upsert(&x))
	if got, err := s.Get("b"); err != nil || got != (r{"b", 2, 6}) || u.N != 2 || w.N != 2 || x.N != 3 {
		t.Fatal(got, err, u, w, x)
	}
}

// If the table changes while there is an open Store, an error must be seen and
// not mixed-up data.
func TestStoreTableChangedUnderneath(t *testing.T) {
	s := clientStore(t)
	table := func(f func(tb *Table) error) {
		t.Helper()
		must(t, s.db.Update(func(tx *Tx) error {
			tb, err := tx.Table("clients")
			must(t, err)
			return f(tb)
		}))
	}
	table(func(tb *Table) error { return tb.AddField(Field{Name: "extra", Kind: Bytes, Default: []byte("e")}) })
	c, err := s.Get(1)
	must(t, err)
	must(t, s.Update(&c))
	must(t, s.Insert(&client{Name: "Z"}))
	table(func(tb *Table) error {
		if row, err := tb.Get(1); err != nil || string(row[5].([]byte)) != "e" {
			t.Fatal(row, err)
		}
		must(t, tb.DropIndex("age"))
		return tb.DropField("age")
	})
	_, err = s.Get(1)
	wantErr(t, err, ErrSchema)
	wantErr(t, s.Insert(&client{}), ErrSchema)
	table(func(tb *Table) error { return tb.AddField(Field{Name: "age", Kind: String, Nullable: true}) })
	must(t, s.db.Update(func(tx *Tx) error {
		tb, _ := tx.Table("clients")
		row, _ := tb.Get(1)
		row[5] = "old"
		return tb.Update(row...)
	}))
	_, err = s.Get(1)
	wantErr(t, err, ErrSchema)
	_, err = s.Get(2) // NULL in a field that is not a pointer
	wantErr(t, err, ErrSchema)
	_, err = s.By("").Slice()
	wantErr(t, err, ErrSchema)
	must(t, s.db.Update(func(tx *Tx) error { return tx.DropTable("clients") }))
	_, err = s.Get(1)
	wantErr(t, err, ErrNoTable)
}

func TestStoreOverflowOnRead(t *testing.T) {
	type large struct {
		K int `goisam:",key"`
		V int
		U uint64
	}
	type small struct {
		K int `goisam:",key"`
		V int8
		U uint8
	}
	db := emptyDB(t)
	must(t, store[large](t, db, "t").Insert(&large{1, 127, 255}, &large{2, 128, 0}, &large{3, 0, 256}))
	s := store[small](t, db, "t")
	if r, err := s.Get(1); err != nil || r != (small{1, 127, 255}) {
		t.Fatal(r, err)
	}
	for _, k := range []int{2, 3} {
		_, err := s.Get(k)
		wantErr(t, err, ErrSchema)
	}
}

func BenchmarkStoreGet(b *testing.B) {
	s := clientStore(b)
	must(b, s.db.View(func(tx *Tx) error {
		s := s.With(tx)
		b.ResetTimer()
		for range b.N {
			if _, err := s.Get(1); err != nil {
				return err
			}
		}
		return nil
	}))
}

// A Store remembers where its fields are in the table: it has to notice when
// they change places, also within a transaction that is then undone.
func TestStoreFieldsMove(t *testing.T) {
	type rec struct {
		ID int    `goisam:"id,key"`
		B  string `goisam:"b"`
	}
	db := emptyDB(t)
	must(t, db.Update(func(tx *Tx) error {
		_, err := tx.CreateTable(Def{Name: "t", Key: []KeyField{{Name: "id"}}, Fields: []Field{
			{Name: "id", Kind: Int64}, {Name: "a", Kind: String, Nullable: true}, {Name: "b", Kind: String},
		}})
		return err
	}))
	s := store[rec](t, db, "t")
	must(t, s.Insert(&rec{1, "one"}))
	check := func(s *Store[rec]) {
		t.Helper()
		if r, err := s.Get(1); err != nil || r.B != "one" {
			t.Fatal(r, err)
		}
	}
	check(s)
	drop := func(tx *Tx) error {
		tb, err := tx.Table("t")
		must(t, err)
		must(t, tb.DropField("a")) // b goes from third to second
		check(s.With(tx))
		return nil
	}
	undone := errors.New("undone")
	if err := db.Update(func(tx *Tx) error { drop(tx); return undone }); !errors.Is(err, undone) {
		t.Fatal(err)
	}
	check(s)
	must(t, db.Update(drop))
	check(s)
	must(t, s.Insert(&rec{2, "two"}))
	if r, err := s.Get(2); err != nil || r.B != "two" {
		t.Fatal(r, err)
	}
}

// The table does not keep the size of the numbers: a smaller one is accepted,
// and only reading a value that does not fit is an error. Nothing is lost.
func TestSmallerNumber(t *testing.T) {
	type large struct {
		ID int64   `goisam:"id,key"`
		N  int64   `goisam:"n"`
		U  uint64  `goisam:"u"`
		F  float64 `goisam:"f"`
	}
	type small struct {
		ID int64   `goisam:"id,key"`
		N  int8    `goisam:"n"`
		U  uint8   `goisam:"u"`
		F  float32 `goisam:"f"`
	}
	db, err := Open(filepath.Join(t.TempDir(), "n.db"), &Options{NoSync: true})
	must(t, err)
	defer db.Close()
	l := store[large](t, db, "numbers")
	recs := []*large{{1, -128, 255, 0.5}, {2, 128, 0, 0}, {3, 0, 256, 0}, {4, 0, 0, 1e300}, {5, 0, 0, math.Inf(1)}}
	must(t, l.Insert(recs...))

	s := store[small](t, db, "numbers")
	got, err := s.Get(1)
	if must(t, err); got != (small{1, -128, 255, 0.5}) {
		t.Errorf("read %+v", got)
	}
	for id := 2; id <= 4; id++ {
		_, err := s.Get(id)
		wantErr(t, err, ErrSchema)
		wantErr(t, s.Modify(func(*small) {}, id), ErrSchema)
	}
	got, err = s.Get(5) // infinity does fit
	if must(t, err); !math.IsInf(float64(got.F), 1) {
		t.Errorf("read %+v", got)
	}

	l = store[large](t, db, "numbers")
	for _, want := range recs {
		got, err := l.Get(want.ID)
		if must(t, err); got != *want {
			t.Errorf("read %+v, want %+v", got, *want)
		}
	}
}
