# 1. Primers passos

[English](../en/01-first-steps.md) · **Català** · [Español](../es/01-first-steps.md)

## Instal·lar-lo

Cal Go 1.26 o posterior.

```
go get github.com/jncss/goisam
```

## Un programa complet

Definiu una estructura, obriu un fitxer i ja podeu desar-hi dades:

```go
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

type Client struct {
	ID   int64  `goisam:"id,key,serial"` // clau primària, numerada sola
	Name string `goisam:"name"`
	City string `goisam:"city,index"` // s'hi podrà cercar de pressa
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "example") // per provar; normalment, una ruta fixa
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	// Obre el fitxer, o el crea si no existeix.
	db, err := goisam.Open(filepath.Join(dir, "data.db"), nil)
	if err != nil {
		return err
	}
	defer db.Close()

	// Obre la taula, o la crea a partir de l'estructura.
	clients, err := goisam.OpenStore[Client](db, "clients")
	if err != nil {
		return err
	}

	// Inserir: el número assignat queda a anna.ID.
	anna := Client{Name: "Anna", City: "Girona"}
	if err := clients.Insert(&anna); err != nil {
		return err
	}
	if err := clients.Insert(&Client{Name: "Biel", City: "Reus"}, &Client{Name: "Carla", City: "Girona"}); err != nil {
		return err
	}
	fmt.Println("new client:", anna.ID, anna.Name)

	// Llegir per clau primària i modificar.
	biel, err := clients.Get(2)
	if err != nil {
		return err
	}
	biel.City = "Vic"
	if err := clients.Update(&biel); err != nil {
		return err
	}

	// Cercar per un índex.
	for c, err := range clients.By("city").Eq("Girona").All() {
		if err != nil {
			return err
		}
		fmt.Println("from Girona:", c.Name)
	}

	// Esborrar.
	if err := clients.Delete(anna.ID); err != nil {
		return err
	}
	n, err := clients.By("").Count()
	if err != nil {
		return err
	}
	fmt.Println("left:", n)
	return nil
}
```

Escriu:

```text
new client: 1 Anna
from Girona: Anna
from Girona: Carla
left: 2
```

## Les peces

- **`DB`** és el fitxer obert. Obriu-lo un sol cop en començar el programa i
  compartiu-lo: el poden fer servir totes les goroutines alhora.
- **`Store[T]`** és una taula vista com una col·lecció d'estructures `T`. També es
  pot guardar en una variable i compartir.
- **`Query[T]`** és una consulta: surt de `By`, `Where` o `OrderBy`.
- **`Tx`** és una transacció, per quan diverses operacions han d'anar juntes.

Quan `Insert`, `Update` o `Delete` retornen sense error, les dades ja són al disc,
si no és que obriu el fitxer amb [`SyncEvery`](07-file.md#syncevery).

Següent: [Estructures i tags](02-structs.md).
