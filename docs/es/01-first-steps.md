# 1. Primeros pasos

[English](../en/01-first-steps.md) · [Català](../ca/01-first-steps.md) · **Español**

## Instalarlo

Hace falta Go 1.26 o posterior.

```
go get github.com/jncss/goisam
```

## Un programa completo

Define una estructura, abre un fichero y ya puedes guardar datos en él:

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
	ID   int64  `goisam:"id,key,serial"` // clave primaria, numerada sola
	Name string `goisam:"name"`
	City string `goisam:"city,index"` // se podrá buscar deprisa
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "example") // para probar; normalmente, una ruta fija
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	// Abre el fichero, o lo crea si no existe.
	db, err := goisam.Open(filepath.Join(dir, "data.db"), nil)
	if err != nil {
		return err
	}
	defer db.Close()

	// Abre la tabla, o la crea a partir de la estructura.
	clients, err := goisam.OpenStore[Client](db, "clients")
	if err != nil {
		return err
	}

	// Insertar: el número asignado queda en anna.ID.
	anna := Client{Name: "Anna", City: "Girona"}
	if err := clients.Insert(&anna); err != nil {
		return err
	}
	if err := clients.Insert(&Client{Name: "Biel", City: "Reus"}, &Client{Name: "Carla", City: "Girona"}); err != nil {
		return err
	}
	fmt.Println("new client:", anna.ID, anna.Name)

	// Leer por clave primaria y modificar.
	biel, err := clients.Get(2)
	if err != nil {
		return err
	}
	biel.City = "Vic"
	if err := clients.Update(&biel); err != nil {
		return err
	}

	// Buscar por un índice.
	for c, err := range clients.By("city").Eq("Girona").All() {
		if err != nil {
			return err
		}
		fmt.Println("from Girona:", c.Name)
	}

	// Borrar.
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

Escribe:

```text
new client: 1 Anna
from Girona: Anna
from Girona: Carla
left: 2
```

## Las piezas

- **`DB`** es el fichero abierto. Ábrelo una sola vez al empezar el programa y
  compártelo: lo pueden usar todas las goroutines a la vez.
- **`Store[T]`** es una tabla vista como una colección de estructuras `T`. También se
  puede guardar en una variable y compartir.
- **`Query[T]`** es una consulta: sale de `By`, `Where` u `OrderBy`.
- **`Tx`** es una transacción, para cuando varias operaciones tienen que ir juntas.

Cuando `Insert`, `Update` o `Delete` terminan sin error, los datos ya están en el disco,
salvo que abras el fichero con [`SyncEvery`](07-file.md#syncevery).

Siguiente: [Estructuras y tags](02-structs.md).
