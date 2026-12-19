package goisam

import (
	"strings"
	"testing"
)

func TestPrefix(t *testing.T) {
	db := emptyDB(t)
	type Name string
	type people struct {
		ID    int64   `goisam:"id,key,serial"`
		Name  string  `goisam:"name,index,index=inv:desc,index=text:text,index=city_name:2:desc"`
		City  string  `goisam:"city,index=city_name:1"`
		Alias *string `goisam:"alias,index"`
	}
	s := store[people](t, db, "people")
	an := "an"
	for i, n := range []string{"Anna", "Àngels", "an", "Antoni", "Biel", "An", "A", "An\U0010FFFFz", ""} {
		g := people{Name: n, City: []string{"Vic", "Olot"}[i%2]}
		if i == 0 {
			g.Alias = &an
		}
		must(t, s.Insert(&g))
	}
	names := func(q Query[people]) string {
		t.Helper()
		var out []string
		for _, g := range must2(q.Slice()) {
			out = append(out, g.Name)
		}
		if n := must2(q.Count()); n != len(out) {
			t.Errorf("Count = %d, and there are %d", n, len(out))
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		q    Query[people]
		want string
	}{
		{s.By("name").Prefix("An"), "An,Anna,Antoni,An\U0010FFFFz"},
		{s.By("name").Prefix(Name("Ann")), "Anna"},
		{s.By("name").Eq(Prefix("Ann")), "Anna"},
		{s.By("name").Prefix("An").Reverse().Limit(2), "An\U0010FFFFz,Antoni"},
		{s.By("inv").Prefix("An"), "An\U0010FFFFz,Antoni,Anna,An"},
		{s.By("inv").Prefix("An").Reverse(), "An,Anna,Antoni,An\U0010FFFFz"},
		{s.By("text").Prefix("ÀN"), "an,An,Àngels,Anna,Antoni,An\U0010FFFFz"},
		{s.By("city_name").Prefix("Olot", "An"), "An\U0010FFFFz,Antoni,An"},
		{s.By("city_name").Prefix("Ol"), "Àngels,An\U0010FFFFz,Antoni,An"},
		{s.By("name").Prefix("Xa"), ""},
		{s.By("alias").Prefix(""), "Anna"},
		{s.By("name").After(Prefix("An")), "Biel,an,Àngels"},
		{s.By("name").To(Prefix("A")), ",A,An,Anna,Antoni,An\U0010FFFFz"},
	} {
		got := names(c.q)
		if got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
	vals := []any{"Olot", "An", "x"}
	s.By("city_name").Prefix(vals[:2]...)
	if vals[1] != "An" || vals[2] != "x" {
		t.Fatal("it modified the slice of the caller")
	}

	for _, q := range []Query[people]{
		s.By("").Prefix("1"), s.By("").Prefix(1), s.By("name").Prefix(nil), s.By("name").Prefix(5),
		s.By("city_name").Eq(Prefix("Ol"), "An"),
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
		c := must2(must2(tx.Table("people")).Cursor("name"))
		n := 0
		for ok := c.Seek(Prefix("An")); ok && c.Matches(Prefix("An")); ok = c.Next() {
			n++
		}
		if n != 4 {
			t.Error(n)
		}
		return c.Err()
	}))
	if n := must2(s.By("name").Prefix("An").Delete()); n != 4 {
		t.Fatal(n)
	}
}
