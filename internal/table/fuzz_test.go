package table

import (
	"testing"

	"github.com/jncss/goisam/internal/keyenc"
)

// FuzzSchema reads arbitrary definitions of a table, as they are kept in the
// catalog: it must give an error and never panic, and a definition that it
// accepts must work.
//
//	go test ./internal/table -run xxx -fuzz FuzzSchema -fuzztime 1m
func FuzzSchema(f *testing.F) {
	for _, d := range []Def{
		{Name: "t", Fields: []Field{{Name: "id", Kind: keyenc.Int64, Serial: true}}, Key: []KeyField{{Name: "id"}}},
		{
			Name: "people",
			Fields: []Field{
				{Name: "id", Kind: keyenc.Int64},
				{Name: "k", Kind: keyenc.String},
				{Name: "name", Kind: keyenc.String, Nullable: true, Default: "x"},
				{Name: "city", Kind: keyenc.String, Ref: "cities", Cascade: true},
				{Name: "score", Kind: keyenc.Float64, Default: 1.5},
				{Name: "photo", Kind: keyenc.Bytes},
				{Name: "ok", Kind: keyenc.Bool, Nullable: true},
				{Name: "n", Kind: keyenc.Uint64},
			},
			Key: []KeyField{{Name: "id"}, {Name: "k", Desc: true}},
			Indexes: []Index{
				{Name: "name", Fields: []KeyField{{Name: "name", Text: true}}},
				{Name: "city", Fields: []KeyField{{Name: "city"}, {Name: "score", Desc: true}}},
				{Name: "n", Fields: []KeyField{{Name: "n"}}, Unique: true},
			},
		},
	} {
		m, err := newMeta(d)
		if err != nil {
			f.Fatal(err)
		}
		if err := m.validate(); err != nil {
			f.Fatal(err)
		}
		b, err := m.marshal()
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		m, err := unmarshalMeta(b)
		if err != nil {
			return
		}
		if _, err := newSchema(m); err != nil {
			t.Fatalf("validate accepts it, but newSchema does not: %v", err)
		}
		d, err := m.def()
		if err != nil {
			return
		}
		again, err := newMeta(d)
		if err != nil {
			return // def leaves out what has been dropped
		}
		_ = again.validate()
	})
}
