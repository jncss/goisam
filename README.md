# goisam

Base de dades embeguda per a Go: taules amb índexs i transaccions en un sol
fitxer, sense servidor ni dependències. Les taules es defineixen amb
estructures de Go i tags.

```go
type Client struct {
	ID     int64   `goisam:"id,key,serial"`
	Nom    string  `goisam:"nom"`
	Ciutat string  `goisam:"ciutat,index"`
	NIF    *string `goisam:"nif,unique"`
}

db, err := goisam.Open("dades.db", nil)
defer db.Close()

clients, err := goisam.OpenStore[Client](db, "clients")

anna := Client{Nom: "Anna", Ciutat: "Girona"}
err = clients.Insert(&anna)            // anna.ID ja té el número assignat

c, err := clients.Get(anna.ID)         // goisam.ErrNotFound si no hi és
c.Ciutat = "Vic"
err = clients.Update(&c)
err = clients.Delete(c.ID)

for c, err := range clients.By("ciutat").Eq("Girona").All() {
	// ...
}
```

```
go get github.com/jncss/goisam
```

Cal Go 1.23 o posterior.

**És un projecte nou.** Mentre no hi hagi una versió 1.0, l'API i el format del
fitxer poden canviar. A Windows no es comprova que només un procés obri el
fitxer: ho ha de garantir el programa.

## Tags

`goisam:"nom,opcions"`. Sense nom, es fa servir el del camp; `goisam:"-"`
l'ignora.

| Opció | Significat |
|---|---|
| `key` | Clau primària. Obligatòria; pot tenir diversos camps. |
| `serial` | Si val 0 en inserir, pren el número següent. |
| `index`, `index=nom` | Índex. Amb el mateix nom a diversos camps, índex compost. |
| `unique`, `unique=nom` | Índex sense valors repetits (els `nil` no compten). |
| `json` | Es desa com a JSON: per a llistes, mapes, estructures... |

A `key`, `index` i `unique` s'hi pot afegir la posició dins la clau i `:desc`:
`index=ciutat_nom:2`, `key:desc`.

Tipus: enters, reals, `string`, `bool`, `[]byte`, `time.Time` (microsegons, en
UTC) i els definits a partir d'aquests. Un punter admet `nil`.

## Consultes

`By("índex")` segueix l'ordre d'un índex, i `By("")` el de la clau primària.

```go
q := clients.By("ciutat")
q.Eq("Girona")                  // exactament
q.From("G").To("R")             // rang, extrems inclosos
q.After("G").Before("R")        // rang, extrems exclosos
q.Reverse().Limit(10)           // els 10 últims

q.All()    // iterador
q.Slice()  // []Client
q.First()  // el primer, o ErrNotFound
q.Count()
```

Per filtrar o ordenar per qualsevol altra cosa, encara que no tingui índex:

```go
clients.Where(func(c *Client) bool { return strings.HasPrefix(c.Nom, "A") }).
	OrderBy(
		goisam.Desc(func(c *Client) string { return c.Ciutat }),
		goisam.Asc(func(c *Client) string { return c.Nom })).
	Limit(10).Slice()
```

`Where` llegeix tots els registres que no s'hagin descartat amb un índex, i
`OrderBy` els ha de llegir tots abans de donar el primer. Amb taules grans, és
millor acotar primer: `clients.By("ciutat").Eq("Girona").Where(...)`.

Una consulta també serveix per modificar o esborrar. Retornen quants registres
han tocat, i si hi ha un error no en toquen cap:

```go
n, err := clients.By("ciutat").Eq("Girona").Update(func(c *Client) { c.Zona = 17 })
n, err := clients.Where(func(c *Client) bool { return c.Baixa }).Delete()
```

`clients.By("").Delete()` buida la taula.

## Transaccions

Cada operació és una transacció. Per agrupar-ne diverses:

```go
err := db.Update(func(tx *goisam.Tx) error {
	clients := clients.With(tx)
	// ... si es retorna un error, no es desa res
})
```

**Dins d'un `Update`, feu servir sempre `With(tx)`.** Escriure-hi sense fer-ho
espera la mateixa transacció on és i acaba donant `ErrBusy` (per defecte, al cap
de 30 segons; es canvia amb `Options.BusyTimeout`). Llegir-hi sense fer-ho no veu
els canvis encara no confirmats.

Hi ha un sol escriptor alhora i tants lectors com calgui (`db.View`), que no es
bloquegen entre ells.

Un `db.View` llarg reté l'espai que alliberen les escriptures mentre dura: el
fitxer creix i els commits s'alenteixen. Convé que siguin curts.

## Diversos processos

Normalment només un procés pot tenir el fitxer obert, i els altres reben
`ErrLocked`. Perquè el comparteixin, tots l'han d'obrir amb `Shared`:

```go
db, err := goisam.Open("dades.db", &goisam.Options{Shared: true})
```

Tot funciona igual que dins d'un sol procés: un escriptor alhora entre tots, i
lectors que no bloquegen ningú. Si un procés mor a mitja escriptura, els altres
continuen des de l'últim commit. Cal tenir en compte que:

- De moment només és a Linux; a la resta dona `ErrNoShared`.
- Tots els processos han de ser a la mateixa màquina. No serveix per a discos de
  xarxa.
- Crea un fitxer `dades.db-readers`. **No l'esborreu mentre algun procés tingui
  la base de dades oberta.**
- Cada transacció costa uns microsegons més. Per fer moltes lectures seguides,
  val la pena agrupar-les en un `View`.

## Velocitat

Cada commit espera el disc, i és això el que mana: val la pena agrupar les
escriptures. Mesurat en un SSD NVMe i btrfs, registres petits i un índex:

| Operació | Registres per segon |
|---|---|
| Inserir, 1 per commit | 370 |
| Inserir, 100 per commit | 30.000 |
| Inserir, 200.000 en un commit | 440.000 |
| `Get` aleatori | 180.000 |
| Recórrer tota la taula | 2.800.000 |

Per repetir-ho: `TMPDIR=$HOME go test -run xxx -bench Disc .`

## Canvis a l'estructura

`OpenStore` adapta la taula: afegeix els camps nous (amb el valor zero als
registres que ja hi ha) i crea, refà o esborra índexs. Un camp que es treu de
l'estructura no s'esborra de la taula. Canviar un camp de nom equival a treure'l
i afegir-ne un de nou. Canviar-ne el tipus, o la clau primària, dona `ErrSchema`.

## Eina

```
go install github.com/jncss/goisam/cmd/goisam@latest
goisam check dades.db            # comprova el fitxer
goisam dump dades.db [taula]     # el bolca en JSON, un registre per línia
goisam load nou.db dades.json    # carrega el que ha escrit dump
goisam compact dades.db nou.db   # en fa una còpia sense espai lliure
```

`load` crea el fitxer i les taules que faltin. Si una taula ja existeix, ha de
tenir la mateixa definició i s'hi afegeixen els registres. Si hi ha cap error (un
duplicat, un camp mal escrit...) diu a quina línia és i no carrega res.

El fitxer no s'encongeix mai sol: l'espai dels registres esborrats es reutilitza.
Per recuperar-lo, `compact` escriu un fitxer nou sense tocar l'original. Des d'un
programa, `db.CopyTo("copia.db")` fa el mateix amb la base de dades en ús, i
serveix de còpia de seguretat.

Per treballar sense estructures hi ha `Tx.CreateTable`, `Table` i `Cursor`.

## Llicència

[MIT](LICENSE)
