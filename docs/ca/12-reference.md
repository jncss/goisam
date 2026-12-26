# 12. Referència

[English](../en/12-reference.md) · **Català** · [Español](../es/12-reference.md)

Totes les funcions i tipus del paquet, cadascun amb un exemple. Les altres pàgines expliquen com fer-los
servir junts; aquesta és per trobar-ne un de concret.

Als exemples, `db` és una base de dades oberta, `clients`, `invoices` i `lines` són `Store` de les
estructures `Client`, `Invoice` i `Line`, `shop` és una estructura amb totes les taules, com a
[`OpenAll`](#openall), i `ctx` és un `context.Context`.

## Índex

**[La base de dades](#la-base-de-dades)**

| Funció | Què fa |
|---|---|
| [`Open`](#open) | Obre el fitxer, o el crea si no existeix. |
| [`OpenMemory`](#openmemory) | Crea una base de dades buida en memòria, sense cap fitxer. |
| [`Options`](#options) | Com s'obre el fitxer: memòria cau, permisos, `Shared` per a diversos processos, `ReadOnly`... |
| [`DB.Update`](#dbupdate) | Executa `f` en una transacció d'escriptura. |
| [`DB.View`](#dbview) | Executa `f` en una transacció de lectura: tot el que llegeix és del mateix moment. |
| [`DB.UpdateContext`](#dbupdatecontext) | Un `Update` que s'atura quan s'acaba `ctx`: mentre espera el torn, mentre llegeix i abans del commit. |
| [`DB.ViewContext`](#dbviewcontext) | Un `View` les consultes del qual s'aturen quan s'acaba `ctx`. |
| [`Tx.Context`](#txcontext) | El context d'`UpdateContext` o `ViewContext`, o `context.Background()`. |
| [`DB.Close`](#dbclose) | Tanca el fitxer. |
| [`DB.Check`](#dbcheck) | Llegeix tot el fitxer i el comprova: sumes de control, estructura i índexs. |
| [`DB.CheckContext`](#dbcheckcontext) | Un `DB.Check` que s'atura quan s'acaba `ctx`. |
| [`DB.Sync`](#dbsync) | Amb `SyncEvery`, espera que tot sigui al disc. |
| [`DB.Stats`](#dbstats) | Comptadors interns: pàgines, espai lliure, memòria cau, versió del format... |
| [`DB.CopyTo`](#dbcopyto) | Copia la base de dades a un fitxer nou i compacte, mentre es fa servir. |
| [`DB.CopyToContext`](#dbcopytocontext) | Un `DB.CopyTo` que s'atura quan s'acaba `ctx`. |
| [`DB.Backup`](#dbbackup) | Fa una còpia de seguretat comprimida i comprovada en una carpeta. |
| [`DB.BackupContext`](#dbbackupcontext) | Un `DB.Backup` que s'atura quan s'acaba `ctx`. |
| [`BackupOptions`](#backupoptions) | Opcions de `Backup`: `Keep` és quantes còpies de la base de dades cal conservar, comptant-hi la nova; les més velles s'esborren (0 = cap). |
| [`Restore`](#restore) | Crea una base de dades a partir d'una còpia de seguretat. |
| [`RestoreContext`](#restorecontext) | Un `Restore` que s'atura quan s'acaba `ctx`. |
| [`RestoreMemory`](#restorememory) | Obre una còpia de seguretat en memòria, sense escriure cap fitxer. |
| [`Upgrade`](#upgrade) | Converteix un fitxer de la versió anterior del format en un de nou. |
| [`UpgradeContext`](#upgradecontext) | Un `Upgrade` que s'atura quan s'acaba `ctx`. |
| [`DB.Dump`](#dbdump) | Escriu les taules en JSON, un objecte per línia, mentre la base de dades es fa servir. |
| [`Load`](#load) | Carrega el que escriu `Dump`, en una base de dades nova o en una que ja existeix. |
| [`DB.Load`](#dbload) | Carrega el que escriu `Dump` en aquesta base de dades, mentre es fa servir. |
| [`LoadStats`](#loadstats) | Què ha carregat `Load`: taules i registres. |

**[Taules amb estructures](#taules-amb-estructures)**

| Funció | Què fa |
|---|---|
| [`OpenStore`](#openstore) | Obre una taula per desar-hi estructures `T`, i la crea o l'adapta a `T`. |
| [`OpenAll`](#openall) | Obre totes les taules d'una estructura que inclou `Tables`, en una sola transacció. |
| [`Tables.Update`](#tablesupdate) | Com `DB.Update`, però `f` rep les taules ja dins de la transacció. |
| [`Tables.View`](#tablesview) | Com `DB.View`, amb les taules ja dins de la transacció. |
| [`Tables.UpdateContext`](#tablesupdatecontext) | `Tables.Update` amb un context, com `DB.UpdateContext`. |
| [`Tables.ViewContext`](#tablesviewcontext) | `Tables.View` amb un context, com `DB.ViewContext`. |
| [`Tables.With`](#tableswith) | Les taules lligades a una transacció que ja és oberta. |
| [`Store.With`](#storewith) | La mateixa taula lligada a una transacció. |
| [`Validator`](#validator) | Si l'estructura té aquest mètode, es crida abans de desar cada registre. |

**[Registres](#registres)**

| Funció | Què fa |
|---|---|
| [`Store.Insert`](#storeinsert) | Afegeix registres, tots o cap. |
| [`Store.Get`](#storeget) | El registre amb aquesta clau primària, o `ErrNotFound`. |
| [`Store.Exists`](#storeexists) | Si hi ha un registre amb aquesta clau primària, sense llegir-lo. |
| [`Store.Update`](#storeupdate) | Substitueix els registres que tenen la mateixa clau primària, o dona `ErrNotFound`. |
| [`Store.Modify`](#storemodify) | Llegeix un registre, el canvia amb `f` i el desa, sense que ningú el pugui canviar entremig. |
| [`Store.Upsert`](#storeupsert) | Substitueix els registres que ja hi són i insereix els altres. |
| [`Store.Delete`](#storedelete) | Esborra el registre amb aquesta clau primària. |
| [`Store.Clear`](#storeclear) | Esborra tots els registres alhora, sense llegir-los, i per això no necessita memòria. |

**[Consultes](#consultes)**

| Funció | Què fa |
|---|---|
| [`Store.All`](#storeall) | Recorre tots els registres en l'ordre de la clau primària. |
| [`Store.By`](#storeby) | Comença una consulta en l'ordre d'un índex. |
| [`Store.Where`](#storewhere) | Comença una consulta amb els registres que compleixen `f`. |
| [`Store.OrderBy`](#storeorderby) | Comença una consulta amb tots els registres, ordenats en memòria. |
| [`Query.Eq`](#queryeq) | Els registres amb aquests valors als primers camps de l'índex. |
| [`Query.Prefix`](#queryprefix) | Els registres amb una cadena que comença com l'últim valor. |
| [`Query.From`](#queryfrom) | A partir d'aquests valors, inclosos. |
| [`Query.To`](#queryto) | Fins a aquests valors, inclosos. |
| [`Query.After`](#queryafter) | Després d'aquests valors, sense incloure'ls. |
| [`Query.Before`](#querybefore) | Abans d'aquests valors, sense incloure'ls. |
| [`Query.AfterRecord`](#queryafterrecord) | Els registres que van després de `rec` en l'ordre de la consulta. |
| [`Query.Where`](#querywhere) | Dels registres de la consulta, els que compleixen `f`. |
| [`Query.OrderBy`](#queryorderby) | Ordena els registres en memòria. |
| [`Asc`](#asc) | Una comparació per a `OrderBy`, de menor a major. |
| [`Desc`](#desc) | Una comparació per a `OrderBy`, de major a menor. |
| [`Fold`](#fold) | En minúscules i sense accents, com fan els índexs `text`. |
| [`Query.Reverse`](#queryreverse) | Inverteix l'ordre dels resultats. |
| [`Query.Limit`](#querylimit) | Com a molt `n` registres, els primers després de filtrar i ordenar. |
| [`Query.WithContext`](#querywithcontext) | Fa que la consulta s'aturi, amb `ctx.Err()`, quan s'acaba `ctx`. |
| [`Query.All`](#queryall) | Recorre els registres de la consulta. |
| [`Query.Slice`](#queryslice) | Tots els registres de la consulta, en un slice. |
| [`Query.First`](#queryfirst) | El primer registre de la consulta, o `ErrNotFound`. |
| [`Query.Count`](#querycount) | Quants registres té la consulta. |
| [`Query.Keys`](#querykeys) | Els valors de l'índex seguits dels de la clau primària, sense llegir els registres, que és més ràpid. |
| [`Query.Explain`](#queryexplain) | Executa la consulta i diu quants registres ha llegit i retornat. |
| [`Plan.String`](#planstring) | El resultat d'`Explain` en una línia. |
| [`Query.Update`](#queryupdate) | Canvia tots els registres de la consulta amb `f`, en una transacció. |
| [`Query.Delete`](#querydelete) | Esborra tots els registres de la consulta, o cap. |

**[Totals](#totals)**

| Funció | Què fa |
|---|---|
| [`Sum`](#sum) | Suma un valor de cada registre. |
| [`Summarize`](#summarize) | Com `Sum`, i a més quants n'hi ha, el menor, el major i la mitjana (`Mean`). |
| [`Summary.Mean`](#summarymean) | La mitjana d'un `Summary`, o 0 si no hi ha cap registre. |
| [`GroupBy`](#groupby) | Un `Summary` per a cada valor de `key`. |
| [`CountBy`](#countby) | Quants registres hi ha per a cada valor de `key`. |

**[Relacions](#relacions)**

| Funció | Què fa |
|---|---|
| [`Join`](#join) | Cada registre de la consulta amb aquell a què es refereix el seu camp `ref`. |
| [`JoinMany`](#joinmany) | Cada registre de la consulta amb tots els de `from` que s'hi refereixen. |

**[Taules sense estructures](#taules-sense-estructures)**

| Funció | Què fa |
|---|---|
| [`Tx.CreateTable`](#txcreatetable) | Crea una taula buida a partir d'un `Def`, amb els seus `Field`, `Key` i `Index`. |
| [`Tx.Table`](#txtable) | Obre una taula, o dona `ErrNoTable`. |
| [`Tx.Tables`](#txtables) | Els noms de totes les taules, ordenats. |
| [`Tx.DropTable`](#txdroptable) | Elimina una taula amb totes les dades. |
| [`Tx.RenameTable`](#txrenametable) | Canvia el nom d'una taula sense tocar-ne les dades. |
| [`MaxName`](#maxname) | La llargada màxima, en bytes, del nom d'una taula, d'un camp o d'un índex. |
| [`Table.Insert`](#tableinsert) | Afegeix un registre. |
| [`Table.InsertSerial`](#tableinsertserial) | Com `Insert`, i retorna el número que ha agafat el camp `Serial`. |
| [`Table.Get`](#tableget) | El registre amb aquesta clau primària, o `ErrNotFound`. |
| [`Table.Update`](#tableupdate) | Substitueix el registre amb la mateixa clau primària, o dona `ErrNotFound`. |
| [`Table.Upsert`](#tableupsert) | Insereix el registre o substitueix el que té la mateixa clau primària. |
| [`Table.Delete`](#tabledelete) | Esborra el registre amb aquesta clau primària, o dona `ErrNotFound`. |
| [`Table.DeleteAll`](#tabledeleteall) | Esborra diversos registres alhora, o cap. |
| [`Table.Clear`](#tableclear) | Esborra tots els registres alhora, sense llegir-los. |
| [`Table.Columns`](#tablecolumns) | Els noms dels camps, en l'ordre dels registres. |
| [`Table.Def`](#tabledef) | Tota la definició: camps, clau i índexs. |
| [`Table.AddField`](#tableaddfield) | Afegeix un camp al final, sense reescriure cap registre. |
| [`Table.DropField`](#tabledropfield) | Treu un camp que no és a cap clau. |
| [`Table.RenameField`](#tablerenamefield) | Canvia el nom d'un camp sense tocar les dades. |
| [`Table.AddIndex`](#tableaddindex) | Crea un índex i l'omple. |
| [`Table.DropIndex`](#tabledropindex) | Elimina un índex. |
| [`Table.RenameIndex`](#tablerenameindex) | Canvia el nom d'un índex, sense refer-lo. |
| [`Table.AddRef`](#tableaddref) | Fa que un camp hagi de tenir la clau primària d'un registre de `target`. |
| [`Table.DropRef`](#tabledropref) | Treu la referència d'un camp. |
| [`Table.SetTime`](#tablesettime) | Diu si un camp `Int64` és una data. |
| [`Table.LastSerial`](#tablelastserial) | L'últim número del camp `Serial`, o 0. |
| [`Table.AdvanceSerial`](#tableadvanceserial) | Fa que la numeració continuï després de `n`. |
| [`Table.Cursor`](#tablecursor) | Un cursor sobre un índex (`""` = clau primària), sense posició. |

**[Cursors](#cursors)**

| Funció | Què fa |
|---|---|
| [`Cursor.First`](#cursorfirst) | Va al primer registre. |
| [`Cursor.Last`](#cursorlast) | Va a l'últim registre. |
| [`Cursor.Next`](#cursornext) | Passa al registre següent. |
| [`Cursor.Prev`](#cursorprev) | Passa al registre anterior. |
| [`Cursor.Seek`](#cursorseek) | Va al primer registre que coincideix amb `vals` o que va després. |
| [`Cursor.SeekGT`](#cursorseekgt) | Va al primer registre després de tots els que coincideixen amb `vals`. |
| [`Cursor.SeekLE`](#cursorseekle) | Va a l'últim registre que coincideix amb `vals` o que va abans. |
| [`Cursor.SeekLT`](#cursorseeklt) | Va a l'últim registre abans de tots els que coincideixen amb `vals`. |
| [`Cursor.Valid`](#cursorvalid) | Si el cursor és sobre un registre. |
| [`Cursor.Row`](#cursorrow) | Llegeix el registre actual. |
| [`Cursor.Key`](#cursorkey) | Els valors de la clau actual sense llegir el registre, que és més ràpid. |
| [`Cursor.Matches`](#cursormatches) | Si els primers camps de la clau actual són exactament `vals`. |
| [`Cursor.Compare`](#cursorcompare) | Compara la clau actual amb `vals`: negatiu si va abans, 0 si coincideix i positiu si va després. |
| [`Cursor.Err`](#cursorerr) | L'error de l'última operació. |
| [`Prefix`](#prefix) | El començament d'una cadena, per cercar amb un cursor. |

**[Errors](#errors)**

| Funció | Què fa |
|---|---|
| [`ConflictError`](#conflicterror) | Amb `ErrDuplicate`, `ErrNoRef` i `ErrInUse`, quina taula i quins camps ho han causat. |

## La base de dades

S'explica a [El fitxer](07-file.md) i a [Transaccions](05-transactions.md).

### `Open`

`func Open(path string, opts *Options) (*DB, error)`

Obre el fitxer, o el crea si no existeix. Amb `nil`, les opcions per defecte.

```go
db, err := goisam.Open("data.db", nil)
if err != nil {
	return err
}
defer db.Close()
```

### `OpenMemory`

`func OpenMemory(opts *Options) (*DB, error)`

Crea una base de dades buida en memòria, sense cap fitxer. `Close` perd totes les dades. Vegeu
[En memòria](07-file.md#en-memòria).

```go
db, err := goisam.OpenMemory(nil)
if err != nil {
	return err
}
defer db.Close() // aquí es perden les dades
```

### `Options`

`type Options struct`

Com s'obre el fitxer: memòria cau, permisos, `Shared` per a diversos processos, `ReadOnly`... Els camps són a [Opcions](07-file.md#opcions).

```go
db, err := goisam.Open("data.db", &goisam.Options{
	MustExist:   true,        // no creïs ni el fitxer ni les taules
	Shared:      true,        // altres processos també el poden obrir
	BusyTimeout: time.Minute, // quant espera Update el seu torn
})
```

### `DB.Update`

`func (db *DB) Update(f func(tx *Tx) error) error`

Executa `f` en una transacció d'escriptura. Si `f` retorna un error, no es desa res. Els `Store` s'hi fan servir amb `With`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	clients, invoices := clients.With(tx), invoices.With(tx)
	c := Client{Name: "Anna"}
	if err := clients.Insert(&c); err != nil {
		return err // no se'n desa cap
	}
	return invoices.Insert(&Invoice{ClientID: c.ID, Total: 1200})
})
```

### `DB.View`

`func (db *DB) View(f func(tx *Tx) error) error`

Executa `f` en una transacció de lectura: tot el que llegeix és del mateix moment.

```go
err := db.View(func(tx *goisam.Tx) error {
	n, err := clients.With(tx).By("").Count()
	if err != nil {
		return err
	}
	total, err := goisam.Sum(invoices.With(tx).By(""), func(i *Invoice) int64 { return i.Total })
	fmt.Println(n, total)
	return err
})
```

### `DB.UpdateContext`

`func (db *DB) UpdateContext(ctx context.Context, f func(tx *Tx) error) error`

Un `Update` que s'atura quan s'acaba `ctx`: mentre espera el torn, mentre llegeix i abans del commit. Llavors no desa res i retorna `ctx.Err()`.

```go
err := db.UpdateContext(ctx, func(tx *goisam.Tx) error {
	return clients.With(tx).Insert(&Client{Name: "Anna"})
})
if errors.Is(err, context.Canceled) {
	return nil // no s'ha desat res
}
```

### `DB.ViewContext`

`func (db *DB) ViewContext(ctx context.Context, f func(tx *Tx) error) error`

Un `View` les consultes del qual s'aturen quan s'acaba `ctx`.

```go
err := db.ViewContext(ctx, func(tx *goisam.Tx) error {
	list, err := invoices.With(tx).By("client").Eq(7).Slice()
	fmt.Println(len(list))
	return err
})
```

### `Tx.Context`

`func (tx *Tx) Context() context.Context`

El context d'`UpdateContext` o `ViewContext`, o `context.Background()`.

```go
err := db.UpdateContext(ctx, func(tx *goisam.Tx) error {
	req, err := http.NewRequestWithContext(tx.Context(), "GET", "http://localhost/", nil)
	fmt.Println(req, err)
	return err
})
```

### `DB.Close`

`func (db *DB) Close() error`

Tanca el fitxer. Espera que acabi l'`Update` en curs i, amb [`SyncEvery`](07-file.md#syncevery), que tot sigui al disc.

```go
if err := db.Close(); err != nil {
	return err
}
```

### `DB.Check`

`func (db *DB) Check() error`

Llegeix tot el fitxer i el comprova: sumes de control, estructura i índexs. No atura les escriptures.

```go
if err := db.Check(); errors.Is(err, goisam.ErrCorrupt) {
	log.Println("the file is damaged:", err)
}
```

### `DB.CheckContext`

`func (db *DB) CheckContext(ctx context.Context) error`

Com [`DB.Check`](#dbcheck), però s'atura amb `ctx.Err()` quan s'acaba `ctx`.

```go
err := db.CheckContext(ctx)
```

### `DB.Sync`

`func (db *DB) Sync() error`

Espera que tot el que s'ha confirmat abans sigui al disc. Només cal amb [`SyncEvery`](07-file.md#syncevery): sense, cada `Update` ja espera. Dins d'un `Update`, no inclou el que ha fet aquest.

```go
if err := clients.Insert(&Client{Name: "Anna"}); err != nil {
	return err
}
if err := db.Sync(); err != nil { // ara és al disc
	return err
}
```

### `DB.Stats`

`func (db *DB) Stats() Stats`

Comptadors interns: pàgines, espai lliure, memòria cau, versió del format... I [el que s'ha fet](07-file.md#logger) des que es va obrir el fitxer: lectures, escriptures, esperes.

```go
s := db.Stats()
fmt.Println(s.NumPages*uint64(s.PageSize), "bytes,", s.FreePages, "free pages")
```

### `DB.CopyTo`

`func (db *DB) CopyTo(path string) error`

Copia la base de dades a un fitxer nou i compacte, mentre es fa servir. No sobreescriu mai cap fitxer.

```go
err := db.CopyTo("compact.db")
```

### `DB.CopyToContext`

`func (db *DB) CopyToContext(ctx context.Context, path string) error`

Com [`DB.CopyTo`](#dbcopyto), però s'atura amb `ctx.Err()` quan s'acaba `ctx`, i no deixa cap fitxer.

```go
err := db.CopyToContext(ctx, "compact.db")
```

### `DB.Backup`

`func (db *DB) Backup(dir string, opts *BackupOptions) (string, error)`

Fa una còpia de seguretat comprimida i comprovada en una carpeta. `opts` pot ser `nil`.

```go
name, err := db.Backup("backups", nil)
if err != nil {
	return err
}
fmt.Println(name) // backups/data-20261231-235959Z.db.gz
```

### `DB.BackupContext`

`func (db *DB) BackupContext(ctx context.Context, dir string, opts *BackupOptions) (string, error)`

Com [`DB.Backup`](#dbbackup), però s'atura amb `ctx.Err()` quan s'acaba `ctx`, no deixa cap fitxer i no esborra cap còpia antiga.

```go
name, err := db.BackupContext(ctx, "backups", nil)
if err != nil {
	return err
}
fmt.Println(name)
```

### `BackupOptions`

`type BackupOptions struct`

Opcions de `Backup`: `Keep` és quantes còpies de la base de dades cal conservar, comptant-hi la nova; les més velles s'esborren (0 = cap).

```go
name, err := db.Backup("backups", &goisam.BackupOptions{Keep: 30})
```

### `Restore`

`func Restore(backup, path string) error`

Crea una base de dades a partir d'una còpia de seguretat. La comprova tota i no sobreescriu mai res. Una còpia de la versió anterior del format la converteix, com fa `Upgrade`.

```go
err := goisam.Restore("backups/data-20261231-235959Z.db.gz", "data.db")
```

### `RestoreContext`

`func RestoreContext(ctx context.Context, backup, path string) error`

Com [`Restore`](#restore), però s'atura amb `ctx.Err()` quan s'acaba `ctx`, i no deixa cap fitxer.

```go
err := goisam.RestoreContext(ctx, "backups/data-20261231-235959Z.db.gz", "data.db")
```

### `RestoreMemory`

`func RestoreMemory(backup string, opts *Options) (*DB, error)`

Obre una còpia de seguretat en memòria, sense escriure cap fitxer. Accepta i comprova el mateix que `Restore`. El que s'hi canvia es perd amb `Close`, i la còpia queda com estava. Vegeu [En memòria](07-file.md#en-memòria).

```go
db, err := goisam.RestoreMemory("backups/data-20261231-235959Z.db.gz", nil)
if err != nil {
	return err
}
defer db.Close() // la còpia no es modifica
```

### `Upgrade`

`func Upgrade(from, to string) error`

Converteix un fitxer de la versió anterior del format, que `Open` refusa amb `ErrVersion`, en un fitxer nou amb la d'ara. No toca el vell, i comprova el nou abans de donar-li el nom.

```go
if _, err := goisam.Open("data.db", nil); errors.Is(err, goisam.ErrVersion) {
	err = goisam.Upgrade("data.db", "data-new.db")
}
```

### `UpgradeContext`

`func UpgradeContext(ctx context.Context, from, to string) error`

Com [`Upgrade`](#upgrade), però s'atura amb `ctx.Err()` quan s'acaba `ctx`, i no deixa cap fitxer.

```go
err := goisam.UpgradeContext(ctx, "data.db", "data-new.db")
```

### `DB.Dump`

`func (db *DB) Dump(w io.Writer, tables ...string) error`

Escriu les taules en JSON, un objecte per línia, mentre la base de dades es fa servir. Sense noms, totes. L'última línia diu quantes taules i registres hi ha, perquè `Load` s'adoni si s'ha tallat. A diferència d'una còpia de seguretat, no depèn del format del fitxer.

```go
f, err := os.Create("data.json")
if err != nil {
	return err
}
defer f.Close()
err = db.Dump(f)
```

### `Load`

`func Load(path string, r io.Reader) (LoadStats, error)`

Carrega el que escriu `Dump`. Si `path` no existeix el crea; si existeix, hi afegeix les taules i els registres. Tot o res. Un dump tallat no es carrega.

```go
f, err := os.Open("data.json")
if err != nil {
	return err
}
defer f.Close()
st, err := goisam.Load("new.db", f)
```

### `DB.Load`

`func (db *DB) Load(r io.Reader) (LoadStats, error)`

Carrega el que escriu `Dump` en aquesta base de dades, mentre es fa servir. Hi afegeix les taules i els registres, tot o res. Ningú més pot escriure fins que acaba. Si la vostra estructura no és exactament la del dump, carregueu primer i crideu `OpenStore` després.

```go
f, err := os.Open("data.json")
if err != nil {
	return err
}
defer f.Close()
st, err := db.Load(f)
```

### `LoadStats`

`type LoadStats struct`

Què ha carregat `Load`: taules i registres.

```go
st, err := goisam.Load("new.db", os.Stdin)
if err != nil {
	return err
}
fmt.Println(st.Tables, "tables,", st.Records, "records")
```

## Taules amb estructures

S'explica a [Estructures i tags](02-structs.md) i a [Transaccions](05-transactions.md).

### `OpenStore`

`func OpenStore[T any](db *DB, name string) (*Store[T], error)`

Obre una taula per desar-hi estructures `T`, i la crea o l'adapta a `T`. Amb [`MustExist`](07-file.md#mustexist) no la crea: `ErrNoTable`. Els tags són a [Estructures i tags](02-structs.md).

```go
clients, err := goisam.OpenStore[Client](db, "clients")
if err != nil {
	return err
}
```

### `OpenAll`

`func OpenAll[T any](db *DB) (*T, error)`

Obre totes les taules d'una estructura que inclou `Tables`, en una sola transacció. Amb [`MustExist`](07-file.md#mustexist), si en falta alguna, `ErrNoTable`. També omple els [camps `Query`](05-transactions.md#un-camp-per-a-cada-índex), un per a cada índex.

```go
type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  `goisam:"clients"`
	Invoices *goisam.Store[Invoice] `goisam:"invoices"`
}

shop, err := goisam.OpenAll[Shop](db)
if err != nil {
	return err
}
err = shop.Clients.Insert(&Client{Name: "Anna"})
```

### `Tables.Update`

`func (g *Tables[T]) Update(f func(*T) error) error`

Com `DB.Update`, però `f` rep les taules ja dins de la transacció. Dins d'una altra transacció, continua en aquella.

```go
err := shop.Update(func(s *Shop) error {
	c := Client{Name: "Anna"}
	if err := s.Clients.Insert(&c); err != nil {
		return err
	}
	return s.Invoices.Insert(&Invoice{ClientID: c.ID})
})
```

### `Tables.View`

`func (g *Tables[T]) View(f func(*T) error) error`

Com `DB.View`, amb les taules ja dins de la transacció.

```go
err := shop.View(func(s *Shop) error {
	n, err := s.Invoices.By("client").Eq(7).Count()
	fmt.Println(n)
	return err
})
```

### `Tables.UpdateContext`

`func (g *Tables[T]) UpdateContext(ctx context.Context, f func(*T) error) error`

`Tables.Update` amb un context, com `DB.UpdateContext`.

```go
err := shop.UpdateContext(ctx, func(s *Shop) error {
	return s.Clients.Insert(&Client{Name: "Anna"})
})
```

### `Tables.ViewContext`

`func (g *Tables[T]) ViewContext(ctx context.Context, f func(*T) error) error`

`Tables.View` amb un context, com `DB.ViewContext`.

```go
err := shop.ViewContext(ctx, func(s *Shop) error {
	n, err := s.Clients.By("").Count()
	fmt.Println(n)
	return err
})
```

### `Tables.With`

`func (g *Tables[T]) With(tx *Tx) *T`

Les taules lligades a una transacció que ja és oberta.

```go
err := db.Update(func(tx *goisam.Tx) error {
	s := shop.With(tx)
	return s.Clients.Delete(7)
})
```

### `Store.With`

`func (s *Store[T]) With(tx *Tx) *Store[T]`

La mateixa taula lligada a una transacció. Dins d'un `Update`, sense això dona `ErrNeedWith`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	return clients.With(tx).Modify(func(c *Client) { c.Zone = 2 }, 7)
})
```

### `Validator`

`type Validator interface{ Validate() error }`

Si l'estructura té aquest mètode, es crida abans de desar cada registre. El seu error també és `ErrInvalid`.

```go
type Product struct {
	Code  string `goisam:"code,key"`
	Price int64  `goisam:"price"`
}

func (p *Product) Validate() error {
	p.Code = strings.TrimSpace(p.Code) // també pot arreglar el registre
	if p.Price < 0 {
		return errors.New("the price cannot be negative")
	}
	return nil
}
```

## Registres

S'explica a [Desar i llegir registres](03-records.md).

### `Store.Insert`

`func (s *Store[T]) Insert(recs ...*T) error`

Afegeix registres, tots o cap. Omple els camps `serial`.

```go
anna, biel := Client{Name: "Anna"}, Client{Name: "Biel"}
if err := clients.Insert(&anna, &biel); errors.Is(err, goisam.ErrDuplicate) {
	return err
}
fmt.Println(anna.ID, biel.ID) // els números que els han tocat
```

### `Store.Get`

`func (s *Store[T]) Get(key ...any) (T, error)`

El registre amb aquesta clau primària, o `ErrNotFound`.

```go
c, err := clients.Get(7)
if errors.Is(err, goisam.ErrNotFound) {
	fmt.Println("there is no client 7")
}
l, err := lines.Get(invoiceID, 1) // una clau de dos camps
```

### `Store.Exists`

`func (s *Store[T]) Exists(key ...any) (bool, error)`

Si hi ha un registre amb aquesta clau primària, sense llegir-lo.

```go
ok, err := clients.Exists(7)
```

### `Store.Update`

`func (s *Store[T]) Update(recs ...*T) error`

Substitueix els registres que tenen la mateixa clau primària, o dona `ErrNotFound`.

```go
c, err := clients.Get(7)
if err != nil {
	return err
}
c.City = "Vic"
err = clients.Update(&c)
```

### `Store.Modify`

`func (s *Store[T]) Modify(f func(*T), key ...any) error`

Llegeix un registre, el canvia amb `f` i el desa, sense que ningú el pugui canviar entremig.

```go
err := clients.Modify(func(c *Client) { c.Age++ }, 7)
```

### `Store.Upsert`

`func (s *Store[T]) Upsert(recs ...*T) error`

Substitueix els registres que ja hi són i insereix els altres.

```go
err := clients.Upsert(&Client{ID: 7, Name: "Anna"})
```

### `Store.Delete`

`func (s *Store[T]) Delete(key ...any) error`

Esborra el registre amb aquesta clau primària. Amb referències pot donar `ErrInUse`, o esborrar-ne d'altres en cascada.

```go
err := clients.Delete(7)
if errors.Is(err, goisam.ErrInUse) {
	fmt.Println("client 7 has invoices")
}
```

### `Store.Clear`

`func (s *Store[T]) Clear() error`

Esborra tots els registres alhora, sense llegir-los, i per això no necessita memòria. Els índexs i la numeració es conserven. Si registres d'una altra taula s'hi refereixen, `ErrInUse`.

```go
err := lines.Clear()
```

## Consultes

S'explica a [Consultes](04-queries.md). Una `Query` no llegeix res fins que es crida `All`, `Slice`, `First` o `Count`, i els seus mètodes en retornen una còpia.

### `Store.All`

`func (s *Store[T]) All() iter.Seq2[T, error]`

Recorre tots els registres en l'ordre de la clau primària.

```go
for c, err := range clients.All() {
	if err != nil {
		return err
	}
	fmt.Println(c.Name)
}
```

### `Store.By`

`func (s *Store[T]) By(index string) Query[T]`

Comença una consulta en l'ordre d'un índex. `""` és la clau primària.

```go
q := clients.By("city").Eq("Girona")
```

### `Store.Where`

`func (s *Store[T]) Where(f func(*T) bool) Query[T]`

Comença una consulta amb els registres que compleixen `f`. Els llegeix tots: vegeu `Query.Where`.

```go
young, err := clients.Where(func(c *Client) bool { return c.Age < 30 }).Slice()
```

### `Store.OrderBy`

`func (s *Store[T]) OrderBy(cmps ...func(a, b *T) int) Query[T]`

Comença una consulta amb tots els registres, ordenats en memòria.

```go
oldest, err := clients.OrderBy(goisam.Desc(func(c *Client) int { return c.Age })).Limit(10).Slice()
```

### `Query.Eq`

`func (q Query[T]) Eq(vals ...any) Query[T]`

Els registres amb aquests valors als primers camps de l'índex.

```go
q := clients.By("city_name").Eq("Girona", "Anna")
noTaxID := clients.By("taxid").Eq(nil) // els que són nil
```

### `Query.Prefix`

`func (q Query[T]) Prefix(vals ...any) Query[T]`

Els registres amb una cadena que comença com l'últim valor. Els altres han de ser iguals, com a `Eq`.

```go
q := clients.By("city_name").Prefix("Girona", "An")
```

### `Query.From`

`func (q Query[T]) From(vals ...any) Query[T]`

A partir d'aquests valors, inclosos.

```go
q := invoices.By("").From(100) // el 100 i els següents
```

### `Query.To`

`func (q Query[T]) To(vals ...any) Query[T]`

Fins a aquests valors, inclosos.

```go
q := invoices.By("").To(100) // fins al 100
```

### `Query.After`

`func (q Query[T]) After(vals ...any) Query[T]`

Després d'aquests valors, sense incloure'ls.

```go
q := invoices.By("").After(100) // del 101 endavant
```

### `Query.Before`

`func (q Query[T]) Before(vals ...any) Query[T]`

Abans d'aquests valors, sense incloure'ls.

```go
q := invoices.By("").Before(100) // fins al 99
```

### `Query.AfterRecord`

`func (q Query[T]) AfterRecord(rec *T) Query[T]`

Els registres que van després de `rec` en l'ordre de la consulta. Serveix per a la [paginació](09-recipes.md); `nil` és la primera pàgina.

```go
var last *Invoice // l'últim de la pàgina anterior
page, err := invoices.By("").Reverse().AfterRecord(last).Limit(20).Slice()
```

### `Query.Where`

`func (q Query[T]) Where(f func(*T) bool) Query[T]`

Dels registres de la consulta, els que compleixen `f`. Els llegeix tots: primer acoteu-los amb un índex.

```go
q := clients.By("city").Eq("Vic").Where(func(c *Client) bool { return !c.Inactive })
```

### `Query.OrderBy`

`func (q Query[T]) OrderBy(cmps ...func(a, b *T) int) Query[T]`

Ordena els registres en memòria. Cada funció desfà els empats de l'anterior.

```go
q := clients.By("city").Eq("Vic").OrderBy(
	goisam.Desc(func(c *Client) int { return c.Age }),
	goisam.Asc(func(c *Client) string { return c.Name }))
```

### `Asc`

`func Asc[T any, K cmp.Ordered](key func(*T) K) func(a, b *T) int`

Una comparació per a `OrderBy`, de menor a major.

```go
byName := goisam.Asc(func(c *Client) string { return c.Name })
q := clients.OrderBy(byName)
```

### `Desc`

`func Desc[T any, K cmp.Ordered](key func(*T) K) func(a, b *T) int`

Una comparació per a `OrderBy`, de major a menor.

```go
q := invoices.OrderBy(goisam.Desc(func(i *Invoice) int64 { return i.Total }))
```

### `Fold`

`func Fold(s string) string`

En minúscules i sense accents, com fan els índexs `text`. Útil a `Where` i `OrderBy`.

```go
q := clients.OrderBy(goisam.Asc(func(c *Client) string { return goisam.Fold(c.Name) }))
fmt.Println(goisam.Fold("Àngels")) // angels
```

### `Query.Reverse`

`func (q Query[T]) Reverse() Query[T]`

Inverteix l'ordre dels resultats.

```go
latest, err := invoices.By("").Reverse().Limit(10).Slice()
```

### `Query.Limit`

`func (q Query[T]) Limit(n int) Query[T]`

Com a molt `n` registres, els primers després de filtrar i ordenar.

```go
first10, err := clients.By("city").Eq("Vic").Limit(10).Slice()
```

### `Query.WithContext`

`func (q Query[T]) WithContext(ctx context.Context) Query[T]`

Fa que la consulta s'aturi, amb `ctx.Err()`, quan s'acaba `ctx`.

```go
list, err := clients.By("city").Eq("Vic").WithContext(ctx).Slice()
```

### `Query.All`

`func (q Query[T]) All() iter.Seq2[T, error]`

Recorre els registres de la consulta. Si hi ha un error, arriba a l'última iteració.

```go
for c, err := range clients.By("city").Eq("Girona").All() {
	if err != nil {
		return err
	}
	fmt.Println(c.Name)
}
```

### `Query.Slice`

`func (q Query[T]) Slice() ([]T, error)`

Tots els registres de la consulta, en un slice.

```go
list, err := clients.By("city").Eq("Girona").Slice()
```

### `Query.First`

`func (q Query[T]) First() (T, error)`

El primer registre de la consulta, o `ErrNotFound`.

```go
newest, err := clients.By("since").First()
```

### `Query.Count`

`func (q Query[T]) Count() (int, error)`

Quants registres té la consulta. Sense `Where`, no els llegeix.

```go
n, err := clients.By("city").Eq("Vic").Count()
```

### `Query.Keys`

`func (q Query[T]) Keys() iter.Seq2[[]any, error]`

Els valors de l'índex seguits dels de la clau primària, sense llegir els registres, que és més ràpid. No amb `Where` ni `OrderBy`.

```go
for k, err := range clients.By("city").Eq("Vic").Keys() {
	if err != nil {
		return err
	}
	fmt.Println(k[0], k[1]) // la ciutat i l'ID
}
```

### `Query.Explain`

`func (q Query[T]) Explain() (Plan, error)`

Executa la consulta i diu quants registres ha llegit i retornat. Si en llegeix molts més, hi falta un índex.

```go
plan, err := clients.Where(func(c *Client) bool { return c.City == "Vic" }).Explain()
fmt.Println(plan) // clients by primary key: 20000 read, 36 returned, 7.011ms
```

### `Plan.String`

`func (p Plan) String() string`

El resultat d'`Explain` en una línia. Els camps `Read`, `Returned`, `Sorted` i `Time` el donen per parts.

```go
plan, err := clients.By("city").Eq("Vic").Explain()
if err != nil {
	return err
}
fmt.Println(plan.String()) // clients by city: 36 read, 36 returned, 85µs
if plan.Read > 10*plan.Returned {
	log.Println("an index is missing:", plan)
}
```

### `Query.Update`

`func (q Query[T]) Update(f func(*T)) (int, error)`

Canvia tots els registres de la consulta amb `f`, en una transacció. Retorna quants.

```go
n, err := clients.By("city").Eq("Girona").Update(func(c *Client) { c.Zone = 17 })
```

### `Query.Delete`

`func (q Query[T]) Delete() (int, error)`

Esborra tots els registres de la consulta, o cap. Retorna quants.

```go
n, err := clients.Where(func(c *Client) bool { return c.Inactive }).Delete()
```

## Totals

S'explica a [Sumar i agrupar](04-queries.md#sumar-i-agrupar).

### `Sum`

`func Sum[T any, V Number](q Query[T], value func(*T) V) (V, error)`

Suma un valor de cada registre. Si no cap al tipus, `ErrSumOverflow`.

```go
total, err := goisam.Sum(invoices.By("client").Eq(7), func(i *Invoice) int64 { return i.Total })
```

### `Summarize`

`func Summarize[T any, V Number](q Query[T], value func(*T) V) (Summary[V], error)`

Com `Sum`, i a més quants n'hi ha, el menor, el major i la mitjana (`Mean`).

```go
s, err := goisam.Summarize(invoices.By(""), func(i *Invoice) int64 { return i.Total })
fmt.Println(s.Count, s.Sum, s.Min, s.Max, s.Mean())
```

### `Summary.Mean`

`func (s Summary[V]) Mean() float64`

La mitjana d'un `Summary`, o 0 si no hi ha cap registre.

```go
s, err := goisam.Summarize(invoices.By("client").Eq(7), func(i *Invoice) int64 { return i.Total })
fmt.Printf("%.2f\n", s.Mean())
```

### `GroupBy`

`func GroupBy[T any, K comparable, V Number](q Query[T], key func(*T) K, value func(*T) V) ([]Group[K, V], error)`

Un `Summary` per a cada valor de `key`. Només es guarden en memòria els resums.

```go
perClient, err := goisam.GroupBy(invoices.By("client"),
	func(i *Invoice) int64 { return i.ClientID },
	func(i *Invoice) int64 { return i.Total })
for _, g := range perClient {
	fmt.Println(g.Key, g.Count, g.Sum)
}
```

### `CountBy`

`func CountBy[T any, K comparable](q Query[T], key func(*T) K) ([]KeyCount[K], error)`

Quants registres hi ha per a cada valor de `key`.

```go
perCity, err := goisam.CountBy(clients.By("city"), func(c *Client) string { return c.City })
for _, k := range perCity {
	fmt.Println(k.Key, k.Count)
}
```

## Relacions

S'explica a [Relacionar taules](06-relations.md). El camp ha de tenir un `ref` a l'altra taula.

### `Join`

`func Join[L, R any](q Query[L], ref string, to *Store[R]) iter.Seq2[Pair[L, *R], error]`

Cada registre de la consulta amb aquell a què es refereix el seu camp `ref`. `Right` només és `nil` si ho és el camp.

```go
for p, err := range goisam.Join(invoices.By("").Limit(20), "client", clients) {
	if err != nil {
		return err
	}
	fmt.Println(p.Left.ID, p.Right.Name)
}
```

### `JoinMany`

`func JoinMany[L, R any](q Query[L], from *Store[R], ref string) iter.Seq2[Pair[L, []R], error]`

Cada registre de la consulta amb tots els de `from` que s'hi refereixen.

```go
for p, err := range goisam.JoinMany(clients.By("city").Eq("Girona"), invoices, "client") {
	if err != nil {
		return err
	}
	fmt.Println(p.Left.Name, len(p.Right))
}
```

## Taules sense estructures

S'explica a [Taules sense estructures](10-dynamic-tables.md). Un registre és un `[]any` amb un valor per camp, en ordre. Es fan servir dins de `db.Update` o `db.View`, amb `tx`.

### `Tx.CreateTable`

`func (tx *Tx) CreateTable(d Def) (*Table, error)`

Crea una taula buida a partir d'un `Def`, amb els seus `Field`, `Key` i `Index`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	_, err := tx.CreateTable(goisam.Def{
		Name: "readings",
		Fields: []goisam.Field{
			{Name: "id", Kind: goisam.Int64, Serial: true},
			{Name: "sensor", Kind: goisam.String},
			{Name: "degrees", Kind: goisam.Float64, Nullable: true},
		},
		Key:     []goisam.KeyField{{Name: "id"}},
		Indexes: []goisam.Index{{Name: "sensor", Fields: []goisam.KeyField{{Name: "sensor"}}}},
	})
	return err
})
```

### `Tx.Table`

`func (tx *Tx) Table(name string) (*Table, error)`

Obre una taula, o dona `ErrNoTable`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	fmt.Println(t.Columns())
	return nil
})
```

### `Tx.Tables`

`func (tx *Tx) Tables() ([]string, error)`

Els noms de totes les taules, ordenats.

```go
err := db.Update(func(tx *goisam.Tx) error {
	names, err := tx.Tables()
	fmt.Println(names)
	return err
})
```

### `Tx.DropTable`

`func (tx *Tx) DropTable(name string) error`

Elimina una taula amb totes les dades. Si una altra s'hi refereix, `ErrInUse`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	return tx.DropTable("readings")
})
```

### `Tx.RenameTable`

`func (tx *Tx) RenameTable(old, name string) error`

Canvia el nom d'una taula sense tocar-ne les dades. També canvien els `ref` de les taules que s'hi refereixen.

```go
err := db.Update(func(tx *goisam.Tx) error {
	return tx.RenameTable("readings", "measures")
})
```

### `MaxName`

`const MaxName = 64`

La llargada màxima, en bytes, del nom d'una taula, d'un camp o d'un índex: 64. Un de més llarg dona `ErrSchema`.

```go
name := "readings"
if len(name) > goisam.MaxName {
	return errors.New("the name is too long")
}
```

### `Table.Insert`

`func (t *Table) Insert(row ...any) error`

Afegeix un registre. Un `nil` al camp `Serial` agafa el número següent.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Insert(nil, "kitchen", 21.5)
})
```

### `Table.InsertSerial`

`func (t *Table) InsertSerial(row ...any) (int64, error)`

Com `Insert`, i retorna el número que ha agafat el camp `Serial`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	id, err := t.InsertSerial(nil, "kitchen", 21.5)
	fmt.Println(id)
	return err
})
```

### `Table.Get`

`func (t *Table) Get(pk ...any) ([]any, error)`

El registre amb aquesta clau primària, o `ErrNotFound`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	row, err := t.Get(int64(1))
	fmt.Println(row...)
	return err
})
```

### `Table.Update`

`func (t *Table) Update(row ...any) error`

Substitueix el registre amb la mateixa clau primària, o dona `ErrNotFound`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Update(int64(1), "kitchen", 22.0)
})
```

### `Table.Upsert`

`func (t *Table) Upsert(row ...any) error`

Insereix el registre o substitueix el que té la mateixa clau primària.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Upsert(int64(1), "kitchen", 22.0)
})
```

### `Table.Delete`

`func (t *Table) Delete(pk ...any) error`

Esborra el registre amb aquesta clau primària, o dona `ErrNotFound`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Delete(int64(1))
})
```

### `Table.DeleteAll`

`func (t *Table) DeleteAll(pks ...[]any) error`

Esborra diversos registres alhora, o cap. Es poden referir els uns als altres.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.DeleteAll([]any{int64(1)}, []any{int64(2)})
})
```

### `Table.Clear`

`func (t *Table) Clear() error`

Esborra tots els registres alhora, sense llegir-los. Si registres d'una altra taula s'hi refereixen, `ErrInUse`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.Clear()
})
```

### `Table.Columns`

`func (t *Table) Columns() []string`

Els noms dels camps, en l'ordre dels registres.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	fmt.Println(t.Columns()) // [id sensor degrees]
	return nil
})
```

### `Table.Def`

`func (t *Table) Def() (Def, error)`

Tota la definició: camps, clau i índexs.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	d, err := t.Def()
	for _, ix := range d.Indexes {
		fmt.Println(ix.Name, ix.Unique)
	}
	return err
})
```

### `Table.AddField`

`func (t *Table) AddField(f Field) error`

Afegeix un camp al final, sense reescriure cap registre. Si no és `Nullable`, necessita un `Default`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.AddField(goisam.Field{Name: "valid", Kind: goisam.Bool, Default: true})
})
```

### `Table.DropField`

`func (t *Table) DropField(name string) error`

Treu un camp que no és a cap clau. Els camps de després canvien de posició.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.DropField("valid")
})
```

### `Table.RenameField`

`func (t *Table) RenameField(old, name string) error`

Canvia el nom d'un camp sense tocar les dades.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.RenameField("degrees", "celsius")
})
```

### `Table.AddIndex`

`func (t *Table) AddIndex(d Index) error`

Crea un índex i l'omple. En un de `Unique` amb valors repetits, `ErrDuplicate`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.AddIndex(goisam.Index{Name: "degrees", Fields: []goisam.KeyField{{Name: "degrees", Desc: true}}})
})
```

### `Table.DropIndex`

`func (t *Table) DropIndex(name string) error`

Elimina un índex.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.DropIndex("degrees")
})
```

### `Table.RenameIndex`

`func (t *Table) RenameIndex(old, name string) error`

Canvia el nom d'un índex, sense refer-lo.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.RenameIndex("sensor", "by_sensor")
})
```

### `Table.AddRef`

`func (t *Table) AddRef(field, target string, cascade bool) error`

Fa que un camp hagi de tenir la clau primària d'un registre de `target`. Si algun no la té, `ErrNoRef`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.AddRef("sensor", "sensors", false)
})
```

### `Table.DropRef`

`func (t *Table) DropRef(field string) error`

Treu la referència d'un camp. Els valors no canvien.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.DropRef("sensor")
})
```

### `Table.SetTime`

`func (t *Table) SetTime(field string, isTime bool) error`

Diu si un camp `Int64` és una data, en microsegons des del 1970. Els valors no canvien: és per a qui els
mostra. `Store` ho fa sol amb els camps `time.Time`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("events")
	if err != nil {
		return err
	}
	return t.SetTime("at", true)
})
```

### `Table.LastSerial`

`func (t *Table) LastSerial() int64`

L'últim número del camp `Serial`, o 0.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	fmt.Println(t.LastSerial())
	return nil
})
```

### `Table.AdvanceSerial`

`func (t *Table) AdvanceSerial(n int64) error`

Fa que la numeració continuï després de `n`. No va mai enrere.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	return t.AdvanceSerial(1000) // el següent serà el 1001
})
```

### `Table.Cursor`

`func (t *Table) Cursor(index string) (*Cursor, error)`

Un cursor sobre un índex (`""` = clau primària), sense posició. Vegeu [Cursors](#cursors).

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
		row, err := c.Row()
		if err != nil {
			return err
		}
		fmt.Println(row...)
	}
	return c.Err()
})
```

## Cursors

Un `Cursor` recorre una taula en l'ordre d'un índex. Els mètodes que el mouen retornen `false` si allà no hi ha cap registre, perquè és el final o per un error: després del bucle, mireu `Err`. Als exemples, `c` ve de `t.Cursor("sensor")`, com a [`Table.Cursor`](#tablecursor).

### `Cursor.First`

`func (c *Cursor) First() bool`

Va al primer registre.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
		// tots, des del primer
	}
	return c.Err()
})
```

### `Cursor.Last`

`func (c *Cursor) Last() bool`

Va a l'últim registre.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.Last(); ok; ok = c.Prev() {
		// tots, al revés
	}
	return c.Err()
})
```

### `Cursor.Next`

`func (c *Cursor) Next() bool`

Passa al registre següent.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.First() && c.Next() {
		row, err := c.Row() // el segon
		fmt.Println(row, err)
	}
	return c.Err()
})
```

### `Cursor.Prev`

`func (c *Cursor) Prev() bool`

Passa al registre anterior.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.Last() && c.Prev() {
		row, err := c.Row() // el penúltim
		fmt.Println(row, err)
	}
	return c.Err()
})
```

### `Cursor.Seek`

`func (c *Cursor) Seek(vals ...any) bool`

Va al primer registre que coincideix amb `vals` o que va després.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.Seek("kitchen"); ok && c.Matches("kitchen"); ok = c.Next() {
		// els de la cuina
	}
	return c.Err()
})
```

### `Cursor.SeekGT`

`func (c *Cursor) SeekGT(vals ...any) bool`

Va al primer registre després de tots els que coincideixen amb `vals`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.SeekGT("kitchen") {
		row, err := c.Row() // el primer sensor després de la cuina
		fmt.Println(row, err)
	}
	return c.Err()
})
```

### `Cursor.SeekLE`

`func (c *Cursor) SeekLE(vals ...any) bool`

Va a l'últim registre que coincideix amb `vals` o que va abans.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.SeekLE("kitchen"); ok; ok = c.Prev() {
		// la cuina i els anteriors, al revés
	}
	return c.Err()
})
```

### `Cursor.SeekLT`

`func (c *Cursor) SeekLT(vals ...any) bool`

Va a l'últim registre abans de tots els que coincideixen amb `vals`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.SeekLT("kitchen") {
		row, err := c.Row() // l'últim sensor abans de la cuina
		fmt.Println(row, err)
	}
	return c.Err()
})
```

### `Cursor.Valid`

`func (c *Cursor) Valid() bool`

Si el cursor és sobre un registre.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	c.Seek("kitchen")
	fmt.Println(c.Valid())
	return c.Err()
})
```

### `Cursor.Row`

`func (c *Cursor) Row() ([]any, error)`

Llegeix el registre actual.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	if c.First() {
		row, err := c.Row()
		if err != nil {
			return err
		}
		fmt.Println(row...)
	}
	return c.Err()
})
```

### `Cursor.Key`

`func (c *Cursor) Key() ([]any, error)`

Els valors de la clau actual sense llegir el registre, que és més ràpid. En un índex, els camps indexats i després la clau primària.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
		key, err := c.Key()
		if err != nil {
			return err
		}
		fmt.Println(key...) // sensor i id
	}
	return c.Err()
})
```

### `Cursor.Matches`

`func (c *Cursor) Matches(vals ...any) bool`

Si els primers camps de la clau actual són exactament `vals`.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.Seek("kitchen"); ok && c.Matches("kitchen"); ok = c.Next() {
	}
	return c.Err()
})
```

### `Cursor.Compare`

`func (c *Cursor) Compare(vals ...any) (int, error)`

Compara la clau actual amb `vals`: negatiu si va abans, 0 si coincideix i positiu si va després.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.Seek("b"); ok; ok = c.Next() {
		if d, err := c.Compare("m"); err != nil || d > 0 {
			return err // de "b" a "m"
		}
	}
	return c.Err()
})
```

### `Cursor.Err`

`func (c *Cursor) Err() error`

L'error de l'última operació. Arribar al final no és cap error.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	for ok := c.First(); ok; ok = c.Next() {
	}
	if err := c.Err(); err != nil {
		return err
	}
	return nil
})
```

### `Prefix`

`type Prefix string`

El començament d'una cadena, per cercar amb un cursor.

```go
err := db.Update(func(tx *goisam.Tx) error {
	t, err := tx.Table("readings")
	if err != nil {
		return err
	}
	c, err := t.Cursor("sensor")
	if err != nil {
		return err
	}
	p := goisam.Prefix("kit")
	for ok := c.Seek(p); ok && c.Matches(p); ok = c.Next() {
		// els sensors que comencen per "kit"
	}
	return c.Err()
})
```

## Errors

Tots els errors, amb què volen dir, són a [Errors i límits](08-errors.md). Es comproven amb `errors.Is`.

### `ConflictError`

`type ConflictError struct`

Amb `ErrDuplicate`, `ErrNoRef` i `ErrInUse`, quina taula i quins camps ho han causat.

```go
err := clients.Delete(7)
var c *goisam.ConflictError
if errors.As(err, &c) {
	fmt.Println(c.Table, c.Fields, c.Ref) // invoices [client] clients
}
```

Torna a [la guia](README.md).
