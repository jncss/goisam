package goisam_test

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

type Client struct {
	ID    int64   `goisam:"id,key,serial"`
	Name  string  `goisam:"name"`
	City  string  `goisam:"city,index"`
	TaxID *string `goisam:"taxid,unique"` // a pointer allows nil (NULL)
}

func Example() {
	dir, err := os.MkdirTemp("", "goisam")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "data.db"), nil)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	// Creates the table, or adapts it if the struct has changed.
	clients, err := goisam.OpenStore[Client](db, "clients")
	if err != nil {
		log.Fatal(err)
	}

	anna := Client{Name: "Anna", City: "Girona"}
	if err := clients.Insert(&anna, &Client{Name: "Bernat", City: "Reus"}, &Client{Name: "Carla", City: "Girona"}); err != nil {
		log.Fatal(err)
	}
	fmt.Println("Anna has identifier", anna.ID)

	for c, err := range clients.By("city").Eq("Girona").All() {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(c.ID, c.Name)
	}

	// Several operations in a single transaction.
	err = db.Update(func(tx *goisam.Tx) error {
		clients := clients.With(tx)
		c, err := clients.Get(2)
		if err != nil {
			return err
		}
		c.City = "Vic"
		if err := clients.Update(&c); err != nil {
			return err
		}
		return clients.Delete(anna.ID)
	})
	if err != nil {
		log.Fatal(err)
	}
	n, err := clients.By("city").From("G").Count()
	fmt.Println(n, err)
	// Output:
	// Anna has identifier 1
	// 1 Anna
	// 3 Carla
	// 2 <nil>
}
