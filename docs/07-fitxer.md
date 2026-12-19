# 7. El fitxer

Tota la base de dades és en un sol fitxer. El nom i l'extensió són els que vulgueu.

## Obrir i tancar

```go
db, err := goisam.Open("dades.db", nil)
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
db, err := goisam.Open("dades.db", &goisam.Options{
	MustExist:   true,
	BusyTimeout: time.Minute,
})
```

| Opció | Per defecte | Què fa |
|---|---|---|
| `MustExist` | `false` | Dona error si el fitxer no existeix, en lloc de crear-lo |
| `Shared` | `false` | Permet que altres processos l'obrin alhora |
| `BusyTimeout` | 30 s | Quant espera un `Update` que n'acabi un altre (negatiu = sense límit) |
| `CachePages` | 2048 | Pàgines que es guarden en memòria: amb pàgines de 4 kB, 8 MB |
| `FileMode` | `0600` | Permisos en crear-lo |
| `PageSize` | 4096 | Mida de pàgina en crear-lo. Rarament cal tocar-la |
| `NoSync` | `false` | No espera el disc. Només per a [tests](09-receptes.md#tests) |

Amb `NoSync`, un tall de corrent pot malmetre el fitxer sencer, no només perdre els
últims canvis.

## Diversos processos

Normalment, si un altre procés té el fitxer obert, `Open` dona `ErrLocked`. Perquè
diversos processos el comparteixin, **tots** l'han d'obrir amb `Shared`:

```go
db, err := goisam.Open("dades.db", &goisam.Options{Shared: true})
```

Tot funciona igual que amb diverses goroutines: hi escriu un procés alhora, i els
que llegeixen no esperen ningú. Si un procés mor a mitja escriptura, els altres
continuen des de l'últim commit.

- De moment només és a Linux. A la resta, `Open` dona `ErrNoShared`.
- Tots els processos han de ser a la mateixa màquina. No serveix en discos de xarxa.
- Apareix un fitxer `dades.db-readers`. No l'esborreu mentre algun procés tingui la
  base de dades oberta.
- Cada transacció costa uns microsegons més.

A Windows no es comprova si un altre procés té el fitxer obert. Assegureu-vos que
només n'hi hagi un.

## Còpies de seguretat

```go
nom := time.Now().Format("copia-2006-01-02.db")
if err := db.CopyTo(nom); err != nil {
	return err
}
```

`CopyTo` fa una còpia del moment en què es crida, i no atura les escriptures. No
sobreescriu mai cap fitxer. La còpia és una base de dades normal, que es pot obrir.

**No copieu el fitxer amb `cp` mentre un programa hi escriu**: la còpia podria sortir
barrejada.

Per restaurar una còpia, atureu el programa i poseu-la al lloc del fitxer.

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
| `goisam check dades.db` | Comprova tot el fitxer |
| `goisam dump dades.db` | Escriu totes les taules en JSON, un registre per línia |
| `goisam dump dades.db clients` | Només una taula |
| `goisam load nou.db dades.json` | Carrega el que ha escrit `dump` |
| `goisam compact dades.db nou.db` | En fa una còpia sense espai lliure |

`load` crea el fitxer i les taules que faltin. Si una taula ja hi és, ha de tenir la
mateixa definició, i s'hi afegeixen els registres. Si hi ha cap error, diu a quina
línia és i no carrega res.

Per comprovar el fitxer des d'un programa hi ha `db.Check()`.

## Velocitat

Cada commit espera que les dades siguin de debò al disc, i això costa uns
mil·lisegons. Tota la resta costa microsegons. Per tant, **agrupeu les
escriptures**:

| Operació | Registres per segon |
|---|---|
| Inserir, 1 per commit | 370 |
| Inserir, 100 per commit | 30.000 |
| Inserir, 200.000 en un commit | 440.000 |
| `Get` aleatori | 180.000 |
| Recórrer tota la taula | 2.800.000 |

Mesurat amb un SSD NVMe, registres petits i un índex. Per repetir-ho al vostre disc:
`TMPDIR=$HOME go test -run xxx -bench Disc .`

Altres consells:

- Un commit té en memòria tot el que modifica. Per carregar milions de registres,
  feu-ne un cada 10.000 o així.
- Moltes lectures seguides van millor dins d'un sol `View`.
- Cada índex fa més lentes les escriptures. No poseu els que no feu servir.
- Inserir en l'ordre de la clau primària, com passa amb `serial`, és més ràpid i
  ocupa menys.

Següent: [Errors i límits](08-errors.md).
