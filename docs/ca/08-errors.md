# 8. Errors i límits

[English](../en/08-errors.md) · **Català** · [Español](../es/08-errors.md)

Els errors es comproven amb `errors.Is`, mai amb `==`, perquè solen portar més
detalls:

```go
_, err := clients.Get(7)
switch {
case err == nil:
	// hi és
case errors.Is(err, goisam.ErrNotFound):
	// no hi és
default:
	return err
}
```

## Els que trobareu cada dia

| Error | Vol dir |
|---|---|
| `ErrNotFound` | No hi ha cap registre amb aquesta clau, o `First` no ha trobat res |
| `ErrDuplicate` | La clau primària o un valor `unique` ja hi són |
| `ErrNoRef` | Un camp [`ref`](06-relations.md#referències) diu un registre que no existeix |
| `ErrInUse` | No es pot esborrar: altres registres hi fan referència sense [`cascade`](06-relations.md#esborrar-en-cascada) |
| `ErrInvalid` | El [`Validate`](03-records.md#validar-abans-de-desar) del registre ha retornat un error |
| `ErrBusy` | S'ha esperat massa per escriure |
| `ErrLocked` | Un altre procés té el fitxer obert |

Si surt `ErrBusy`, hi ha algun `Update` molt llarg. Si surt sempre al mateix lloc,
potser un `Update` espera una altra goroutine que també vol escriure.

### Saber què ha fallat

`ErrDuplicate`, `ErrNoRef` i `ErrInUse` porten un `*goisam.ConflictError`, que s'obté amb
`errors.As`:

```go
err := invoices.Insert(&Invoice{ClientID: 99})
var c *goisam.ConflictError
if errors.As(err, &c) {
	fmt.Println(c.Err, c.Table, c.Fields, c.Values)
}
```

| Camp | `ErrDuplicate` | `ErrNoRef` i `ErrInUse` |
|---|---|---|
| `Table` | La taula on es desava | La taula que té el camp `ref` |
| `Fields` | Els camps repetits | El camp `ref` |
| `Values` | Els valors repetits | La clau que no existeix, o que encara es fa servir |
| `Index` | L'índex, o `""` si és la clau primària | `""` |
| `Ref` | `""` | L'altra taula |

Els noms són els dels tags, no els de Go. Si no es pot esborrar un client perquè té
factures, per exemple, `Table` és `invoices`, `Fields` és `[client]` i `Ref` és
`clients`.

El text de l'error també porta els valors. Tingueu-ho en compte si el deseu en un
registre i són dades personals.

## Errors del programa

Surten de seguida, la primera vegada que s'executa aquell codi:

| Error | Vol dir |
|---|---|
| `ErrSchema` | Un tag està mal escrit, l'estructura no encaixa amb la taula que hi ha, o el camp que es dona a `Join` no té `ref` a l'altra |
| `ErrNeedWith` | Dins d'un `Update` hi falta un [`With(tx)`](05-transactions.md#feu-servir-sempre-with), o la `tx` és d'un altre fitxer, o les dues taules d'un `Join` no són a la mateixa, o s'hi ha cridat `Update` o `Close`. Tornar-ho a provar no hi fa res |
| `ErrNoIndex` | `By`, o el [tag d'una consulta](05-transactions.md#un-camp-per-a-cada-índex) d'`OpenAll`, amb un índex que no existeix |
| `ErrKeyType` | Es cerca un valor d'un tipus que no és el del camp |
| `ErrBadRow` | El registre no es pot desar, o `Modify` o `Query.Update` n'han canviat la clau primària |
| `ErrSumOverflow` | El resultat de `Sum` o `GroupBy` no cap al tipus dels valors |
| `ErrReadOnly` | S'intenta escriure dins d'un `View`, o amb un fitxer obert amb `ReadOnly` |
| `ErrTxDone`, `ErrClosed` | Es fa servir una transacció acabada o una base de dades tancada |
| `ErrNoShared` | `Options.Shared` no és en aquest sistema |
| `ErrNoTable` | La taula no existeix: `OpenStore` o `OpenAll` amb [`MustExist`](07-file.md#mustexist), o `tx.Table` |
| `ErrTableExists`, `ErrIndexExists`, `ErrNoSerial` | Només amb [taules sense estructures](10-dynamic-tables.md) |

## Límits

| Límit | Valor | Error |
|---|---|---|
| Un registre | 16 MB | `ErrValueTooLarge` |
| Una clau primària, o els camps d'un índex més la clau primària | 1024 bytes | `ErrKeyTooLarge` |
| El nom d'una taula, camp o índex | 64 bytes | `ErrSchema` |
| El `serial` més gran | 9.223.372.036.854.775.807 | `ErrSerialFull` |

El de les claus és el que es pot trobar sense voler: si poseu un índex a un camp de
text, limiteu-ne la llargada abans de desar-lo. Amb pàgines de menys de 4096 bytes,
el límit és un quart de pàgina. Cercar un text més llarg no és cap error: no es troba.

## Problemes amb el disc

| Error | Vol dir | Què cal fer |
|---|---|---|
| `ErrFailed` | El disc ha fallat just en confirmar | Tancar i tornar a obrir |
| `ErrCorrupt` | El fitxer està malmès | Restaurar una còpia |
| `ErrVersion` | El fitxer està bé, però té [una altra versió del format](11-file-format.md#versions-del-format) | Actualitzar goisam; si és més antiga, `Upgrade` |
| `ErrTxBroken` | Una operació ha fallat a mitges dins d'una transacció | La transacció es descarta sola |

Quan el disc falla en plena confirmació, no es pot saber si els canvis s'hi han
desat. En reobrir el fitxer hi trobareu tots els d'aquella transacció o cap, i tots
els anteriors. Amb [`SyncEvery`](07-file.md#syncevery) també hi poden faltar els últims d'abans:
els que encara no havien arribat al disc.

Si el disc és ple, l'`Update` dona l'error del sistema i no canvia res: el fitxer torna a
la mida d'abans i podeu continuar. Esborrar registres també necessita una mica d'espai,
perquè no es modifica mai res al mateix lloc fins que el canvi és confirmat.

Cada pàgina del fitxer porta un codi de comprovació. Si el disc retorna dades
equivocades, tindreu `ErrCorrupt` en lloc de dades falses. Si no hi ha cap còpia,
[`goisam recover`](07-file.md#recuperar-un-fitxer-malmès) salva el que es pot llegir d'un fitxer malmès.

Següent: [Receptes](09-recipes.md).
