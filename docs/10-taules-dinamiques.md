# 10. Taules sense estructures

Si no coneixeu els camps en escriure el programa (per exemple, en una eina que obre
qualsevol fitxer), es pot treballar directament amb les taules. Un registre és una
llista de valors, en l'ordre dels camps.

**Per a un programa normal és millor `OpenStore`.** Les taules són les mateixes: es
poden fer servir totes dues maneres alhora. Però aquí no es crida el
[`Validate`](03-registres.md#validar-abans-de-desar) de cap estructura.

## Un exemple complet

```go
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "taules")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := goisam.Open(filepath.Join(dir, "taules.db"), nil)
	if err != nil {
		return err
	}
	defer db.Close()

	err = db.Update(func(tx *goisam.Tx) error {
		t, err := tx.CreateTable(goisam.Def{
			Name: "mesures",
			Fields: []goisam.Field{
				{Name: "id", Kind: goisam.Int64, Serial: true},
				{Name: "sensor", Kind: goisam.String},
				{Name: "graus", Kind: goisam.Float64, Nullable: true},
			},
			Key: []goisam.KeyField{{Name: "id"}},
			Indexes: []goisam.Index{
				{Name: "sensor", Fields: []goisam.KeyField{{Name: "sensor"}, {Name: "graus", Desc: true}}},
			},
		})
		if err != nil {
			return err
		}
		for _, fila := range [][]any{
			{nil, "cuina", 21.5}, // nil al serial: el número següent
			{nil, "cuina", 23.0},
			{nil, "balcó", 12.25},
			{nil, "cuina", nil},
		} {
			if err := t.Insert(fila...); err != nil {
				return err
			}
		}
		// Afegir un camp no reescriu cap registre.
		return t.AddField(goisam.Field{Name: "valid", Kind: goisam.Bool, Default: true})
	})
	if err != nil {
		return err
	}

	return db.View(func(tx *goisam.Tx) error {
		noms, err := tx.Tables()
		if err != nil {
			return err
		}
		for _, nom := range noms {
			t, err := tx.Table(nom)
			if err != nil {
				return err
			}
			fmt.Println(nom, t.Columns())
		}

		t, err := tx.Table("mesures")
		if err != nil {
			return err
		}
		c, err := t.Cursor("sensor")
		if err != nil {
			return err
		}
		for ok := c.Seek("cuina"); ok && c.Matches("cuina"); ok = c.Next() {
			fila, err := c.Row()
			if err != nil {
				return err
			}
			fmt.Println(fila...)
		}
		return c.Err()
	})
}
```

Escriu:

```text
mesures [id sensor graus valid]
2 cuina 23 true
1 cuina 21.5 true
4 cuina <nil> true
```

## Tipus

| `Kind` | Es llegeix com a |
|---|---|
| `Int64` | `int64` |
| `Uint64` | `uint64` |
| `Float64` | `float64` |
| `String` | `string` |
| `Bytes` | `[]byte` |
| `Bool` | `bool` |

Un `NULL` es llegeix com a `nil`. `Store` desa `time.Time` com a `Int64`, en
microsegons des de 1970, i els camps `json` com a `String`.

## Taules

`tx.Table(nom)` obre una taula i `tx.CreateTable(def)` la crea. Només valen dins de
la transacció. `tx.DropTable(nom)` l'esborra amb totes les dades,
tret que una altra hi faci referència.

| Mètode de `Table` | |
|---|---|
| `Insert`, `Update`, `Upsert` | Reben un valor per a cada camp, en ordre |
| `InsertSerial` | Com `Insert`, i retorna el número assignat |
| `Get`, `Delete` | Reben la clau primària |
| `DeleteAll` | Esborra diverses claus alhora, o cap |
| `Columns`, `Def` | Els noms dels camps, o la definició sencera |
| `AddField`, `DropField` | Afegir o treure un camp |
| `AddIndex`, `DropIndex` | Crear o esborrar un índex |
| `AddRef`, `DropRef` | Posar o treure una [referència](06-relacions.md#referències) |
| `LastSerial`, `AdvanceSerial` | Consultar o fer avançar la numeració |

`DropField` és l'única manera d'esborrar de debò un camp, perquè `OpenStore` no ho
fa mai. Fa córrer la posició dels camps que van darrere.

Per afegir un camp que no sigui `Nullable` cal donar-li un `Default`, que és el que
tindran els registres que ja hi ha.

Una referència es pot definir amb `Field.Ref` en crear la taula, si l'altra ja
existeix. Si es refereixen l'una a l'altra, creeu-les totes dues i feu `AddRef`
després. `Field.Cascade` és el `cascade` del tag.

## Cursors

`t.Cursor("índex")`, o `t.Cursor("")` per a la clau primària, recorre la taula en
ordre. Cal posicionar-lo abans de llegir:

| Mètode | Va a |
|---|---|
| `First`, `Last` | El primer o l'últim |
| `Next`, `Prev` | El següent o l'anterior |
| `Seek(v)` | El primer que coincideix amb `v` o va després |
| `SeekGT(v)` | El primer després de `v` |
| `SeekLE(v)` | L'últim que coincideix amb `v` o va abans |
| `SeekLT(v)` | L'últim abans de `v` |

Tots retornen `false` si no hi ha cap registre. Pot ser el final o un error: en
acabar el bucle, comproveu sempre `c.Err()`.

`Row` llegeix el registre i `Key` només la clau de l'índex, que és més ràpid. En un
camp de l'índex amb `KeyField.Text`, `Key` dona el text simplificat.

`Matches(v)` diu si el registre actual té aquests valors als primers camps de
l'índex.

Per cercar per prefix, l'últim valor ha de ser un `goisam.Prefix`:
`c.Seek(goisam.Prefix("An"))` i `c.Matches(goisam.Prefix("An"))`.
