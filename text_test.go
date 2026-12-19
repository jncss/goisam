package goisam

import (
	"strings"
	"testing"
)

func TestTextIndex(t *testing.T) {
	db := emptyDB(t)
	type abans struct {
		ID     int64   `goisam:"id,key,serial"`
		Nom    string  `goisam:"nom,index"`
		Ciutat string  `goisam:"ciutat"`
		Mail   *string `goisam:"mail"`
	}
	type gent struct {
		ID     int64   `goisam:"id,key,serial"`
		Nom    string  `goisam:"nom,index:text,index=ciutat_nom:2:desc:text"`
		Ciutat string  `goisam:"ciutat,index=ciutat_nom:1:text"`
		Mail   *string `goisam:"mail,unique:text"`
	}
	noms := func(q Query[gent]) string {
		t.Helper()
		var out []string
		for g, err := range q.All() {
			must(t, err)
			out = append(out, g.Nom)
		}
		return strings.Join(out, " ")
	}
	old := store[abans](t, db, "gent")
	for _, n := range []string{"Zoe", "Àngels", "biel", "ANGELS", "Óscar", "Anna"} {
		must(t, old.Insert(&abans{Nom: n, Ciutat: "Vic"}))
	}
	// Canviar el tag refà l'índex.
	s := store[gent](t, db, "gent")
	before := db.Stats().TxID
	store[gent](t, db, "gent")
	if db.Stats().TxID != before {
		t.Fatal("tornar a obrir no ha d'escriure")
	}
	for want, q := range map[string]Query[gent]{
		"Àngels ANGELS Anna biel Óscar Zoe": s.By("nom"),
		"Àngels ANGELS":                     s.By("nom").Eq("àngels"),
		"Àngels ANGELS Anna":                s.By("nom").From("AN").To("an\U0010FFFF"),
		"Óscar Zoe":                         s.By("nom").After("Bièl"),
		"Zoe Óscar biel Anna Àngels ANGELS": s.By("ciutat_nom").Eq("VIC"),
		"Anna Àngels ANGELS":                s.By("ciutat_nom").From("vic", "ánna"),
		"biel":                              s.Where(func(g *gent) bool { return Fold(g.Nom) == Fold("BIÉL") }),
	} {
		if got := noms(q); got != want {
			t.Errorf("%q, volia %q", got, want)
		}
	}
	a, b := "Anna@Exemple.cat", "anna@exemple.CAT"
	must(t, s.Insert(&gent{Nom: "x", Mail: &a}))
	wantErr(t, s.Insert(&gent{Nom: "y", Mail: &b}), ErrDuplicate)
	// El mateix registre sí que pot canviar de majúscules.
	must2(s.By("mail").Eq(b).Update(func(g *gent) { g.Mail = &b }))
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
			t.Errorf("%v, volia %q", err, want)
		}
	}
	_, err := OpenStore[struct {
		K string `goisam:"k,key:text"`
	}](db, "a")
	bad("mal escrita", err)
	_, err = OpenStore[struct {
		K int `goisam:"k,key"`
		N int `goisam:"n,index:text"`
	}](db, "a")
	bad("només és per als camps string", err)
	_, err = OpenStore[struct {
		K int    `goisam:"k,key"`
		N string `goisam:"n,index:text:text"`
	}](db, "a")
	bad("mal escrita", err)
	_, err = OpenStore[struct {
		K string `goisam:"k,key"`
		P string `goisam:"p,index:text,ref=a"`
	}](db, "a")
	bad("sense text", err)
	// Amb un altre índex, sí.
	type ok struct {
		K string  `goisam:"k,key"`
		P *string `goisam:"p,index=t:text,index,ref=a"`
	}
	s := store[ok](t, db, "a")
	k, up := "k", "K"
	must(t, s.Insert(&ok{K: k}, &ok{K: up}))
	must(t, s.Insert(&ok{K: "fill", P: &up}))
	must(t, s.Delete("k")) // només es fa referència a "K"
	wantErr(t, s.Delete("K"), ErrInUse)
}
