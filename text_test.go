package goisam

import (
	"strings"
	"testing"
)

func TestTextIndex(t *testing.T) {
	db := emptyDB(t)
	type older struct {
		ID   int64   `goisam:"id,key,serial"`
		Name string  `goisam:"name,index"`
		City string  `goisam:"city"`
		Mail *string `goisam:"mail"`
	}
	type people struct {
		ID   int64   `goisam:"id,key,serial"`
		Name string  `goisam:"name,index:text,index=city_name:2:desc:text"`
		City string  `goisam:"city,index=city_name:1:text"`
		Mail *string `goisam:"mail,unique:text"`
	}
	names := func(q Query[people]) string {
		t.Helper()
		var out []string
		for g, err := range q.All() {
			must(t, err)
			out = append(out, g.Name)
		}
		return strings.Join(out, " ")
	}
	old := store[older](t, db, "people")
	for _, n := range []string{"Zoe", "Àngels", "biel", "ANGELS", "Óscar", "Anna"} {
		must(t, old.Insert(&older{Name: n, City: "Vic"}))
	}
	// Changing the tag rebuilds the index.
	s := store[people](t, db, "people")
	before := db.Stats().TxID
	store[people](t, db, "people")
	if db.Stats().TxID != before {
		t.Fatal("opening again must not write")
	}
	for want, q := range map[string]Query[people]{
		"Àngels ANGELS Anna biel Óscar Zoe": s.By("name"),
		"Àngels ANGELS":                     s.By("name").Eq("àngels"),
		"Àngels ANGELS Anna":                s.By("name").From("AN").To("an\U0010FFFF"),
		"Óscar Zoe":                         s.By("name").After("Bièl"),
		"Zoe Óscar biel Anna Àngels ANGELS": s.By("city_name").Eq("VIC"),
		"Anna Àngels ANGELS":                s.By("city_name").From("vic", "ánna"),
		"biel":                              s.Where(func(g *people) bool { return Fold(g.Name) == Fold("BIÉL") }),
	} {
		if got := names(q); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	a, b := "Anna@Example.cat", "anna@example.CAT"
	must(t, s.Insert(&people{Name: "x", Mail: &a}))
	wantErr(t, s.Insert(&people{Name: "y", Mail: &b}), ErrDuplicate)
	// The same record can change its case.
	must2(s.By("mail").Eq(b).Update(func(g *people) { g.Mail = &b }))
	if g := must2(s.By("mail").Eq(a).First()); *g.Mail != b {
		t.Fatal(*g.Mail)
	}
	must(t, db.Check())
}

func TestTextTags(t *testing.T) {
	db := emptyDB(t)
	bad := func(want string, err error) {
		t.Helper()
		wantErr(t, err, ErrSchema)
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	_, err := OpenStore[struct {
		K string `goisam:"k,key:text"`
	}](db, "a")
	bad("malformed", err)
	_, err = OpenStore[struct {
		K int `goisam:"k,key"`
		N int `goisam:"n,index:text"`
	}](db, "a")
	bad("is only for string fields", err)
	_, err = OpenStore[struct {
		K int    `goisam:"k,key"`
		N string `goisam:"n,index:text:text"`
	}](db, "a")
	bad("malformed", err)
	_, err = OpenStore[struct {
		K string `goisam:"k,key"`
		P string `goisam:"p,index:text,ref=a"`
	}](db, "a")
	bad("without text", err)
	// With another index, it can.
	type ok struct {
		K string  `goisam:"k,key"`
		P *string `goisam:"p,index=t:text,index,ref=a"`
	}
	s := store[ok](t, db, "a")
	k, up := "k", "K"
	must(t, s.Insert(&ok{K: k}, &ok{K: up}))
	must(t, s.Insert(&ok{K: "child", P: &up}))
	must(t, s.Delete("k")) // only "K" is referred to
	wantErr(t, s.Delete("K"), ErrInUse)
}
