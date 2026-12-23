# 2. Estructures i tags

[English](../en/02-structs.md) · **Català** · [Español](../es/02-structs.md)

Cada camp exportat de l'estructura és un camp de la taula. El tag diu com es diu
i què té d'especial:

```go
type Client struct {
	ID       int64     `goisam:"id,key,serial"`
	Name     string    `goisam:"name,index=city_name:2"`
	City     string    `goisam:"city,index,index=city_name:1"`
	TaxID    *string   `goisam:"taxid,unique"`
	Age      int       `goisam:"age"`
	Since    time.Time `goisam:"since,index:desc"`
	Zone     int       `goisam:"zone"`
	Inactive bool      `goisam:"inactive"`
	Notes    string    `goisam:"-"` // no es desa
}
```

El format és `goisam:"nom,opció,opció"`. Si no hi ha nom es fa servir el de Go, i
un camp sense tag també es desa. Una opció mal escrita dona un error en obrir la
taula, o sigui que les errades es veuen de seguida.

> Poseu sempre el nom al tag. Així podreu canviar el nom del camp a Go sense tocar
> les dades.

## Opcions

| Opció | Què fa |
|---|---|
| `key` | Forma part de la clau primària. Com a mínim n'hi ha d'haver un. |
| `serial` | Si val 0 en inserir, pren el número següent. |
| `index` | Té un índex que es diu com el camp. |
| `index=nom` | Forma part de l'índex `nom`. |
| `unique`, `unique=nom` | Com `index`, però sense valors repetits. |
| `index:text`, `unique:text` | L'índex no distingeix majúscules ni accents. |
| `was=nomvell` | El nom que tenia abans el camp. Vegeu [Canviar el nom d'un camp](#canviar-el-nom-dun-camp). |
| `json` | Es desa com a JSON, sigui del tipus que sigui. |
| `ref=taula` | Ha de ser la clau d'un registre d'aquella taula. Vegeu [Relacionar taules](06-relations.md#referències). |
| `ref=taula:cascade` | A més, si s'esborra aquell registre també s'esborra aquest. |

## Clau primària

Identifica cada registre i no es pot repetir. Pot ser de qualsevol tipus simple:

```go
type Product struct {
	Code string `goisam:"code,key"`
	Name string `goisam:"name"`
}
```

Pot tenir diversos camps. El número diu en quin ordre van:

```go
type Line struct {
	InvoiceID int64 `goisam:"invoice,key:1"`
	Num       int   `goisam:"num,key:2"`
	Amount    int64 `goisam:"amount"`
}
```

Els registres es desen ordenats per la clau primària. En aquest cas, totes les
línies d'una factura són juntes al disc i llegir-les és molt ràpid.

Un cop creada la taula, la clau primària no es pot canviar.

### Numeració automàtica

Amb `serial`, un camp `int` o `int64` que valgui 0 pren el número següent, i
`Insert` l'escriu a l'estructura. El primer és l'1. Els números dels registres
esborrats no es tornen a fer servir. Si hi poseu un número vosaltres, es respecta,
i la numeració continua a partir del més gran.

N'hi pot haver un per taula, i no cal que sigui la clau.

## Índexs

Sense índex, trobar un registre per un camp obliga a mirar-los tots. Amb índex, hi
va directament. A canvi, cada índex ocupa espai i fa una mica més lent escriure.

Un índex de **diversos camps** serveix per cercar pel primer, o pel primer i el
segon, però no només pel segon. L'índex `city_name` de més amunt dona els
clients d'una ciutat ordenats per nom:

```go
fromGirona, err := clients.By("city_name").Eq("Girona").Slice()
```

Amb `:desc`, l'ordre és de més gran a més petit. Es pot combinar amb la posició:
`index=date_amount:2:desc`.

Un índex `unique` impedeix repetits: inserir-ne un dona `ErrDuplicate`. Els `nil`
no compten com a repetits, i hi pot haver molts clients sense NIF.

### Índexs de text

Un índex normal compara els textos byte a byte: «Zoe» va abans que «anna», i «Àngels»,
després de totes dues. Amb `:text` no es distingeixen majúscules ni accents, ni en
ordenar ni en cercar:

```go
type Person struct {
	ID    int64  `goisam:"id,key,serial"`
	Name  string `goisam:"name,index:text"`
	Email string `goisam:"email,unique:text"`
}

people, err := goisam.OpenStore[Person](db, "people")
if err != nil {
	return err
}
found, err := people.By("name").Eq("angels").Slice() // també «Àngels» i «ÀNGELS»
```

- El registre conserva el text tal com l'heu escrit. Només canvia l'índex.
- Amb `unique:text`, `Anna@example.com` i `anna@example.com` són repetits.
- Es combina amb la resta: `index=city_name:2:text`, `index:desc:text`.
- `ç` és com `c`, `ñ` com `n`, i el punt volat de `l·l` no compta. Funciona amb els
  alfabets llatí, grec i ciríl·lic.
- Només serveix per a camps `string`, i no a la clau primària.

`goisam.Fold(text)` fa la mateixa simplificació, per si la voleu en un `Where` o un
`OrderBy`.

## Tipus

| Tipus de Go | Comentaris |
|---|---|
| `int`, `int8`... `int64`, `uint`... `uint64` | |
| `float32`, `float64` | Per a diners, feu servir enters (cèntims) |
| `string`, `bool`, `[]byte` | Un `[]byte` nil es llegeix com a buit |
| `time.Time` | Precisió de microsegons; sempre es llegeix en UTC |
| Tipus definits a partir d'aquests | `type State string`, `time.Duration`... |
| Un punter a qualsevol d'ells | Admet `nil` |
| Qualsevol altre, amb `json` | Llistes, mapes, estructures... |

### Valors que poden faltar

Un camp normal sempre té un valor: si no hi poseu res, `0` o `""`. Per distingir
«no ho sé» de «zero», feu servir un punter:

```go
taxID := "12345678Z"
err := clients.Insert(
	&Client{Name: "Anna", TaxID: &taxID},
	&Client{Name: "Biel"}, // TaxID és nil
)
```

Els `nil` s'ordenen abans que qualsevol altre valor. La clau primària no en pot
tenir.

### Llistes i estructures

Amb `json` es pot desar qualsevol cosa, però no s'hi pot posar cap índex:

```go
type Address struct {
	Street  string
	ZipCode string
}

type Contact struct {
	ID      int64    `goisam:"id,key,serial"`
	Phones  []string `goisam:"phones,json"`
	Address Address  `goisam:"address,json"`
}
```

Si heu de cercar dins d'una llista, és millor fer-ne una
[taula a part](06-relations.md).

### Camps comuns

Els camps d'una estructura incrustada compten com si fossin propis:

```go
type Audit struct {
	Created  time.Time `goisam:"created"`
	Modified time.Time `goisam:"modified"`
}

type Article struct {
	ID    int64  `goisam:"id,key,serial"`
	Title string `goisam:"title"`
	Audit
}
```

## Canviar l'estructura més endavant

No cal cap migració: `OpenStore` compara l'estructura amb la taula i l'adapta, en
una sola transacció. Si alguna cosa falla, la taula queda com estava.

| Canvi | Què passa |
|---|---|
| Afegir un camp | Els registres que ja hi ha hi tenen el valor zero, o `nil` si és un punter |
| Afegir, canviar o treure un índex | Es crea, es refà o s'esborra |
| Fer `unique` un camp amb repetits | `ErrDuplicate`: primer cal arreglar les dades |
| Afegir, canviar o treure un `ref` | Es comprova que tots els registres el compleixin; si no, `ErrNoRef` |
| Treure un camp | Les dades **es conserven** a la taula, i tornen si el torneu a posar. Si era `unique` o `ref`, [feu-ho en dos passos](#treure-un-camp-unique-o-ref) |
| Canviar el nom al tag | Amb [`was`](#canviar-el-nom-dun-camp), les dades es conserven. Sense, és com treure'n un i afegir-ne un altre: el nou surt buit |
| Canviar la mida d'un nombre (`int64` a `int8`) | La taula s'obre i no hi canvia res. [Els valors no es comproven](#canviar-la-mida-dun-nombre) |
| Canviar el tipus, si és punter, la clau primària o `serial` | `ErrSchema` |

Com que els camps que falten es conserven, un programa antic i un de nou poden
treballar amb el mateix fitxer sense perdre's dades l'un a l'altre. Però cada un,
en obrir la taula, hi posa els seus índexs i les seves referències.

### Canviar el nom d'un camp

Si només canvieu el nom a Go, no cal fer res: el que compta és el del tag. Per canviar el del
tag, escriviu-hi l'antic amb `was`:

```go
type Contact struct {
	ID    int64  `goisam:"id,key,serial"`
	Email string `goisam:"email,index,was=mail"` // abans era "mail"
}
```

En obrir la taula, el camp canvia de nom i conserva les dades. És instantani, per gran que
sigui la taula, i també serveix per a la clau primària i per als camps amb `serial`, `index`
o `ref`.

- **El `was` s'hi pot quedar per sempre.** Si la taula ja té el nom nou, no fa res. Així encara
  es pot obrir una còpia de seguretat o un fitxer de fa temps.
- Si ha tingut més d'un nom, poseu-los tots: `was=mail,was=address`.
- **Si ja heu obert la taula sense el `was`**, hi ha dos camps, i el nou és buit. El `was` ja no
  hi ajuda: copieu els valors com a l'apartat següent.
- Actualitzeu alhora tots els programes que facin servir el fitxer. Un d'antic no trobaria el
  camp, o el tornaria a crear, buit.

### Canviar el nom d'una taula

Amb [`OpenAll`](05-transactions.md#sense-with-openall), escriviu el nom antic amb `was` al tag
de la taula:

```go
type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  `goisam:"clients,was=customers"` // abans era "customers"
	Invoices *goisam.Store[Invoice] `goisam:"invoices"`
}
```

En obrir-la, la taula canvia de nom i conserva els registres i els índexs. És instantani, i
els `ref` de les altres taules que s'hi refereixen també canvien.

- **Actualitzeu el `ref` de les altres estructures** amb el nom nou: `ref=clients`.
- Com amb els camps, **el `was` s'hi pot quedar per sempre**, i es pot repetir.
- Amb `OpenStore` no hi ha `was`: canvieu-li el nom abans d'obrir-la, amb `tx.RenameTable` o
  amb [`goisam rename`](07-file.md#leina-goisam):

```go
err := db.Update(func(tx *goisam.Tx) error {
	return tx.RenameTable("customers", "clients")
})
```

### Treure un camp unique o ref

Com que la taula conserva el camp, també en conserva les condicions: els registres nous hi
tindrien tots el mateix valor buit, i el segon donaria `ErrDuplicate`; o `ErrNoRef`, amb un
`ref`. Primer traieu-ne només l'opció i obriu la taula una vegada. Després ja podeu treure el camp.

Si ja l'heu tret, torneu-lo a posar sense l'opció, obriu la taula i traieu-lo un altre cop. Amb
un punter no hi ha cap problema: el valor és `nil`.

### Canviar la mida d'un nombre

La taula només guarda si un nombre és enter, enter sense signe o amb decimals, no la seva mida.
Per això podeu canviar un `int8` per un `int64` sense fer res més. A l'inrevés també, però
`OpenStore` no llegeix tots els registres per veure si hi caben: és en llegir-ne un que no hi cap
que surt `ErrSchema`. El registre no es perd: torneu al tipus més gran i es podrà tornar a llegir.
Un `float32`, a més, arrodoneix els valors que llegeix.

Un `time.Time` es guarda com un enter, els microsegons des del 1970. Si canvieu un `int64` que
tenia segons per un `time.Time`, no hi ha cap error, però les dates surten malament: passeu les
dades a un camp nou.

El fitxer també apunta quins camps són dates, perquè l'[eina](07-file.md#leina-goisam) i altres
programes les mostrin com a tals. `OpenStore` ho fa sol, també als fitxers que ja existien.

### Passar dades a un camp nou

Per canviar el tipus d'un camp, afegiu-ne un de nou, copieu-hi els valors una vegada i
deixeu de fer servir l'antic:

```go
type Product struct {
	Code  string  `goisam:"code,key"`
	Price float64 `goisam:"price"` // l'antic, en euros
	Cents int64   `goisam:"cents"` // el nou
}

products, err := goisam.OpenStore[Product](db, "products")
if err != nil {
	return err
}
_, err = products.Where(func(p *Product) bool { return p.Cents == 0 }).
	Update(func(p *Product) { p.Cents = int64(math.Round(p.Price * 100)) })
```

Següent: [Desar i llegir registres](03-records.md).
