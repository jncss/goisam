package goisam_test

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

func Example() {
	dir, err := os.MkdirTemp("", "goisam")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "dades.db"), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	err = db.Update(func(tx *goisam.Tx) error {
		t, err := tx.CreateTable(goisam.Def{
			Name: "clients",
			Fields: []goisam.Field{
				{Name: "id", Kind: goisam.Int64, Serial: true},
				{Name: "nom", Kind: goisam.String},
				{Name: "ciutat", Kind: goisam.String, Nullable: true},
			},
			Key: []goisam.KeyField{{Name: "id"}},
			Indexes: []goisam.Index{
				{Name: "ciutat", Fields: []goisam.KeyField{{Name: "ciutat"}, {Name: "nom"}}},
			},
		})
		if err != nil {
			return err
		}
		for _, c := range [][2]string{{"Carla", "Girona"}, {"Bernat", "Reus"}, {"Anna", "Girona"}} {
			id, err := t.InsertSerial(nil, c[0], c[1])
			if err != nil {
				return err
			}
			fmt.Println("inserit", id, c[0])
		}
		return nil
	})
	if err != nil {
		log.Fatal(err)
	}

	err = db.View(func(tx *goisam.Tx) error {
		t, err := tx.Table("clients")
		if err != nil {
			return err
		}
		c, err := t.Cursor("ciutat")
		if err != nil {
			return err
		}
		for ok := c.Seek("Girona"); ok && c.Matches("Girona"); ok = c.Next() {
			row, err := c.Row()
			if err != nil {
				return err
			}
			fmt.Println(row...)
		}
		return c.Err()
	})
	if err != nil {
		log.Fatal(err)
	}
	// Output:
	// inserit 1 Carla
	// inserit 2 Bernat
	// inserit 3 Anna
	// 3 Anna Girona
	// 1 Carla Girona
}
