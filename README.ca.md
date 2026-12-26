# goisam

[English](README.md) · **Català** · [Español](README.es.md)

Base de dades embeguda per a Go: taules amb índexs i transaccions en un sol
fitxer, sense servidor ni dependències. Les taules es defineixen amb
estructures de Go i tags.

```go
type Client struct {
	ID    int64   `goisam:"id,key,serial"`
	Name  string  `goisam:"name"`
	City  string  `goisam:"city,index"`
	TaxID *string `goisam:"taxid,unique"` // un punter admet nil
}

db, err := goisam.Open("data.db", nil)
defer db.Close()

clients, err := goisam.OpenStore[Client](db, "clients") // crea la taula, o l'adapta

anna := Client{Name: "Anna", City: "Girona"}
err = clients.Insert(&anna) // anna.ID ja té el número assignat

c, err := clients.Get(anna.ID)
c.City = "Vic"
err = clients.Update(&c)

for c, err := range clients.By("city").Eq("Girona").All() {
	fmt.Println(c.Name, err)
}

n, err := clients.Where(func(c *Client) bool { return c.TaxID == nil }).Delete()
```

## Què ofereix

- **Estructures amb tags**: claus compostes, numeració automàtica, índexs, valors
  únics, `nil`, JSON i [referències](docs/ca/06-relations.md#referències) entre taules. Si canvieu l'estructura, la taula s'adapta sola.
- **Taules llegides juntes** amb
  [`Join` i `JoinMany`](docs/ca/06-relations.md#llegir-dues-taules-juntes).
- **Validació**: un mètode `Validate` a l'estructura decideix què es pot desar.
- **Consultes** per índex, per rang, amb filtres i amb qualsevol ordre, i
  [sumes per grups](docs/ca/04-queries.md#sumar-i-agrupar). Els
  [índexs de text](docs/ca/02-structs.md#índexs-de-text) no distingeixen majúscules ni
  accents.
- **Transaccions**: es fa tot o res, i els que llegeixen no esperen mai els que
  escriuen. [`OpenAll`](docs/ca/05-transactions.md#sense-with-openall) hi posa totes les
  taules juntes, amb [un camp per a cada índex](docs/ca/05-transactions.md#un-camp-per-a-cada-índex) si
  voleu que el compilador en comprovi els noms.
- **Resistent als talls**: si el programa mor o se'n va la llum, hi ha tot el que
  s'havia confirmat. Es prova amb un simulador de talls de corrent.
- **Diversos processos** alhora sobre el mateix fitxer.
- També **[en memòria](docs/ca/07-file.md#en-memòria)**, sense fitxer, per a tests i dades temporals.
- **Còpies de seguretat** comprimides i comprovades, amb la base de dades en ús.
- **Avisa del que va lent**: amb un [`Logger`](docs/ca/07-file.md#logger), quina línia del vostre programa
  ha fet cada transacció lenta, i si esperava, treballava o desava.

## Quan és millor una altra cosa

- **Us cal SQL**, o han d'obrir el fitxer programes en altres llenguatges: feu servir SQLite, que
  també funciona [sense cgo](https://pkg.go.dev/modernc.org/sqlite).
- **Moltes escriptures petites per segon des d'una sola goroutine, cadascuna segura al disc abans de
  continuar.** En això SQLite és més ràpid. A la nostra màquina, amb un registre per transacció:
  - Esperant el disc cada vegada: goisam en fa de 130 a 150 per segon, i SQLite (`synchronous=FULL`), de
    250 a 420. Però si hi escriuen 8 goroutines alhora, goisam en fa 470, perquè
    [comparteixen l'espera](docs/ca/05-transactions.md#goroutines), i SQLite, unes 200.
    Aquí hi ha [totes les xifres](compare/README.md) (en anglès).
  - Sense esperar-lo: goisam, amb [`SyncEvery`](docs/ca/07-file.md#syncevery), en fa de 16.000 a 20.000,
    i SQLite (`synchronous=NORMAL`), més o menys les mateixes. A canvi, es poden perdre les últimes: en
    tots dos si se'n va la llum, i en goisam també si el programa mor.

  Si les podeu agrupar, 100 a cada transacció, goisam en fa 12.000 per segon esperant el disc.
- **Diverses màquines** han de fer servir les mateixes dades. goisam no té servidor ni rèpliques, i
  no funciona en unitats de xarxa: feu servir PostgreSQL, per exemple.
- **El fitxer ha d'estar xifrat.** goisam no ho fa: xifreu el disc, o els camps des del programa.

## Documentació

**[La guia](docs/ca/README.md)** ho explica tot amb exemples. Per començar:
[Primers passos](docs/ca/01-first-steps.md). Per trobar una funció concreta, la
[referència](docs/ca/12-reference.md) les té totes, amb un exemple de cadascuna.

Per modificar goisam mateix, [DESIGN.md](DESIGN.md) (en anglès) explica com és per dins.

A [examples/shop](examples/shop/README.ca.md) hi ha un programa sencer: una web de
clients i factures.

## Instal·lar-lo

```
go get github.com/jncss/goisam
```

Cal Go 1.26 o posterior: goisam funciona amb les dues últimes versions de Go, les mateixes que
manté Go.

També hi ha una [eina](docs/ca/07-file.md#leina-goisam) per
veure les dades, comprovar, exportar, importar, compactar, copiar, recuperar i convertir fitxers, esborrar taules o canviar-ne el nom, i escriure'n les estructures de Go:

```
go install github.com/jncss/goisam/cmd/goisam@latest
```

**Versió 0.19.** L'API és la prevista per a la 1.0, però fins llavors ella i el format del
fitxer encara poden canviar, si en fer-la servir surt algun problema. Cada canvi s'explica a les
[versions publicades](https://github.com/jncss/goisam/releases).

## Llicència

[MIT](LICENSE)
