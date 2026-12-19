# Disseny de goisam

Base de dades embeguda per a Go: taules amb índexs i transaccions en un sol fitxer.
Aquest document és per a qui en modifica el codi: les decisions preses, el que cada
capa espera de les altres i com es prova. Per fer-la servir hi ha la [guia](docs/README.md).

Mòdul: `github.com/jncss/goisam`.

## Objectius

- Motor **embegut** (com bbolt / SQLite). Per defecte, el fitxer és d'un sol procés (`flock`,
  `pager.ErrLocked`); amb `Options.Shared`, de diversos de la mateixa màquina.
- **Un sol fitxer** amb dades i índexs dins el mateix espai de pàgines.
- **Registres de mida variable**, amb esquema opcional de camps tipats.
- API amb **cursors explícits**, sense cap estat ocult de "registre actual".
- **Molt fàcil de programar**: la interfície principal són estructures Go amb tags
  (`OpenStore`).

## Decisions de disseny preses

| Tema | Decisió |
|---|---|
| Estructura | B+tree **clustered**: el registre viu dins el B+tree primari. Els índexs secundaris apunten a la clau primària. |
| Escriptura | **Copy-on-write**: es escriuen pàgines noves i es canvia de meta-page. Sense WAL. |
| Concurrència | **Un escriptor** + molts lectors amb **snapshot** (MVCC simple, estil LMDB/bbolt). Sense locks de registre. |
| Accés a disc | `ReadAt/WriteAt` amb cache LRU pròpia. **No** mmap de moment (es pot afegir com a optimització). |
| Pàgines de fulla | *Slotted page* (taula de slots al principi, registres des del final) amb compactació. |
| Registres grans | **Overflow** amb llindar **fix** (no configurable per taula): si clau + valor > `MaxInline` = pàgina/4 + 32, la fulla guarda clau + longitud total + punter a una cadena de pàgines. Límit de valor: 16 MB. |
| Integritat | CRC32C de cada pàgina (inclou l'ID), calculat en escriure-la i verificat en llegir de disc, no de la cache. |
| Claus | Acotades a `keyenc.MaxKeySize` = 1024 bytes. Duplicats: s'afegeix la clau primària com a sufix implícit perquè cada entrada sigui única. |
| Format de registre | Camps fixos primer, després els variables amb taula d'offsets. **Versió d'esquema a la capçalera** de cada registre per a l'evolució d'esquema. El registre inclou també els camps de la clau primària. |
| `NULL` | Admès als camps `Nullable`. Ordena abans que qualsevol valor (després, si `Desc`). No pot ser a la clau primària, i no compta com a duplicat en un índex únic. |
| `Serial` | Camp `Int64` autoincremental, un per taula i definit en crear-la. `nil` demana el valor següent; un valor explícit més gran fa avançar el comptador; els esborrats no es reutilitzen; una inserció fallida o un rollback no gasta números. |
| Referències | Camp amb `Ref` (tag `ref=taula`): el valor és la clau primària (d'un sol camp) d'un registre d'una altra taula o de la mateixa, o NULL. Amb `Cascade` (`ref=taula:cascade`), esborrar aquell registre esborra també aquest; si no, `ErrInUse`. Sense comprovació diferida en inserir. Cal una clau que comenci pel camp. |
| Evolució d'esquema | Afegir o treure un camp no reescriu cap registre. La definició conserva tots els camps que hi ha hagut, amb les versions on són vàlids. |
| Nom | `goisam` (paquet i mòdul, minúscules, sense guió). |

## Estat actual

- [x] `keyenc/`: codificació de claus ordenable amb `bytes.Compare` (int64, uint64, float64, string, bytes, bool; descendent; claus compostes; claus parcials com a prefix; `PrefixEnd`).
- [x] `pager/`: fitxer de pàgines, 2 meta-pages alternades (`txid%2`) amb CRC32C, llista de lliures persistent amb checksum, transaccions `ReadTx`/`WriteTx`, cache LRU, `flock`.
- [x] `btree/`: B+tree COW sobre `WriteTx`/`ReadTx` (slotted pages, `Get/Put/Delete`, splits, fusions, cursor `First/Last/Seek/SeekLT/Next/Prev`, `Check` d'invariants).
- [x] Overflow per a valors grans ([btree/overflow.go](btree/overflow.go)), fins a 16 MB (`MaxValue`).
- [x] Checksum CRC32C a totes les pàgines (format de fitxer versió 3).
- [x] `record/`: codificació de registres amb `NULL` (mapa de bits) i accés directe a cada camp.
- [x] `table/`: catàleg, taules, índexs secundaris (únics o no) dins la mateixa transacció, evolució d'esquema (`AddField`/`DropField`), cursors per índex i `Tx.Check` de tot el fitxer.
- [x] Mode compartit entre processos, només a Linux ([pager/shared.go](pager/shared.go)), provat matant processos a l'atzar.
- [x] Camps `Serial` (autoincrementals), amb el comptador al catàleg.
- [x] API pública al paquet arrel ([goisam.go](goisam.go)): `Open`, `Update`, `View`, `Check`, `Stats`. Exemple a [example_test.go](example_test.go).
- [x] Eina [cmd/goisam](cmd/goisam/main.go): `show [opcions] fitxer [taula [condició...]]`, `check fitxer`, `dump fitxer [taula]` (JSON per línies), `load fitxer [entrada]`, `compact fitxer nou` i `backup fitxer carpeta [n]`.
- [x] Estructures amb tags: `OpenStore[T]`, `Store` i `Query` ([store.go](store.go), [model.go](model.go)), i totes les taules juntes amb `OpenAll[T]` i `Tables[T]` ([tables.go](tables.go)). La guia d'ús és a [docs/](docs/README.md), i el README només n'és la portada.
- [x] Programa d'exemple: [examples/botiga](examples/botiga/README.md), una web amb proves. Si canvia l'API, ha de continuar sent la manera recomanada de fer les coses.

Pendent: mode compartit a Windows i macOS.

## Contracte del pager (cal respectar-lo des del B+tree)

- Les pàgines **0 i 1 són meta-pages**; l'ID 0 vol dir "cap pàgina". Mai es retornen a la capa superior.
- Patró COW: `Alloc()` → escriure → `SetRoot(nou)` → `Free(antic)` → `Commit()`.
- `ReadTx.Read` retorna un `[]byte` **immutable** compartit amb la cache: no el modifiquis.
- Els buffers de `WriteTx.Alloc` es poden modificar fins al `Commit` o a `Spill`; després són immutables.
- `WriteTx.Spill` escriu al fitxer les pàgines modificades si passen d'`Options.TxPages` (64 MB), perquè una transacció gran no ompli la memòria. Des de llavors es tracten com les confirmades (`IsDirty` fals: es copien), però en alliberar-les es reutilitzen de seguida. El B+tree el crida en començar `Put` i `Delete`, i **només allà**: a mitja modificació hi ha buffers a mig escriure. Abans d'escriure cal la mateixa garantia que al commit (`durable`). Si falla, la transacció no es pot confirmar.
- Quan una transacció es descarta (i en començar-ne una, per si un procés havia mort), `trim` retalla el fitxer fins a `NumPages`: si no, un `Update` que omple el disc el deixaria ple. No es fa mai si el pager és en `ErrFailed`, perquè al disc hi pot haver una meta més nova.
- Només una pàgina amb `WriteTx.IsDirty(id)` es pot modificar in-place; la resta s'ha de copiar.
- Una pàgina alliberada per la transacció T només es reutilitza quan cap lector amb txid < T és viu. Excepció: la cadena de la llista de lliures antiga (clau `reusable` de `pending`), que cap lector llegeix, es reutilitza a la transacció següent; si esperés els lectors, el fitxer creixeria exponencialment.
- Cada commit reescriu tota la llista de lliures: el cost és proporcional a les pàgines lliures o pendents (uns 0,5 ms amb 50.000). No s'ha d'ordenar al commit; ho fa `loadFreelist`.
- Amb una `WriteTx` oberta, `BeginWrite()` i `Close()` esperen com a màxim `BusyTimeout` i llavors donen `ErrBusy` (al pager, 0 = sense límit). `Stats()` no espera mai: dona els comptadors publicats per l'últim escriptor, coherents amb `TxID`.
- Si falla un `fsync` o l'escriptura de la meta-page, no se sap si el commit s'ha desat: el pager queda en `ErrFailed` i s'ha de tancar i reobrir. Els altres errors d'escriptura descarten la transacció i es pot continuar.
- Abans de reutilitzar res, `writeDirty` (commit i `Spill`) ha de saber que la meta actual és al disc (`durable`); si no, `secureMeta` la **reescriu** i fa `fsync`. Només amb l'`fsync` no n'hi ha prou: després d'un de fallit, Linux dona la pàgina per neta.
- `Create` omple un fitxer temporal i el posa al seu lloc (`publish`) sense sobreescriure mai res: amb un enllaç, o a Windows amb `MoveFileEx`, perquè allà no es pot esborrar cap nom d'un fitxer que algú té obert. Només sense enllaços (FAT, fora de Windows) el crea directament. Pot deixar un `.tmp` si el procés mor.
- Tot accés a les dades passa per `p.d` (interfície `disk`), no per `p.f`: així el simulador de [pager/crash_test.go](pager/crash_test.go) el pot interceptar.
- Els **primers 4 bytes** de cada pàgina (`PageHeader`) són del pager: hi posa el checksum en escriure la pàgina. La capa superior no els ha de fer servir.
- Una pàgina amb checksum incorrecte dona `pager.ErrCorrupt` en llegir-la.
- A Windows, `Open` reintenta mig segon si hi ha una «sharing violation» (`openFile`): és el que rep qui obre el fitxer just mentre `publish` en canvia el nom.
- Bloqueig del fitxer: `flock`, o `LockFileEx` a Windows ([pager/lock_windows.go](pager/lock_windows.go)) sobre un sol byte molt més enllà de les dades, perquè allà els bloquejos impedeixen llegir. A la resta de sistemes (`lock_other.go`) no n'hi ha.

## Mode compartit (`Options.Shared`)

El disseny és al comentari de [pager/shared.go](pager/shared.go). El que no s'ha de trencar:

- L'estat en memòria (`meta`, `free`, `pending`, `flPages`, cache) pot ser vell. `refresh` posa al dia la meta i buida la cache; `free`/`pending`/`flPages` només valen amb el torn d'escriptura i si `flTxID == meta.TxID`.
- Cada tram de la llista de lliures porta el txid que el va alliberar: un altre procés ha de saber què pot reutilitzar.
- Llegir la meta i apuntar-se (lector), i mirar qui hi ha apuntat (escriptor), es fa amb la taula de lectors bloquejada. Sense això, un escriptor podria reciclar pàgines d'un lector que tot just comença.
- El torn d'escriptura té una cua (`queueLock`): sense, un procés que no para d'escriure deixa els altres esperant segons.
- Bloquejos OFD (per `Open`, no per procés): dos `Open` del mateix procés serveixen per provar-ho. Prova llarga: `GOISAM_STRESS=60s go test -run SharedProcesses .`
- `cmd/goisam` obre en mode compartit si hi ha el fitxer `-readers`.

## Contracte del B+tree (cal respectar-lo des de les capes superiors)

- `btree.View(tx, arrel)` per llegir, `btree.Edit(tx, arrel)` per modificar. El `Tree` **no desa la seva arrel**: després de modificar, cal guardar `Root()` (amb `SetRoot` o en un catàleg).
- Claus úniques. Límits: clau `MaxKey` = min(1024, pàgina/4), valor `MaxValue` = 16 MB. Amb pàgines de menys de 4096 la clau màxima és, doncs, inferior a `keyenc.MaxKeySize`.
- Si `Put`/`Delete` falla per un error que no és de mida, cal fer `Rollback`; si ha fallat a mitges, el `Tree` es nega a continuar.
- En un arbre d'`Edit`, el que retornen `Get` i `Cursor.Value` només val fins a la següent modificació. Amb `View` són immutables.
- Es pot modificar l'arbre mentre es recorre amb un cursor: `Next`/`Prev` continuen des de l'última clau.
- Un rang `[lo, hi)` es recorre endavant amb `Seek(lo)` i enrere amb `SeekLT(hi)` (o `Last` si `PrefixEnd` ha retornat nil).
- Els nodes poc plens (< 1/4) es fusionen només si caben amb un germà; si no, es deixen així expressament.
- Una pàgina amb estructura impossible dona `btree.ErrCorrupt`, mai un panic.
- `Cursor.Value()` retorna `([]byte, error)` i llegeix l'overflow en aquell moment, a cada crida: recórrer només claus no carrega els valors grans.
- Les cadenes d'overflow són immutables: canviar un valor gran el reescriu sencer.

## Contracte de les taules (cal respectar-lo des de l'API pública)

- L'arrel del fitxer és el **catàleg**: nom de taula -> definició en JSON, amb les arrels dels arbres. `Commit` hi desa les arrels que han canviat.
- Un registre és un `[]any` **posicional**, en l'ordre de la definició; `DropField` fa córrer les posicions dels camps de darrere.
- Entrada d'índex = camps indexats + clau primària, amb valor buit. Tota sencera ha de cabre en `btree.MaxKey`.
- Els errors previsibles (duplicats, tipus, mides, esquema) es detecten **abans** de modificar res i la transacció continua sent vàlida. Si una modificació falla a mitges, la `Tx` retorna `ErrTxBroken` i `Commit` s'hi nega.
- Referències ([table/ref.go](table/ref.go)): només les desa la taula que té el camp. Qui fa referència a qui surt de recórrer el catàleg, un cop per transacció i només si s'esborra alguna cosa (`Tx.refs`, uns 0,1 ms amb 20 taules amb referències); tot canvi d'esquema l'ha de buidar. `DeleteAll` (i `Delete`, que en fa servir) calcula primer tot el que ha de caure (`closure`, en memòria: només les claus) i després ho esborra; els registres demanats es poden referir en cercle; una referència sense `Cascade` només és un error si el registre que la té no cau també per un altre camí.
- `ErrDuplicate`, `ErrNoRef` i `ErrInUse` es retornen sempre dins d'un `*ConflictError` ([table/conflict.go](table/conflict.go)), que diu la taula, els camps i els valors.
- `Default` només s'aplica als registres anteriors a `AddField`; a `Insert` s'han de donar tots els valors.
- `Update` no pot canviar la clau primària: cal `Delete` + `Insert`.
- Una `Tx` és d'una sola goroutine; per llegir en paral·lel, una `BeginRead` a cadascuna.
- `AddIndex` ordena les entrades a trossos de `fillBatch` bytes abans d'inserir-les: en l'ordre de la clau primària, cada una tocaria una altra pàgina.
- Si mentre es recorre un índex se'n modifiquen els camps, un registre pot tornar a aparèixer.

## Contracte de `Store`

- Tags: `goisam:"nom,opció[=índex][:posició][:desc][:text]"`; una opció desconeguda és un error (per detectar errades).
- L'estructura mana sobre els índexs (en crea, en refà i n'esborra), però **mai esborra camps**: els que no coneix es conserven en `Update`/`Upsert`, i en `Insert` queden a NULL o al valor zero. Els índexs sobre camps desconeguts tampoc es toquen.
- Les referències se sincronitzen a part (`syncRefs`), quan ja hi ha totes les taules i els índexs. Com els índexs, l'estructura hi mana, tret dels camps que no coneix.
- Els camps es relacionen per nom amb `Table.Columns()` a cada operació, perquè l'esquema pot canviar amb el `Store` obert.
- `time.Time` es desa com a `Int64` en **microsegons** (en nanosegons el valor zero no hi cabria) i es llegeix en UTC.
- Un serial a zero vol dir "assigna'n un" a `Insert`/`Upsert`, i "conserva el que hi ha" si és fora de la clau i el registre ja existeix.
- `Validate() error` (`Validator`) es crida a `Store.write`, per a tots els registres i abans d'obrir la transacció, i a `Query.Update`, abans de mirar si ha canviat la clau. L'error porta `ErrInvalid`. Les capes de sota no en saben res.
- `Query` és immutable: cada mètode en retorna una còpia (compte amb compartir `where`). Primer s'apliquen els límits de l'índex, després `Where`, `OrderBy` (estable) i al final `Limit`; `Reverse` inverteix el resultat sencer, empats inclosos. Amb `OrderBy`, `All` ja ha tancat la seva transacció quan dona el primer registre.
- `Query.Update`/`Delete` llegeixen tots els registres abans de tocar-ne cap (si no, canviar un camp de l'índex que es recorre en repetiria). `Update` comprova que no canviï la clau primària: si no, trepitjaria un altre registre.
- `Sum`, `Summarize`, `GroupBy` i `CountBy` ([group.go](group.go)) són funcions i no mètodes perquè un mètode de Go no pot tenir tipus nous. Recorren `Query.All`: han de respectar tot el que digui la consulta.
- Cada mètode obre la seva transacció, tret que el `Store` vingui de `With(tx)`.
- `OpenAll[T]` ([tables.go](tables.go)) sincronitza totes les taules en una sola transacció. Amb `Tables[T]` incrustat, `Update`/`View` donen una **còpia** de `T` amb els `Store` lligats; dins d'una transacció hi continuen (no n'obren cap de niada: un error d'una funció interna no desfà res per si sol).

## Contracte de l'API pública

- El paquet arrel només hi posa `DB` i `Tx`; `Table`, `Cursor`, `Def`... són àlies dels tipus de `table`. Un error nou que l'usuari hagi de comprovar s'ha de reexportar a `goisam.go`.
- `goisam.ErrCorrupt` cobreix els errors de corrupció de totes les capes, però només en els errors que tornen `Open`, `Update`, `View` i `Check` (`wrap`). Dins d'una transacció, un `Table.Get` torna encara l'error de la seva capa.
- Cridar `Update` o `Close` des de dins d'un `Update`, o fer-hi servir un `Store` sense `With` (també per llegir), dona `ErrNeedWith` de seguida; si és per escriure, l'error també és `ErrBusy`. Es detecta pel número de goroutine (`goroutineID`, 1,5 µs: només es calcula a cada `Update` i quan n'hi ha un d'obert); des d'una altra goroutine, escriure dona `ErrBusy` quan passa `Options.BusyTimeout` (per defecte 30 s; negatiu = sense límit). `Stats`, `View` i `Check` sí que s'hi poden cridar, i veuen l'últim estat confirmat.
- `DB.CopyTo` ([copy.go](copy.go), `table.Copy`) copia els arbres clau a clau a un fitxer nou, en transaccions de `copyBatch` bytes per no tenir-ho tot en memòria. Escriu a `path.tmp` i el canvia de nom al final; mai sobreescriu res. No reescriu els registres: les dades dels camps trets amb `DropField` hi continuen.
- `DB.Backup` ([backup.go](backup.go)) és `CopyTo` amb la data al nom, `Check` de la còpia abans de donar-li el nom definitiu, i neteja. No ha d'esborrar mai cap còpia si la nova no ha sortit bé, ni res que no tingui exactament el seu format de nom, ni la que acaba de fer.
- `show` ([cmd/goisam/show.go](cmd/goisam/show.go)) és per a persones: el format pot canviar, al contrari que el de `dump`. Tot text del fitxer (valors i noms) ha de passar per `clean`, perquè podria dur ordres per al terminal.
- `load` ([cmd/goisam/load.go](cmd/goisam/load.go)) treu les referències mentre carrega i les torna a posar (i les comprova) al final, perquè les taules i els registres poden venir en qualsevol ordre. És la inversa de `dump`: un canvi de format s'ha de fer als dos costats. En un fitxer nou treballa per trossos amb un nom temporal; en un que ja existeix, en una sola transacció. El `dump` inclou el comptador (`ultim_serial`) i no conserva la mida de pàgina ni els camps esborrats.

## Convenció de `keyenc`

- Cap valor codificat és prefix d'un altre del mateix tipus: per això es poden concatenar sense separadors i l'ordre descendent és complementar els bytes.
- `-0` i `+0` codifiquen igual; tots els `NaN` també i ordenen després de `+Inf`.
- Strings/bytes: `0x00` s'escapa com `0x00 0xFF`; terminador `0x00 0x01`.
- `Spec.Encode` amb menys valors que camps dona un prefix de clau (per a `Seek` i recorreguts per rang).
- `Field.Nullable` posa un byte de marca davant del valor (`0x00` = NULL, `0x01` = valor); sense `Nullable`, la codificació no canvia.
- `Field.Text` codifica un `String` simplificat amb `Fold` ([keyenc/fold.go](keyenc/fold.go)): minúscules, sense accents. **`Fold` no pot canviar mai** per a cap caràcter, perquè els índexs desats en depenen; `TestFoldIsStable` ho comprova, també entre versions de Go. Per això només passa a minúscules els blocs Unicode tancats. Text no pot ser a la clau primària ni servir per a un camp amb `Ref`.
- `Spec.EncodePrefix` treu el terminador de l'últim camp `String`: és prefix de les claus amb un text que comença així, també si és descendent. Els cursors l'apliquen quan l'últim valor és un `table.Prefix`; `Get` i `Delete` el rebutgen.
- Per desar, `Encode` (amb límit de mida); per cercar, `EncodeSearch` i `EncodePrefix` (sense): un valor massa llarg no es troba, i no és cap error.
- `Spec.PrefixLen` diu on acaben els camps: serveix per separar la clau primària del final d'una entrada d'índex.
- No hi ha tipus de data: `Store` desa `time.Time` com a `Int64` en microsegons.

## Com treballar-hi

- Idioma dels comentaris, errors i missatges: **català**.
- Tests: `go test ./...`. Abans de donar res per bo: `go vet ./...` i `go test -race ./...`.
- Velocitat amb disc real: `TMPDIR=$HOME go test -run xxx -bench Disc .` (`/tmp` sol ser memòria). Els tests que fan créixer el fitxer han de tenir un límit de pàgines.
- Prova de volum ([volume_test.go](volume_test.go)): `GOISAM_VOLUM=100000 TMPDIR=$HOME go test -run Volume -v -timeout 2h .` (5 milions de registres, un minut i mig, menys d'1 GB de disc). Amb 500.000 són 25 milions, 11 minuts i 4 GB. Serveix per veure si alguna operació gasta memòria en proporció al fitxer.
- Fuzzing: `go test ./keyenc -run xxx -fuzz FuzzBytes -fuzztime 30s`.
- Cada capa nova s'ha de validar com les anteriors: tests unitaris + **test amb model aleatori** contra un model simple en memòria + **caigudes simulades** (restaurar la meta-page antiga després d'un commit). Per comprovar que els tests serveixen, trenca el codi a propòsit (mutació) i verifica que algun test falla.
- Si un test pot quedar-se penjat amb una `WriteTx` oberta, assegura un `Rollback` automàtic amb `t.Cleanup`.
- Llicència MIT. La CI ([.github/workflows/test.yml](.github/workflows/test.yml)) prova Go 1.23 i l'última versió a Linux, macOS i Windows. En local: `GOTOOLCHAIN=go1.23.0 go test ./...` i `GOARCH=386 go test ./...`.
- Sense cap Windows a mà, els tests s'hi poden passar amb Wine: `GOOS=windows go test -c -o pager.exe ./pager`, i executar-lo dins d'un contenidor de Fedora amb `wine-core`. El primer `wine` prepara l'entorn i es penja (`rundll32 ... InstallHinf` al 100%): espera uns 6 minuts, mata tots els processos de Wine i escriu `disable` a `~/.wine/.update-timestamp`. Hi ha trobat dos errors que a Linux no es veuen. Però Wine no impedeix llegir un tros bloquejat, i Windows sí.
- Qualsevol canvi al commit o a la llista de lliures s'ha de passar pel simulador de talls de corrent una bona estona: `GOISAM_STRESS=30s go test -run PowerLoss ./pager`.
- Si canvia l'API o el comportament, actualitza la guia. [docs/docs_test.go](docs/docs_test.go) compila tots els fragments (amb `Client`, `Factura` i `Linia` predefinits), executa els programes complets, en compara la sortida amb el bloc `text` que els segueix i comprova els enllaços.
- Dependències: només la llibreria estàndard de Go.
