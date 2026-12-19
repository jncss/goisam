package goisam_test

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

type Client struct {
	ID     int64   `goisam:"id,key,serial"`
	Nom    string  `goisam:"nom"`
	Ciutat string  `goisam:"ciutat,index"`
	NIF    *string `goisam:"nif,unique"` // un punter admet nil (NULL)
}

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

	// Crea la taula, o l'adapta si l'estructura ha canviat.
	clients, err := goisam.OpenStore[Client](db, "clients")
	if err != nil {
		log.Fatal(err)
	}

	anna := Client{Nom: "Anna", Ciutat: "Girona"}
	if err := clients.Insert(&anna, &Client{Nom: "Bernat", Ciutat: "Reus"}, &Client{Nom: "Carla", Ciutat: "Girona"}); err != nil {
		log.Fatal(err)
	}
	fmt.Println("l'Anna té l'identificador", anna.ID)

	for c, err := range clients.By("ciutat").Eq("Girona").All() {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(c.ID, c.Nom)
	}

	// Diverses operacions en una sola transacció.
	err = db.Update(func(tx *goisam.Tx) error {
		clients := clients.With(tx)
		c, err := clients.Get(2)
		if err != nil {
			return err
		}
		c.Ciutat = "Vic"
		if err := clients.Update(&c); err != nil {
			return err
		}
		return clients.Delete(anna.ID)
	})
	if err != nil {
		log.Fatal(err)
	}
	n, err := clients.By("ciutat").From("G").Count()
	fmt.Println(n, err)
	// Output:
	// l'Anna té l'identificador 1
	// 1 Anna
	// 3 Carla
	// 2 <nil>
}
