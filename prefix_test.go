package goisam

import (
	"strings"
	"testing"
)

func TestPrefix(t *testing.T) {
	db := emptyDB(t)
	type Nom string
	type gent struct {
		ID     int64   `goisam:"id,key,serial"`
		Nom    string  `goisam:"nom,index,index=inv:desc,index=text:text,index=ciutat_nom:2:desc"`
		Ciutat string  `goisam:"ciutat,index=ciutat_nom:1"`
		Alies  *string `goisam:"alies,index"`
	}
	s := store[gent](t, db, "gent")
	an := "an"
	for i, n := range []string{"Anna", "Àngels", "an", "Antoni", "Biel", "An", "A", "An\U0010FFFFz", ""} {
		g := gent{Nom: n, Ciutat: []string{"Vic", "Olot"}[i%2]}
		if i == 0 {
			g.Alies = &an
		}
		must(t, s.Insert(&g))
	}
	noms := func(q Query[gent]) string {
		t.Helper()
		var out []string
		for _, g := range must2(q.Slice()) {
			out = append(out, g.Nom)
		}
		if n := must2(q.Count()); n != len(out) {
			t.Errorf("Count = %d, i n'hi ha %d", n, len(out))
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		q    Query[gent]
		want string
	}{
		{s.By("nom").Prefix("An"), "An,Anna,Antoni,An\U0010FFFFz"},
		{s.By("nom").Prefix(Nom("Ann")), "Anna"},
		{s.By("nom").Eq(Prefix("Ann")), "Anna"},
		{s.By("nom").Prefix("An").Reverse().Limit(2), "An\U0010FFFFz,Antoni"},
		{s.By("inv").Prefix("An"), "An\U0010FFFFz,Antoni,Anna,An"},
		{s.By("inv").Prefix("An").Reverse(), "An,Anna,Antoni,An\U0010FFFFz"},
		{s.By("text").Prefix("ÀN"), "an,An,Àngels,Anna,Antoni,An\U0010FFFFz"},
		{s.By("ciutat_nom").Prefix("Olot", "An"), "An\U0010FFFFz,Antoni,An"},
		{s.By("ciutat_nom").Prefix("Ol"), "Àngels,An\U0010FFFFz,Antoni,An"},
		{s.By("nom").Prefix("Xa"), ""},
		{s.By("alies").Prefix(""), "Anna"},
		{s.By("nom").After(Prefix("An")), "Biel,an,Àngels"},
		{s.By("nom").To(Prefix("A")), ",A,An,Anna,Antoni,An\U0010FFFFz"},
	} {
		got := noms(c.q)
		if got != c.want {
			t.Errorf("%q, volia %q", got, c.want)
		}
	}
	vals := []any{"Olot", "An", "x"}
	s.By("ciutat_nom").Prefix(vals[:2]...)
	if vals[1] != "An" || vals[2] != "x" {
		t.Fatal("ha modificat el slice del cridant")
	}

	for _, q := range []Query[gent]{
		s.By("").Prefix("1"), s.By("").Prefix(1), s.By("nom").Prefix(nil), s.By("nom").Prefix(5),
		s.By("ciutat_nom").Eq(Prefix("Ol"), "An"),
	} {
		_, err := q.Slice()
		wantErr(t, err, ErrKeyType)
	}
	k := store[struct {
		K string `goisam:"k,key"`
	}](t, db, "k")
	_, err := k.Get(Prefix("a"))
	wantErr(t, err, ErrKeyType)
	wantErr(t, k.Delete(Prefix("a")), ErrKeyType)
	must(t, db.View(func(tx *Tx) error {
		c := must2(must2(tx.Table("gent")).Cursor("nom"))
		n := 0
		for ok := c.Seek(Prefix("An")); ok && c.Matches(Prefix("An")); ok = c.Next() {
			n++
		}
		if n != 4 {
			t.Error(n)
		}
		return c.Err()
	}))
	if n := must2(s.By("nom").Prefix("An").Delete()); n != 4 {
		t.Fatal(n)
	}
}
