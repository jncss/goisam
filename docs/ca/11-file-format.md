# 11. Arquitectura i format del fitxer

[English](../en/11-file-format.md) · **Català** · [Español](../es/11-file-format.md)

Com funciona goisam per dins i què vol dir cada byte del fitxer. No us cal res d'això per fer-lo
servir: és per a qui tingui curiositat, per a qui vulgui llegir el fitxer amb un altre programa, o
per a qui vulgui saber què en pot esperar. Per modificar el codi, vegeu també
[DESIGN.md](../../DESIGN.md) (en anglès).

## Les capes

Cada capa només coneix les de sota, i és un paquet de Go a part, a `internal/` llevat de
`goisam`: poden canviar sense avís, i no es poden importar des de fora.

```text
goisam     Store, Query, Tables, Tx
  table      catalog, tables, indexes, references
    record     a record  <-> bytes
    keyenc     a key     <-> bytes that sort
    btree      sorted key -> value trees
      pager      pages, transactions, checksums
        file       data.db
```

| Paquet | Què fa |
|---|---|
| `goisam` | Converteix les estructures en registres i a l'inrevés, i dona les consultes i les transaccions |
| `table` | Sap quines taules hi ha, en manté els índexs al dia i comprova els `unique` i els `ref` |
| `record` | Escriu els valors d'un registre en bytes |
| `keyenc` | Escriu una clau de manera que, comparant-ne els bytes, surti l'ordre dels valors |
| `btree` | Guarda parelles de clau i valor ordenades, en tants arbres com calgui |
| `pager` | Llegeix i escriu pàgines, i fa que cada transacció sigui tot o res |

Per exemple, `clients.Insert(&c)` fa això:

- `goisam` treu els valors de l'estructura, segons els tags.
- `table` comprova que no es repeteixi la clau primària ni cap valor `unique`, i que els `ref`
  existeixin.
- `record` i `keyenc` converteixen el registre i les seves claus en bytes.
- `btree` posa el registre a l'arbre de la taula, i una entrada al de cada índex.
- `pager` escriu les pàgines modificades i confirma la transacció.

## El fitxer

És una seqüència de pàgines de la mateixa mida, 4096 bytes si no se'n tria una altra en crear-lo:
una potència de 2 entre 512 i 65536. La pàgina `n` comença al byte `n × mida`. Aquest és el fitxer
de l'[exemple del final](#un-fitxer-de-debò):

```text
page      0       1       2       3       4       5       6       7       8
       +-------+-------+-------+-------+-------+-------+-------+-------+-------+
       | meta  | meta  | (old) | (old) | free  | table | index |catalog| (free)|
       | tx 2  | tx 1  |       |       | list  |clients| name  |       |       |
       +-------+-------+-------+-------+-------+-------+-------+-------+-------+
offset 0       4096    8192    12288   16384   20480   24576   28672   32768   36864
```

| Tipus de pàgina | Què hi ha |
|---|---|
| Meta | Les pàgines 0 i 1, sempre. És on comença tot |
| Fulla, interior i de desbordament | Els arbres: el catàleg, les taules i els índexs |
| Llista de lliures | Quines pàgines es poden tornar a fer servir |

Tots els números són **little-endian**, excepte a les [claus](#claus). Un número de pàgina ocupa 8
bytes, i 0 vol dir «cap». Totes les pàgines menys les meta comencen amb una suma de comprovació
CRC-32C (4 bytes) del número de pàgina, com a `u64`, seguit de la resta de la pàgina, i el byte 4
diu de quin tipus és la pàgina. Acaben amb el número de la transacció que les ha escrites (`u64`).
Si el disc retorna una altra cosa, o una pàgina diu que s'ha escrit després de la transacció que la
llegeix, llegir-la dona `ErrCorrupt`. Als fitxers de la versió 3, les pàgines no tenien la
transacció al final.

### Pàgines meta

| Byte | Camp | Tipus | Què és |
|---|---|---|---|
| 0 | marca | 8 bytes | `GOISAM`, 0 i 1 |
| 8 | versió | `u32` | Versió del format: 4 |
| 12 | mida de pàgina | `u32` | |
| 16 | transacció | `u64` | Número de l'última transacció confirmada |
| 24 | arrel | `u64` | Primera pàgina del catàleg |
| 32 | llista de lliures | `u64` | Primera pàgina de la llista de lliures |
| 40 | pàgines | `u64` | Quantes pàgines té el fitxer |
| 48 | lliures | `u64` | Pàgines que ja es poden tornar a fer servir (informatiu) |
| 56 | pendents | `u64` | Pàgines alliberades que encara no (informatiu) |
| 64 | pàgines de la llista | `u64` | Pàgines que ocupa la llista de lliures (informatiu) |
| 72 | comprovació | `u32` | CRC-32C dels 72 bytes anteriors |
| 76 | compat | `u64` | [Funcions](#funcions) que un goisam més antic pot ignorar |
| 84 | ro-compat | `u64` | Funcions amb què un goisam més antic només pot llegir |
| 92 | incompat | `u64` | Funcions sense les quals el fitxer no es pot llegir |
| 100 | versió de l'aplicació | `u64` | Per al programa; goisam la guarda i no la fa servir |
| 108 | | 32 bytes | Zeros, per al futur |
| 140 | comprovació | `u32` | CRC-32C dels bytes 76 a 139 |

N'hi ha dues perquè sempre n'hi hagi una de bona. La transacció `n` escriu la pàgina `n % 2`, i en
obrir el fitxer val la que sigui correcta i tingui el número de transacció més alt.

## Com es desa una transacció

goisam **no modifica mai una pàgina que es fa servir**. Per canviar un registre, en copia la fulla
a una pàgina lliure, canvia la còpia, i fa el mateix amb les pàgines de sobre fins a l'arrel. Les
antigues queden com estaven. En confirmar:

- Escriu les pàgines noves i la llista de lliures, i espera que siguin al disc (`fsync`).
- Escriu la pàgina meta que no es feia servir, que apunta a la nova arrel, i torna a esperar.

Escriure la pàgina meta és el moment en què la transacció existeix. Si se'n va la llum abans,
l'altra pàgina meta encara porta a l'estat anterior, que és intacte; si se'n va a mitges, la suma de
comprovació no quadra i es fa servir l'altra. Per això no hi ha cap registre d'operacions, ni cap
recuperació en obrir el fitxer.

Si diverses goroutines fan el commit alhora, aquests dos passos es fan un sol cop per a totes, i amb
[`SyncEvery`](07-file.md#syncevery), un sol cop per a totes les transaccions des de la vegada anterior. Mentrestant el fitxer en té les pàgines, però cap pàgina meta
no hi porta, i per això hi poden faltar números de transacció. El format és el mateix.

### Llegir mentre algú escriu

Qui llegeix es queda amb la pàgina meta del moment en què ha començat, i només segueix pàgines a
partir d'aquella. Com que ningú no les modifica, no li cal cap bloqueig: veu les dades tal com
eren, encara que mentrestant hi hagi mil transaccions.

Les pàgines que una transacció deixa de fer servir s'alliberen, però només es reutilitzen quan ja
no queda cap lector d'abans d'aquella transacció. Per això un `View` molt llarg fa créixer el fitxer.

### La llista de lliures

| Byte | Camp | Tipus | Què és |
|---|---|---|---|
| 0 | comprovació | `u32` | |
| 4 | tipus | `u8` | 4 = llista de lliures |
| 5 | | 3 bytes | Reservat |
| 8 | següent | `u64` | Pàgina següent de la llista |
| 16 | grups | `u32` | Quants grups hi ha en aquesta pàgina |
| 20 | | 4 bytes | Reservat |
| 24 | grups | | L'un darrere l'altre |

Cada grup té el número de la transacció que va alliberar les pàgines (`u64`), els bytes que venen
després (`u32`), i les pàgines com a trams de pàgines seguides: per a cadascun, quantes pàgines hi
ha entre el final de l'anterior i el seu començament, i quantes en té, tots dos com a `uvarint`.
Així els milers de pàgines que allibera un esborrat gran, que acostumen a ser seguides, ocupen pocs
bytes. La transacció 0 vol dir que ja no han d'esperar ningú.

## Els arbres

Tot és en arbres B+: parelles de clau i valor ordenades, on trobar-ne una vol dir llegir una pàgina
per cada nivell. Amb 25 milions de registres sol haver-hi uns 4 nivells. Hi ha un arbre per al
catàleg, un per a cada taula i un per a cada índex:

```text
meta.root -> catalog --+-> clients:  primary key -> record
                       |             index name  -> (nothing)
                       +-> invoices: primary key -> record
                                     index date  -> (nothing)
```

Els valors només són a les fulles. Les pàgines interiors diuen a quina pàgina cal continuar. Una
fulla no sap quina té al costat: si ho sabés, copiar-ne una obligaria a copiar-les totes.

### Fulles i pàgines interiors

```text
0        16                                                    4088 4096
+--------+-------+-------+-----  -----+--------+------+--------+----+
| header | slot0 | slot1 | -->    <-- | cell 1 | hole | cell 0 | tx |
+--------+-------+-------+-----  -----+--------+------+--------+----+
```

| Byte | Camp | Tipus | Què és |
|---|---|---|---|
| 0 | comprovació | `u32` | |
| 4 | tipus | `u8` | 1 = fulla, 2 = interior |
| 5 | | `u8` | Reservat |
| 6 | cel·les | `u16` | Quantes n'hi ha |
| 8 | inici | `u32` | On és el primer byte de les cel·les |
| 12 | en ús | `u32` | Bytes de les cel·les, sense els forats |
| 16 | posicions | `u16` cadascuna | On és cada cel·la, en l'ordre de les claus |
| 4088 | transacció | `u64` | La que ha escrit la pàgina. Les cel·les acaben abans |

Les cel·les s'escriuen des del final de la pàgina cap a l'inici, i les posicions a l'inrevés. Per
ordenar-les només es mouen les posicions. Una cel·la esborrada deixa un forat, que es recupera quan
fa falta l'espai.

| Cel·la | Què té |
|---|---|
| Fulla | Longitud de la clau (`u16`), longitud del valor (`u16`), clau i valor |
| Interior | Pàgina (`u64`), longitud de la clau (`u16`) i clau |

En una pàgina interior, cada cel·la porta a les claus iguals o més grans que la seva, fins a la de la
cel·la següent. La primera clau sempre és buida. No són claus senceres: només el tros del principi
que cal per distingir un costat de l'altre.

### Valors grans

Si la clau i el valor ocupen més d'un quart de pàgina més 32 bytes (1056 bytes amb pàgines de 4096),
el valor va a pàgines de desbordament. A la cel·la, el bit més alt de la longitud és 1, i en lloc del
valor hi ha la seva longitud total (`u32`) i la primera pàgina (`u64`).

| Byte | Camp | Tipus | Què és |
|---|---|---|---|
| 0 | comprovació | `u32` | |
| 4 | tipus | `u8` | 3 = desbordament |
| 5 | | 3 bytes | Reservat |
| 8 | següent | `u64` | Pàgina següent del mateix valor |
| 16 | dades | | Fins a la transacció, al final de la pàgina |

## El catàleg

És l'arbre on apunta la pàgina meta. La clau és el nom de la taula i el valor n'és la definició, en
JSON. La de l'exemple, amb salts de línia perquè es llegeixi bé, és:

```json
{
  "Name": "clients", "Version": 1,
  "Fields": [
    {"Name": "id", "Kind": 1, "Serial": true, "Added": 1},
    {"Name": "name", "Kind": 4, "Added": 1},
    {"Name": "city", "Kind": 4, "Nullable": true, "Added": 1}
  ],
  "Key": [{"Field": 0}],
  "Root": 5,
  "Indexes": [{"Name": "name", "Parts": [{"Field": 1, "Text": true}], "Root": 6}],
  "Serial": 2
}
```

| Camp | Què és |
|---|---|
| `Version` | Puja d'1 cada cop que s'afegeix o es treu un camp |
| `Kind` | 1 = int64, 2 = uint64, 3 = float64, 4 = string, 5 = bytes, 6 = bool |
| `Added`, `Dropped` | Des de quina versió hi ha el camp, i des de quina ja no hi és |
| `Default` | Valor per als registres d'abans del camp, escrit com un registre |
| `Ref`, `Cascade` | La taula a què es refereix, i si s'esborra amb ella |
| `Time` | Si un int64 és una data. Només informa: els valors no canvien |
| `Key`, `Parts` | Posicions dins de `Fields`, amb `Desc` i `Text` si en tenen |
| `Root` | Primera pàgina de l'arbre; 0 si és buit |
| `Unique` | Si l'índex no admet repetits |
| `Serial` | L'últim número assignat |

Les opcions que no hi són posades no s'escriuen. Els camps trets no s'esborren
mai de la llista. Així els registres antics encara es poden llegir, i afegir un camp no en reescriu
cap.

## Registres

El valor a l'arbre d'una taula és el registre sencer, també amb els camps de la clau primària:

| Part | Mida | Què és |
|---|---|---|
| versió | 2 bytes | La `Version` de la taula quan es va escriure |
| nuls | 1 bit per camp | 1 si és NULL. S'arrodoneix a bytes sencers; el camp 0 és el bit més baix |
| fixos | 8 bytes o 1 | Els camps int64, uint64, float64 (8 bytes) i bool (1), en ordre |
| finals | 4 bytes cadascun | On acaba cada camp string o bytes, comptat des de l'inici de les dades |
| dades | | Els textos i els bytes, l'un darrere l'altre |

Es llegeixen els camps que hi havia en aquella versió, en l'ordre de `Fields`. Un NULL també ocupa el
seu lloc, perquè es pugui calcular la posició de cada camp sense llegir els altres.

`Store` té alguns tipus propis: un `time.Time` és un int64 amb els microsegons des del 1970, i un
camp `json` és un string.

## Claus

Els arbres ordenen les claus comparant-ne els bytes, sense saber què són. Per això cada tipus
s'escriu de manera que l'ordre dels bytes sigui el dels valors:

| Tipus | Com s'escriu |
|---|---|
| uint64 | 8 bytes, big-endian |
| int64 | Igual, amb el bit de signe invertit: així els negatius van primer |
| float64 | Els seus bits IEEE, big-endian: si és negatiu, tots invertits; si no, només el signe |
| bool | Un byte: 0 o 1 |
| string, bytes | Els bytes tal com són, i 0 1 al final. Un 0 de dins s'escriu 0 255 |

- **Amb diversos camps**, es posen l'un darrere l'altre.
- **Amb `desc`**, s'inverteixen tots els bytes del camp.
- **Si pot ser NULL**, hi ha un byte abans: 0 per a NULL, que no té res més, i 1 per als
  altres.
- **Amb `text`**, el text es passa a minúscules i sense accents abans d'escriure'l.

A l'arbre d'una taula, la clau és la clau primària i el valor és el registre. Al d'un índex, la clau
són els camps de l'índex seguits de la clau primària, i no hi ha cap valor: per llegir el registre,
s'ha de buscar a la taula. Així dos registres de la mateixa ciutat tenen entrades
diferents.

## Un fitxer de debò

Aquest programa crea un fitxer amb dos clients i n'escriu alguns trossos:

```go
package main

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jncss/goisam"
)

type Client struct {
	ID   int64   `goisam:"id,key,serial"`
	Name string  `goisam:"name,index:text"`
	City *string `goisam:"city"`
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "format")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "data.db")
	db, err := goisam.Open(path, nil)
	if err != nil {
		return err
	}
	clients, err := goisam.OpenStore[Client](db, "clients")
	if err != nil {
		return err
	}
	vic := "Vic"
	if err := clients.Insert(&Client{Name: "Àngels", City: &vic}, &Client{Name: "Biel"}); err != nil {
		return err
	}
	if err := db.Close(); err != nil {
		return err
	}

	file, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	page := func(n int) []byte { return file[n*4096 : (n+1)*4096] }
	cell := func(page []byte, i int) []byte { // la cel·la i d'una pàgina: la seva posició diu on és
		at := binary.LittleEndian.Uint16(page[16+2*i:])
		key := binary.LittleEndian.Uint16(page[at:])
		value := binary.LittleEndian.Uint16(page[at+2:])
		return page[at : at+4+key+value]
	}
	fmt.Printf("meta\n%s", hex.Dump(page(0)[:144]))
	fmt.Printf("table, header and slots\n%s", hex.Dump(page(5)[:20]))
	fmt.Printf("table, record 2\n%s", hex.Dump(cell(page(5), 1)))
	fmt.Printf("index, first entry\n%s", hex.Dump(cell(page(6), 0)))
	return nil
}
```

```text
meta
00000000  47 4f 49 53 41 4d 00 01  04 00 00 00 00 10 00 00  |GOISAM..........|
00000010  02 00 00 00 00 00 00 00  07 00 00 00 00 00 00 00  |................|
00000020  04 00 00 00 00 00 00 00  09 00 00 00 00 00 00 00  |................|
00000030  02 00 00 00 00 00 00 00  01 00 00 00 00 00 00 00  |................|
00000040  01 00 00 00 00 00 00 00  a7 b9 4a 18 00 00 00 00  |..........J.....|
00000050  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
00000060  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
00000070  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|
00000080  00 00 00 00 00 00 00 00  00 00 00 00 67 eb c8 03  |............g...|
table, header and slots
00000000  7b 98 cd 14 01 00 02 00  ac 0f 00 00 4c 00 00 00  |{...........L...|
00000010  cf 0f ac 0f                                       |....|
table, record 2
00000000  08 00 17 00 80 00 00 00  00 00 00 02 01 00 04 02  |................|
00000010  00 00 00 00 00 00 00 04  00 00 00 04 00 00 00 42  |...............B|
00000020  69 65 6c                                          |iel|
index, first entry
00000000  10 00 00 00 61 6e 67 65  6c 73 00 01 80 00 00 00  |....angels......|
00000010  00 00 00 01                                       |....|
```

A la **pàgina meta** es poden llegir la marca, la versió 4, pàgines de 4096 bytes (`00 10 00 00`), la
transacció 2, l'arrel del catàleg a la pàgina 7, la llista de lliures a la 4, i 9 pàgines en total.
Han calgut dues transaccions: crear la taula i inserir. Després de la primera comprovació, les
funcions són totes zero, i els últims 4 bytes en són la comprovació.

La **pàgina 5** és una fulla (`01`) amb dues cel·les, que comencen a `0fac`. Les posicions diuen que la
primera, l'Àngels, és a `0fcf`, i la segona, en Biel, a `0fac`.

La cel·la del **registre 2** té una clau de 8 bytes i un valor de 23. Són:

| Bytes | Què són |
|---|---|
| `80 00 00 00 00 00 00 02` | La clau: 2, amb el bit de signe invertit |
| `01 00` | Versió 1 de la taula |
| `04` | NULL al camp 2, la ciutat |
| `02 00 00 00 00 00 00 00` | L'ID |
| `04 00 00 00` i `04 00 00 00` | El nom acaba a 4, i la ciutat, que és buida, també |
| `42 69 65 6c` | `Biel` |

L'**entrada de l'índex** té una clau de 16 bytes i cap valor: `angels`, simplificat perquè l'índex és
`text`, amb 0 1 al final, i la clau primària, 1.

## Mode compartit

Amb `Options.Shared` hi ha un altre fitxer, amb `-readers` al final del nom. No té cap dada, només qui
està llegint:

| Byte | Camp | Tipus | Què és |
|---|---|---|---|
| 0 | marca | 8 bytes | `GOISAMR` i 1 |
| 8 | llocs | `u64` cadascun | Un per a cada procés: la seva transacció més antiga més 1, o 0 si no llegeix |

Cada procés té bloquejat el seu lloc. Si mor, el sistema allibera el bloqueig, i els altres saben que
ja no compta.

## Què es pot esperar del format

- **Pot canviar fins a la versió 1.0**, però després no: vegeu [més avall](#versions-del-format).
- **És igual en tots els sistemes**: es pot copiar un fitxer de Linux a Windows, o d'una màquina de 64
  bits a una de 32.
- **No està xifrat.** Com es veu a l'exemple, els textos es poden llegir tal com són.
- **El que s'esborra no es neteja.** Pot quedar al fitxer fins que es torni a fer servir aquell espai.
  Una còpia feta amb `goisam compact` no té els registres esborrats.
- **No escriviu al fitxer amb un altre programa.** Per llegir-lo, ha d'estar tancat, o ha de ser una
  còpia feta amb `goisam compact`. Una còpia de seguretat és aquest mateix fitxer comprimit amb gzip.

### Versions del format

El número de les pàgines meta és la versió del format, i no té res a veure amb la de goisam:
de la 0.9.0 a la 0.13 escriuen la versió 3, i la 0.14 la versió 4. `goisam check` la mostra, i
`db.Stats().Format` la dona.

- **A partir de goisam 1.0, qualsevol 1.x obrirà els fitxers de la 1.0 i de les 1.x anteriors.**
  Un goisam més antic potser no podrà obrir els d'un de més nou.
- **Obrir un fitxer no el converteix mai** a una altra versió, i així els programes que ja el
  feien servir ho poden continuar fent.
- Si goisam no coneix la versió d'un fitxer, `Open` dona `ErrVersion` i no el toca. Si el número
  és més alt que el seu, cal actualitzar goisam.
- Un fitxer de la versió anterior, la 3, es converteix en un fitxer nou amb
  [`Upgrade`](12-reference.md#upgrade) o `goisam upgrade`. `Restore` i `goisam recover` també
  accepten còpies i fitxers de la versió 3, i els fan de la versió 4.

```
goisam upgrade old.db new.db
```

De versions més antigues, les dades es treuen amb l'eina del goisam antic, i es posen amb la nova:

```
old-goisam dump data.db > data.json
goisam load new.db data.json
```

### Funcions

El que un goisam afegeix al format a partir de la versió 4 va, quan es pot, en un bit de les
funcions de la pàgina meta, i no en una versió nova. Un goisam més antic que hi troba un bit que
no coneix:

- a **incompat**, refusa el fitxer amb `ErrVersion`;
- a **ro-compat**, només l'obre amb `ReadOnly`, i si no, dona `ErrVersion`;
- a **compat**, no en fa cas, i el conserva quan escriu.

Així una novetat que només fan servir alguns fitxers no fa illegibles els altres per als goisam més
antics. De moment no n'hi ha cap: tots els bits són zero.

Següent: [Referència](12-reference.md).
