package goisam

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestConflict(t *testing.T) {
	db := emptyDB(t)
	type pare struct {
		ID   int64   `goisam:"id,key"`
		Nom  string  `goisam:"nom,unique:text"`
		Lloc *string `goisam:"lloc,unique=lloc_num:1"`
		Num  int     `goisam:"num,unique=lloc_num:2"`
	}
	type fill struct {
		Pare int64  `goisam:"pare,key:1,ref=pares"`
		N    int    `goisam:"n,key:2"`
		Amic *int64 `goisam:"amic,index,ref=pares"`
	}
	type zona struct {
		Codi string `goisam:"codi,key"`
	}
	type extra struct {
		K    int     `goisam:"k,key"`
		Zona *string `goisam:"zona,index,ref=zones"` // la primera no és a pares
		Pare *int64  `goisam:"pare,index,ref=pares"`
	}
	type dades struct {
		Extra *Store[extra] `goisam:"extra"`
		Zones *Store[zona]  `goisam:"zones"`
		Fills *Store[fill]  `goisam:"fills"`
		Pares *Store[pare]  `goisam:"pares"`
	}
	d := must2(OpenAll[dades](db))
	vic := "Vic"
	must(t, d.Pares.Insert(&pare{ID: 1, Nom: "Anna", Lloc: &vic, Num: 3}, &pare{ID: 2, Nom: "Biel"}))
	two, nine := int64(2), int64(9)
	must(t, d.Fills.Insert(&fill{1, 1, &two}))

	check := func(err error, text string, want ConflictError) {
		t.Helper()
		var c *ConflictError
		if !errors.As(err, &c) {
			t.Fatalf("no és un ConflictError: %v", err)
		}
		wantErr(t, err, want.Err)
		if !reflect.DeepEqual(*c, want) {
			t.Errorf("%+v\nvolia %+v", *c, want)
		}
		if !strings.HasSuffix(err.Error(), text) {
			t.Errorf("%q, volia %q", err, text)
		}
	}
	check(d.Pares.Insert(&pare{ID: 1, Nom: "x"}), `: la clau primària de "pares", amb el valor 1`,
		ConflictError{Err: ErrDuplicate, Table: "pares", Fields: []string{"id"}, Values: []any{int64(1)}})
	check(d.Pares.Insert(&pare{ID: 3, Nom: "ANNA"}), `: l'índex "nom" de "pares", amb el valor "ANNA"`,
		ConflictError{Err: ErrDuplicate, Table: "pares", Fields: []string{"nom"}, Values: []any{"ANNA"}, Index: "nom"})
	check(d.Pares.Update(&pare{ID: 2, Nom: "Biel", Lloc: &vic, Num: 3}), `: l'índex "lloc_num" de "pares", amb el valor "Vic", 3`,
		ConflictError{Err: ErrDuplicate, Table: "pares", Fields: []string{"lloc", "num"}, Values: []any{"Vic", int64(3)}, Index: "lloc_num"})
	check(d.Fills.Insert(&fill{1, 2, &nine}), `: el camp "amic" de "fills", que fa referència a "pares", amb el valor 9`,
		ConflictError{Err: ErrNoRef, Table: "fills", Fields: []string{"amic"}, Values: []any{nine}, Ref: "pares"})
	check(d.Pares.Delete(2), `: el camp "amic" de "fills", que fa referència a "pares", amb el valor 2`,
		ConflictError{Err: ErrInUse, Table: "fills", Fields: []string{"amic"}, Values: []any{two}, Ref: "pares"})
	_, err := d.Pares.By("").Eq(1).Delete()
	check(err, "amb el valor 1", ConflictError{Err: ErrInUse, Table: "fills", Fields: []string{"pare"}, Values: []any{int64(1)}, Ref: "pares"})
	check(db.Update(func(tx *Tx) error { return tx.DropTable("pares") }), `que fa referència a "pares"`,
		ConflictError{Err: ErrInUse, Table: "extra", Fields: []string{"pare"}, Ref: "pares"})

	// En canviar el tag, també diu quines dades no hi encaixen.
	type pare2 struct {
		ID  int64  `goisam:"id,key"`
		Nom string `goisam:"nom,unique:text"`
		Num int    `goisam:"num,unique"`
	}
	must(t, d.Pares.Insert(&pare{ID: 4, Nom: "Carla", Num: 3}))
	_, err = OpenStore[pare2](db, "pares")
	check(err, "amb el valor 3", ConflictError{Err: ErrDuplicate, Table: "pares", Fields: []string{"num"}, Values: []any{int64(3)}, Index: "num"})

	long := (&ConflictError{Err: ErrDuplicate, Values: []any{strings.Repeat("à", 5000), make([]byte, 5000)}}).Error()
	if len(long) > 500 {
		t.Errorf("el text fa %d bytes", len(long))
	}
}
