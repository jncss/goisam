# 7. El fitxer

[English](../en/07-file.md) · **Català** · [Español](../es/07-file.md)

Tota la base de dades és en un sol fitxer. El nom i l'extensió són els que vulgueu.

## Obrir i tancar

```go
db, err := goisam.Open("data.db", nil)
if err != nil {
	return err
}
defer db.Close()
```

Obriu-lo un cop en començar el programa. Obrir-lo i tancar-lo per a cada operació
és molt més lent.

Si el programa acaba sense cridar `Close`, o es talla de cop, no passa res: el
fitxer queda com a l'últim commit, i no cal cap recuperació.

## Opcions

```go
db, err := goisam.Open("data.db", &goisam.Options{
	MustExist:   true,
	BusyTimeout: time.Minute,
})
```

| Opció | Per defecte | Què fa |
|---|---|---|
| `MustExist` | `false` | Dona error si el fitxer, o [una taula](#mustexist), no existeix, en lloc de crear-lo |
| `ReadOnly` | `false` | L'obre només per llegir: el que hi escrigui dona `ErrReadOnly` |
| `Shared` | `false` | Permet que altres processos l'obrin alhora |
| `BusyTimeout` | 30 s | Quant espera un `Update` que n'acabi un altre (negatiu = sense límit) |
| `CachePages` | 32 MB | Pàgines que es guarden en memòria per llegir. Es posa en pàgines: amb les de 4 kB, 8192 |
| `TxPages` | 64 MB | Pàgines modificades que un `Update` té en memòria abans d'anar-les escrivint |
| `FileMode` | `0600` | Permisos en crear-lo |
| `PageSize` | 4096 | Mida de pàgina en crear-lo. Rarament cal tocar-la |
| `SyncEvery` | `0` | Els `Update` no esperen el disc: [hi arriben junts](#syncevery), com a molt al cap d'aquest temps, aproximadament |
| `Logger` | `nil` | On s'avisa del [que va lent](#logger), i de seguida si el disc falla |
| `SlowTx` | 1 s | Quant ha de trigar un `Update` o un `View` perquè s'avisi a `Logger` (negatiu = mai) |
| `NoSync` | `false` | No espera el disc. Només per a [tests](09-recipes.md#tests) |

Amb `NoSync`, un tall de corrent pot malmetre el fitxer sencer, no només perdre els
últims canvis.

Amb `ReadOnly`, el fitxer no es crea si no existeix, i res no hi pot escriure, ni per error.
Serveix per a una còpia de seguretat que heu restaurat, un fitxer en un disc on no es pot
escriure, o un programa que només consulta. `OpenStore` i `OpenAll` funcionen si les taules
ja encaixen amb les estructures. Sense `Shared`, ningú més pot obrir el fitxer mentrestant;
per llegir al costat d'un programa que hi escriu, afegiu-hi `Shared`. L'eina `goisam` l'obre
així per a `show`, `check`, `dump`, `compact` i `backup`.

### `MustExist`

Amb `MustExist` no es crea ni el fitxer ni les taules. Serveix per estar segurs que un fitxer és el
que espereu, com una còpia de seguretat que algú us acaba de donar:

```go
db, err := goisam.Open("restored.db", &goisam.Options{MustExist: true})
if err != nil {
	return err
}
defer db.Close()
shop, err := goisam.OpenAll[Shop](db)
if errors.Is(err, goisam.ErrNoTable) {
	return errors.New("this is not a database of the shop")
}
```

- Si falta una taula, `OpenStore` i `OpenAll` donen `ErrNoTable`, amb el nom, i no canvien res.
- Les taules que hi són [s'adapten](02-structs.md#canviar-lestructura-més-endavant) a les
  estructures com sempre, també amb `was`. Per no canviar res de res, feu servir `ReadOnly`.
- **Si més endavant afegiu una taula al programa, amb `MustExist` no es crearà.** El fitxer amb què
  el programa treballa cada dia, obriu-lo sense `MustExist`.
- `tx.CreateTable` i `db.Load` sí que creen taules.

### `SyncEvery`

Normalment cada `Update` espera que les seves dades siguin al disc. Amb `SyncEvery` torna de
seguida, i el que s'ha confirmat arriba junt al disc, com a molt al cap d'aquest temps,
aproximadament:

```go
db, err := goisam.Open("data.db", &goisam.Options{SyncEvery: 100 * time.Millisecond})
```

Amb canvis petits és unes 100 vegades més ràpid: aquí hi ha [les xifres](#velocitat). A canvi:

- **Si el programa mor o se'n va el corrent, es perden els últims canvis**: amb 100 ms, els de
  l'última dècima de segon, més o menys, i alguns més si el disc és lent.
- **El fitxer no es fa malbé.** Queda com després d'un dels `Update` anteriors, sencer: mai n'hi ha
  mig, ni cap sense els que hi havia abans.
- `Close` ho espera tot, i per això un programa que acaba bé no perd res. Assegureu-vos que es cridi
  també quan el programa s'atura amb un senyal.
- Els altres veuen cada canvi de seguida, abans que sigui al disc.
- El fitxer pot ocupar més, perquè el que hi ha al disc no es reutilitza fins a la vegada següent.
- Si el disc falla, els `Update` que ja havien tornat no se n'assabenten, però [`Logger`](#logger) sí. `Sync`, `Close` i els
  `Update` següents donen [`ErrFailed`](08-errors.md#problemes-amb-el-disc).
- Si s'escriuen 64 MB abans d'aquest temps, l'`Update` que hi arriba espera el disc.
- No es pot fer servir amb `Shared`. Amb `ReadOnly`, amb `NoSync` i en memòria no canvia res.

Per a un canvi que no es pot perdre, com un pagament, espereu amb `Sync`:

```go
if err := clients.Insert(&Client{Name: "Anna"}); err != nil {
	return err
}
if err := db.Sync(); err != nil { // ara és al disc, amb tot el que hi havia abans
	return err
}
```

### `Logger`

Amb un `Logger`, goisam escriu una línia per a cada `Update` o `View` que triga més de `SlowTx`,
també els que fan pel seu compte un `Store` o una consulta. Diu quina línia del vostre programa l'ha fet:

```go
db, err := goisam.Open("data.db", &goisam.Options{
	Logger: slog.Default(),
	SlowTx: 500 * time.Millisecond,
})
```

```text
WARN goisam: slow Update at=shop/web.go:88 total=901ms wait=0s run=901ms commit=0s
WARN goisam: slow Update at=shop/shop.go:243 total=907ms wait=901ms run=0s commit=6ms
```

En un `Update` també diu on ha anat el temps. Aquí el segon no era lent: esperava el primer.

| Si és alt | Vol dir | Què s'hi fa |
|---|---|---|
| `wait` | Un altre `Update` tenia el torn | Busqueu el que té el `run` alt, i feu-lo més curt |
| `run` | La vostra funció triga | Mireu amb [`Explain`](04-queries.md#consultes-lentes) si hi falta un índex |
| `commit` | El disc és lent, o hi ha molt per escriure | Agrupeu les escriptures, o [`SyncEvery`](#syncevery) |

- Si ha acabat amb un error, també hi és, a `err`.
- Un `View` que recorre una consulta inclou el que el vostre bucle fa amb cada registre.
- De `CheckContext`, `CopyTo` i `Backup` no s'avisa: ja s'espera que triguin.
- Si el disc falla, s'escriu un error de seguida. Amb `SyncEvery` és l'única manera de saber-ho
  abans del pròxim `Update`.
- El vostre gestor de `slog` no pot fer servir la mateixa base de dades.

[`DB.Stats`](12-reference.md#dbstats) compta el que s'ha fet des que es va obrir el fitxer: lectures,
escriptures, quant han esperat el torn (`TurnWait`) i el disc (`SyncTime`), i quantes han donat
`ErrBusy`. `OldestRead` descobreix un `View` que no acaba mai, i que fa créixer el fitxer. Per
veure-ho des de fora n'hi ha prou amb `expvar`:

```go
s := db.Stats()
if s.OldestRead > time.Minute {
	log.Printf("%d reads open, the oldest one for %v", s.OpenReads, s.OldestRead)
}
expvar.Publish("goisam", expvar.Func(func() any { return db.Stats() })) // in /debug/vars
```

## En memòria

`OpenMemory` crea una base de dades buida sense cap fitxer. Serveix per a
[tests](09-recipes.md#tests) i per a dades temporals on vulgueu cercar amb índexs:

```go
db, err := goisam.OpenMemory(nil)
if err != nil {
	return err
}
defer db.Close() // aquí es perden totes les dades
```

- Tot funciona igual: taules, índexs, transaccions i diverses goroutines alhora.
- Cada crida dona una base de dades diferent. Passeu `db` a qui l'hagi de fer servir.
- Ha de cabre tota a la memòria, i la memòria del que esborreu es reaprofita, però no es torna
  fins al `Close`.
- Per conservar-la, `CopyTo`, `Backup` i `Dump` la desen en un fitxer, com qualsevol altra.
- `Shared`, `ReadOnly` i `MustExist` necessiten un fitxer: amb ells retorna un error.

També pot començar amb dades. `RestoreMemory` obre una còpia de seguretat sense escriure res al
disc ni canviar la còpia. Serveix per consultar-la, o per provar alguna cosa amb dades reals:

```go
db, err := goisam.RestoreMemory("backups/data-20261231-235959Z.db.gz", nil)
```

I `db.Load` carrega el que ha escrit [`dump`](#leina-goisam), en aquesta base de dades o en
qualsevol altra que estigui oberta:

```go
f, err := os.Open("data.json")
if err != nil {
	return err
}
defer f.Close()
_, err = db.Load(f)
```

## Diversos processos

Normalment, si un altre procés té el fitxer obert, `Open` dona `ErrLocked`. Perquè
diversos processos el comparteixin, **tots** l'han d'obrir amb `Shared`:

```go
db, err := goisam.Open("data.db", &goisam.Options{Shared: true})
```

Tot funciona igual que amb diverses goroutines: hi escriu un procés alhora, i els
que llegeixen no esperen ningú. Si un procés mor a mitja escriptura, els altres
continuen des de l'últim commit.

- Funciona a Linux, macOS, Windows i BSD. A la resta de sistemes, `Open` dona `ErrNoShared`.
- Tots els processos han de ser a la mateixa màquina. No serveix en discos de xarxa.
- Apareix un fitxer `data.db-readers`. No l'esborreu mentre algun procés tingui la
  base de dades oberta. Si s'esborra, o es canvia el nom de la base de dades, mentre s'usa,
  `Open` dona `ErrLocked` fins que tots els processos la tanquin. Un enllaç simbòlic a la base
  de dades funciona; un enllaç dur, no.
- Cada transacció costa uns microsegons més.

## Còpies de seguretat

```go
name, err := db.Backup("backups", &goisam.BackupOptions{Keep: 30})
if err != nil {
	return err
}
fmt.Println("backup made:", name) // backups/data-20261231-235959Z.db.gz
```

`Backup` fa una còpia a la carpeta, **la comprova sencera**, la comprimeix amb gzip i
deixa només les 30 més noves. Amb `nil` en lloc de les opcions no n'esborra cap. No atura les escriptures, i la còpia és del moment
en què es crida. Amb un fitxer de 2 GB triga entre un i dos minuts.

- La carpeta ha d'existir. No la crea perquè, si fos en un disc que no està muntat, les
  còpies anirien a parar a un altre lloc sense avisar.
- La data del nom és en UTC.
- Amb `db.BackupContext` es pot aturar, per exemple quan el programa es tanca: llavors no hi ha
  còpia nova, i no se n'esborra cap. Amb `goisam backup`, premeu Ctrl-C.
- Mentre es fa, a la carpeta hi ha de cabre també la còpia sense comprimir.
- Si la còpia falla, no en queda res i les antigues no es toquen. Si l'error és
  `ErrCorrupt`, segurament el que està malmès és l'original: no n'esborreu cap còpia.
- Només esborra fitxers amb el nom d'aquesta base de dades. Si en teniu dues que es
  diuen igual, poseu-les en carpetes diferents.
- Una còpia al mateix disc no serveix de res si s'espatlla el disc.

Per fer-ne una cada dia, l'[exemple de la botiga](../../examples/shop/main.go) ho fa amb
la funció `makeBackups`. També hi ha l'ordre `goisam backup data.db backups 30`, per
posar-la al `cron`, però **si el programa és en marxa només funciona si obre el fitxer
amb `Shared`**.

`db.CopyTo(nom)` fa només la còpia, amb el nom que vulgueu i sense comprovar-la. No
sobreescriu mai cap fitxer.

**No copieu el fitxer amb `cp` mentre un programa hi escriu**: la còpia podria sortir
barrejada.

### Restaurar

Per tornar a una còpia, atureu tots els programes que facin servir el fitxer i, llavors:

```
mv data.db data-broken.db
goisam restore backups/data-20261231-235959Z.db.gz data.db
```

Des d'un programa, amb la base de dades tancada, és `goisam.Restore(backup, "data.db")`.
Comprova tota la còpia i no sobreescriu mai res: per això cal canviar abans el nom del
fitxer antic.

Per consultar una còpia sense tornar-hi, obriu-la [en memòria](#en-memòria) amb
`goisam.RestoreMemory`, o restaureu-la amb un altre nom. Com que és gzip,
també es pot descomprimir amb `gunzip`.

### Recuperar un fitxer malmès

Si hi ha una còpia de seguretat recent, gairebé sempre és millor restaurar-la. `recover` és per a quan
no n'hi ha cap, o per salvar el que s'hi va afegir després:

```
$ goisam recover data.db new.db
clients: 1498 records saved
  2 records are missing:
    id=41
    id=42
invoices: 9120 records saved
1 page cannot be read: 377
incomplete: new.db has all that could be saved
```

- No toca el fitxer malmès: n'escriu un de nou, amb els índexs nous, i el comprova. Guardeu el vell
  igualment. Cap programa no el pot tenir obert.
- Només es perden els registres que eren a les pàgines que no es poden llegir. Si la taula té índexs,
  diuen quins són; si no en té, diu entre quines claus n'hi podria haver més.
- El que no es pot llegir es busca tal com era abans de l'últim canvi del fitxer, i ho diu: aquests
  registres poden no estar al dia.
- Si es perd un registre al qual se'n refereixen d'altres, aquests es conserven i es treu el `ref` de la
  taula. Amb `OpenStore` o `OpenAll` caldrà arreglar-ho abans, perquè el tornarien a posar i donarien
  `ErrNoRef`.
- Si es fa malbé un valor gran, es perd tot el registre. Si el que es fa malbé és la definició d'una
  taula, es pot perdre tota la taula.
- Amb les dues pàgines meta malmeses, al començament del fitxer, no es pot recuperar res.

## Espai

El fitxer no s'encongeix quan esborreu registres: l'espai es reutilitza. Per
recuperar-lo, feu una còpia compacta amb `CopyTo` o amb `goisam compact`, i
substituïu l'original amb el programa aturat.

## L'eina `goisam`

```
go install github.com/jncss/goisam/cmd/goisam@latest
```

| Ordre | Què fa |
|---|---|
| `goisam show data.db` | Ensenya les taules: camps, índexs i quants registres |
| `goisam show data.db clients` | Ensenya els registres d'una taula, en columnes |
| `goisam check data.db` | Comprova tot el fitxer, i diu la versió del seu format |
| `goisam dump data.db` | Escriu totes les taules en JSON, un registre per línia |
| `goisam dump data.db clients` | Només una taula |
| `goisam load new.db data.json` | Carrega el que ha escrit `dump` |
| `goisam compact data.db new.db` | En fa una còpia sense espai lliure |
| `goisam drop data.db logs` | Elimina la taula `logs` amb tots els registres. No es pot desfer |
| `goisam clear data.db logs` | Esborra tots els registres de `logs`, i deixa la taula buida |
| `goisam rename data.db customers clients` | Canvia el nom d'una taula, i els `ref` que hi apunten |
| `goisam struct data.db` | Escriu les [estructures de Go](#generar-les-estructures) de les taules |
| `goisam backup data.db backups 30` | En fa una [còpia de seguretat](#còpies-de-seguretat) i conserva les 30 més noves |
| `goisam restore backups/data-….db.gz new.db` | [Recupera la base de dades](#restaurar) d'una còpia |
| `goisam recover data.db new.db` | [Salva el que pot](#recuperar-un-fitxer-malmès) d'un fitxer malmès |
| `goisam upgrade old.db new.db` | Converteix un fitxer de la [versió anterior del format](11-file-format.md#versions-del-format) |

### Veure les dades

```
$ goisam show data.db clients city=Vic
id  name         email              city
──  ───────────  ─────────────────  ────
 1  Anna Puig    anna@example.com   Vic
 3  Marta Serra  marta@example.com  Vic

2 records
```

| Per veure | |
|---|---|
| Les cinc últimes factures, des del final | `goisam show data.db invoices -r -n 5` |
| Les d'un dia | `goisam show data.db invoices date~2026-12-31` |
| Un registre sencer, sense escurçar res | `goisam show data.db clients id=2` |
| Els que contenen un text, sense mirar accents ni majúscules | `goisam show data.db clients name~puig` |
| Els que no tenen correu | `goisam show data.db clients email=NULL` |
| Tots, ordenats per un índex | `goisam show data.db clients -i name -n 0` |

- Si no es diu res més, n'ensenya 20.
- `camp=valor` fa servir un índex si n'hi ha cap que comenci pel camp. `camp~text` ha
  de mirar tots els registres.
- Si un valor té espais, poseu-ho entre cometes: `"name=Anna Puig"`.
- Les dates es desen com a nombres, i l'eina no sap quins camps ho són: per això cal
  `-t`. Surten en UTC.
- Només llegeix. Com les altres ordres, si un programa té el fitxer obert només
  funciona si l'obre amb `Shared`.

Per processar les dades amb un altre programa, feu servir `dump`.

### Exportar i importar

`load` crea el fitxer i les taules que faltin. Si una taula ja hi és, ha de tenir la
mateixa definició, i s'hi afegeixen els registres. Si hi ha cap error, diu a quina
línia és i no carrega res.

`dump` comença amb una línia `{"dump":{"format":1}}` i acaba amb una altra que diu quantes taules
i registres té, `{"end":{"tables":2,"records":358}}`. Si un fitxer s'ha tallat, `load` se n'adona
i no carrega res. Sense aquestes línies, com en un fitxer escrit a mà o per goisam 0.12 o
anterior, carrega tot el que hi ha. Un fitxer nou queda compacte, com el de `compact`.

Des d'un programa, són `db.Dump(w)` i `goisam.Load(path, r)`, o `db.Load(r)` si la base de dades
ja és oberta: vegeu
[la referència](12-reference.md#dbdump).

Per comprovar el fitxer des d'un programa hi ha `db.Check()`.

### Generar les estructures

Si tens un fitxer però no el programa que l'ha fet, `struct` escriu les estructures de Go de les
seves taules, amb les etiquetes que les fan, i l'estructura per a
[`OpenAll`](05-transactions.md#sense-with-openall):

```
$ goisam struct data.db > tables.go
```

```
// Client is a record of the table "clients".
type Client struct {
	ID    int64     `goisam:"id,key,serial"`
	Name  string    `goisam:"name,index:text"`
	City  *string   `goisam:"city,index"`
	Since time.Time `goisam:"since"`
}

// Data has all the tables. Open it with goisam.OpenAll[Data](db).
type Data struct {
	goisam.Tables[Data]
	Clients *goisam.Store[Client] `goisam:"clients"`
}
```

- Les estructures obren el fitxer sense canviar-hi res. Pots canviar el nom dels tipus i dels
  camps, però no les etiquetes.
- El fitxer no guarda quins eren els tipus de Go. Els enters són `int64` o `uint64`, i els
  decimals `float64`. Si tots els valors d'un text són JSON, escriu `json.RawMessage` amb `json`, i
  un comentari ho diu: reviseu-ho. Les dates estan apuntades al fitxer; si és d'abans de la 0.18 i
  cap programa no l'ha obert des de llavors, s'endevinen de la mateixa manera.
- `-typed` també escriu mètodes amb tipus, que el compilador comprova: `shop.Client(7)` en lloc
  de `shop.Clients.Get(7)`, `shop.ClientsByCity("Vic")`, `shop.InvoiceClient(&inv)` i
  `shop.ClientInvoices(7)` per a les referències, i constants amb els noms de les taules i dels
  índexs.
- `-package` dona el nom del paquet (`main`), i `-name` el de l'estructura amb totes les taules
  (el del fitxer: `Data` per a `data.db`).

## Velocitat

Cada commit espera que les dades siguin de debò al disc, i això costa uns
mil·lisegons. Tota la resta costa microsegons. Per tant, **agrupeu les
escriptures**, o feu servir [`SyncEvery`](#syncevery) si podeu perdre les últimes:

| Operació | Registres per segon |
|---|---|
| Inserir, 1 per commit | de 120 a 370 |
| El mateix, des de 8 i des de 32 [goroutines alhora](05-transactions.md#goroutines) | de 330 a 590, i de 1.700 a 1.900 |
| Inserir, 1 per commit, amb `SyncEvery` de 100 ms | 25.000 |
| Inserir, 100 per commit | 30.000 |
| Inserir, 200.000 en un commit | 440.000 |
| `Get` aleatori | 780.000 |
| Recórrer tota la taula | 3.900.000 |

Mesurat amb un SSD NVMe, registres petits i un índex. Per repetir-ho al vostre disc:
`TMPDIR=$HOME go test -run xxx -bench Disk .`

Altres consells:

- Per carregar milions de registres, feu un commit cada 10.000 o així: una
  transacció molt gran deixa tothom altre esperant per escriure.
- Moltes lectures seguides van millor dins d'un sol `View`.
- Cada índex fa més lentes les escriptures. No poseu els que no feu servir.
- Inserir en l'ordre de la clau primària, com passa amb `serial`, és més ràpid i
  ocupa menys.

## Fitxers grans

Mesurat amb clients, factures i línies, quatre índexs i escrivint uns 10.000
registres per commit:

| | 5 milions de registres | 25 milions |
|---|---|---|
| Mida del fitxer | 0,4 GB | 2 GB |
| Inserir, per registre, al final | 8 µs | 12 µs |
| `Get` aleatori | 2 µs | 4 µs |
| Trobar les 10 factures d'un client | 13 µs | 24 µs |
| Canviar un registre, amb el seu commit | 12 ms | 11 ms |
| Afegir un índex a 4 i a 20 milions de línies | 3 s | 16 s |
| `Check` | 12 s | 94 s |
| `CopyTo` | 4 s | 24 s |

Aquestes lectures surten de la memòria del sistema operatiu. La primera vegada, o si el
fitxer no hi cap, s'hi ha de sumar l'accés al disc: amb 25 milions, un `Get` trigava 24 µs.

- **La memòria no depèn del fitxer.** Amb 25 milions de registres, el programa en fa
  servir entre 50 i 90 MB. Un `Update` molt gran no n'omple més: quan ha modificat
  `TxPages` pàgines, les va escrivint al fitxer, i no es veuen fins que es confirma.
  Afegir un índex a 20 milions de registres va necessitar 270 MB.
- **Els esborrats molt grans sí que en necessiten**, perquè s'ha de saber tot el que
  ha de caure abans de començar: 560 MB per a 2,5 milions de registres. Amb menys
  memòria, feu-ho per trossos, per exemple amb `From` i `To`. És més lent, i si es
  talla a mitges, els trossos fets queden esborrats.
- Si us sobra memòria, apujar `TxPages` pot fer més ràpids els `Update` molt grans.
- Poseu els índexs des del principi, si ja sabeu que els voldreu.
- El fitxer no s'encongeix mai: l'espai esborrat es reutilitza. Amb molt d'espai
  lliure, cada commit és més lent; `goisam compact` ho arregla.
- `CachePages` ajuda si hi caben les dades que més feu servir: llegir una pàgina de la memòria
  del sistema operatiu costa prop d'1 µs. Amb un fitxer de 33 MB, buscar les 10 factures d'un
  client triga 22 µs amb 8 MB i 10 µs amb els 32 MB per defecte. Amb un fitxer de 2 GB no es
  nota. Go pot arribar a ocupar prop del doble d'aquesta memòria; per gastar-ne menys, abaixeu-la.

Per repetir-ho: `GOISAM_VOLUME=100000 TMPDIR=$HOME go test -run Volume -v -timeout 2h .`

Següent: [Errors i límits](08-errors.md).
