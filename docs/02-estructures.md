# 2. Estructures i tags

Cada camp exportat de l'estructura és un camp de la taula. El tag diu com es diu
i què té d'especial:

```go
type Client struct {
	ID     int64     `goisam:"id,key,serial"`
	Nom    string    `goisam:"nom,index=ciutat_nom:2"`
	Ciutat string    `goisam:"ciutat,index,index=ciutat_nom:1"`
	NIF    *string   `goisam:"nif,unique"`
	Edat   int       `goisam:"edat"`
	Alta   time.Time `goisam:"alta,index:desc"`
	Zona   int       `goisam:"zona"`
	Baixa  bool      `goisam:"baixa"`
	Notes  string    `goisam:"-"` // no es desa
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
| `json` | Es desa com a JSON, sigui del tipus que sigui. |
| `ref=taula` | Ha de ser la clau d'un registre d'aquella taula. Vegeu [Relacionar taules](06-relacions.md#referències). |
| `ref=taula:cascade` | A més, si s'esborra aquell registre també s'esborra aquest. |

## Clau primària

Identifica cada registre i no es pot repetir. Pot ser de qualsevol tipus simple:

```go
type Producte struct {
	Codi string `goisam:"codi,key"`
	Nom  string `goisam:"nom"`
}
```

Pot tenir diversos camps. El número diu en quin ordre van:

```go
type Linia struct {
	FacturaID int64 `goisam:"factura,key:1"`
	Num       int   `goisam:"num,key:2"`
	Import    int64 `goisam:"import"`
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
segon, però no només pel segon. L'índex `ciutat_nom` de més amunt dona els
clients d'una ciutat ordenats per nom:

```go
gironins, err := clients.By("ciutat_nom").Eq("Girona").Slice()
```

Amb `:desc`, l'ordre és de més gran a més petit. Es pot combinar amb la posició:
`index=data_import:2:desc`.

Un índex `unique` impedeix repetits: inserir-ne un dona `ErrDuplicate`. Els `nil`
no compten com a repetits, i hi pot haver molts clients sense NIF.

### Índexs de text

Un índex normal compara els textos byte a byte: «Zoe» va abans que «anna», i «Àngels»,
després de totes dues. Amb `:text` no es distingeixen majúscules ni accents, ni en
ordenar ni en cercar:

```go
type Persona struct {
	ID     int64  `goisam:"id,key,serial"`
	Nom    string `goisam:"nom,index:text"`
	Correu string `goisam:"correu,unique:text"`
}

gent, err := goisam.OpenStore[Persona](db, "gent")
if err != nil {
	return err
}
trobats, err := gent.By("nom").Eq("angels").Slice() // també «Àngels» i «ÀNGELS»
```

- El registre conserva el text tal com l'heu escrit. Només canvia l'índex.
- Amb `unique:text`, `Anna@exemple.cat` i `anna@exemple.cat` són repetits.
- Es combina amb la resta: `index=ciutat_nom:2:text`, `index:desc:text`.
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
| Tipus definits a partir d'aquests | `type Estat string`, `time.Duration`... |
| Un punter a qualsevol d'ells | Admet `nil` |
| Qualsevol altre, amb `json` | Llistes, mapes, estructures... |

### Valors que poden faltar

Un camp normal sempre té un valor: si no hi poseu res, `0` o `""`. Per distingir
«no ho sé» de «zero», feu servir un punter:

```go
nif := "12345678Z"
err := clients.Insert(
	&Client{Nom: "Anna", NIF: &nif},
	&Client{Nom: "Biel"}, // NIF és nil
)
```

Els `nil` s'ordenen abans que qualsevol altre valor. La clau primària no en pot
tenir.

### Llistes i estructures

Amb `json` es pot desar qualsevol cosa, però no s'hi pot posar cap índex:

```go
type Adreca struct {
	Carrer string
	CP     string
}

type Contacte struct {
	ID       int64    `goisam:"id,key,serial"`
	Telefons []string `goisam:"telefons,json"`
	Adreca   Adreca   `goisam:"adreca,json"`
}
```

Si heu de cercar dins d'una llista, és millor fer-ne una
[taula a part](06-relacions.md).

### Camps comuns

Els camps d'una estructura incrustada compten com si fossin propis:

```go
type Control struct {
	Creat     time.Time `goisam:"creat"`
	Modificat time.Time `goisam:"modificat"`
}

type Article struct {
	ID    int64  `goisam:"id,key,serial"`
	Titol string `goisam:"titol"`
	Control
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
| Treure un camp | Les dades **es conserven** a la taula, i tornen si el torneu a posar |
| Canviar el nom al tag | És com treure'n un i afegir-ne un altre: el nou surt buit |
| Canviar el tipus, si és punter, la clau primària o `serial` | `ErrSchema` |

Com que els camps que falten es conserven, un programa antic i un de nou poden
treballar amb el mateix fitxer sense perdre's dades l'un a l'altre. Però cada un,
en obrir la taula, hi posa els seus índexs i les seves referències.

### Passar dades a un camp nou

Per canviar el tipus d'un camp, o el nom sense perdre les dades, afegiu-ne un de
nou, copieu-hi els valors un cop i deixeu de fer servir l'antic:

```go
type Producte struct {
	Codi   string  `goisam:"codi,key"`
	Preu   float64 `goisam:"preu"`    // l'antic, en euros
	Centim int64   `goisam:"centims"` // el nou
}

productes, err := goisam.OpenStore[Producte](db, "productes")
if err != nil {
	return err
}
_, err = productes.Where(func(p *Producte) bool { return p.Centim == 0 }).
	Update(func(p *Producte) { p.Centim = int64(math.Round(p.Preu * 100)) })
```

Següent: [Desar i llegir registres](03-registres.md).
