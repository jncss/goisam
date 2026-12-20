package goisam

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestConflict(t *testing.T) {
	db := emptyDB(t)
	type parent struct {
		ID    int64   `goisam:"id,key"`
		Name  string  `goisam:"name,unique:text"`
		Place *string `goisam:"place,unique=place_num:1"`
		Num   int     `goisam:"num,unique=place_num:2"`
	}
	type child struct {
		Parent int64  `goisam:"parent,key:1,ref=parents"`
		N      int    `goisam:"n,key:2"`
		Friend *int64 `goisam:"friend,index,ref=parents"`
	}
	type zone struct {
		Code string `goisam:"code,key"`
	}
	type extra struct {
		K      int     `goisam:"k,key"`
		Zone   *string `goisam:"zone,index,ref=zones"` // the first one is not in parents
		Parent *int64  `goisam:"parent,index,ref=parents"`
	}
	type data struct {
		Extra    *Store[extra]  `goisam:"extra"`
		Zones    *Store[zone]   `goisam:"zones"`
		Children *Store[child]  `goisam:"children"`
		Parents  *Store[parent] `goisam:"parents"`
	}
	d := must2(OpenAll[data](db))
	vic := "Vic"
	must(t, d.Parents.Insert(&parent{ID: 1, Name: "Anna", Place: &vic, Num: 3}, &parent{ID: 2, Name: "Biel"}))
	two, nine := int64(2), int64(9)
	must(t, d.Children.Insert(&child{1, 1, &two}))

	check := func(err error, text string, want ConflictError) {
		t.Helper()
		var c *ConflictError
		if !errors.As(err, &c) {
			t.Fatalf("it is not a ConflictError: %v", err)
		}
		wantErr(t, err, want.Err)
		if !errors.Is(c.Err, want.Err) || c.Table != want.Table || c.Index != want.Index || c.Ref != want.Ref ||
			!slices.Equal(c.Fields, want.Fields) || !slices.Equal(c.Values, want.Values) || (c.Values == nil) != (want.Values == nil) {
			t.Errorf("%+v\nwant %+v", *c, want)
		}
		if !strings.HasSuffix(err.Error(), text) {
			t.Errorf("%q, want %q", err, text)
		}
	}
	check(d.Parents.Insert(&parent{ID: 1, Name: "x"}), `: the primary key of "parents", with value 1`,
		ConflictError{Err: ErrDuplicate, Table: "parents", Fields: []string{"id"}, Values: []any{int64(1)}})
	check(d.Parents.Insert(&parent{ID: 3, Name: "ANNA"}), `: index "name" of "parents", with value "ANNA"`,
		ConflictError{Err: ErrDuplicate, Table: "parents", Fields: []string{"name"}, Values: []any{"ANNA"}, Index: "name"})
	check(d.Parents.Update(&parent{ID: 2, Name: "Biel", Place: &vic, Num: 3}), `: index "place_num" of "parents", with value "Vic", 3`,
		ConflictError{Err: ErrDuplicate, Table: "parents", Fields: []string{"place", "num"}, Values: []any{"Vic", int64(3)}, Index: "place_num"})
	check(d.Children.Insert(&child{1, 2, &nine}), `: field "friend" of "children", which refers to "parents", with value 9`,
		ConflictError{Err: ErrNoRef, Table: "children", Fields: []string{"friend"}, Values: []any{nine}, Ref: "parents"})
	check(d.Parents.Delete(2), `: field "friend" of "children", which refers to "parents", with value 2`,
		ConflictError{Err: ErrInUse, Table: "children", Fields: []string{"friend"}, Values: []any{two}, Ref: "parents"})
	_, err := d.Parents.By("").Eq(1).Delete()
	check(err, "with value 1", ConflictError{Err: ErrInUse, Table: "children", Fields: []string{"parent"}, Values: []any{int64(1)}, Ref: "parents"})
	check(db.Update(func(tx *Tx) error { return tx.DropTable("parents") }), `which refers to "parents"`,
		ConflictError{Err: ErrInUse, Table: "children", Fields: []string{"parent"}, Ref: "parents"})

	// When the tag changes, it also tells which data does not match it.
	type parent2 struct {
		ID   int64  `goisam:"id,key"`
		Name string `goisam:"name,unique:text"`
		Num  int    `goisam:"num,unique"`
	}
	must(t, d.Parents.Insert(&parent{ID: 4, Name: "Carla", Num: 3}))
	_, err = OpenStore[parent2](db, "parents")
	check(err, "with value 3", ConflictError{Err: ErrDuplicate, Table: "parents", Fields: []string{"num"}, Values: []any{int64(3)}, Index: "num"})

	long := (&ConflictError{Err: ErrDuplicate, Values: []any{strings.Repeat("à", 5000), make([]byte, 5000)}}).Error()
	if len(long) > 500 {
		t.Errorf("the text is %d bytes long", len(long))
	}
}
