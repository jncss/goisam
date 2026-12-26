# 5. Transaccions

[English](../en/05-transactions.md) · **Català** · [Español](../es/05-transactions.md)

Una transacció agrupa operacions perquè es facin totes o cap, i perquè ningú no
vegi un estat a mitges.

Cada mètode d'un `Store` ja és una transacció. Només cal pensar-hi quan en voleu
ajuntar diversos.

## Escriure: `Update`

```go
err := db.Update(func(tx *goisam.Tx) error {
	clients := clients.With(tx)
	invoices := invoices.With(tx)

	c, err := clients.Get(7)
	if err != nil {
		return err
	}
	c.Zone++
	if err := clients.Update(&c); err != nil {
		return err
	}
	return invoices.Insert(&Invoice{ClientID: c.ID, Date: time.Now()})
})
```

- Si la funció retorna `nil`, es desa tot.
- Si retorna un error, o hi ha un `panic`, no es desa res, i `db.Update` retorna
  aquest error.

## Feu servir sempre `With`

`clients.With(tx)` és la mateixa taula, però dins de la transacció. La primera línia
de la funció hauria de ser sempre aquesta, amb el mateix nom de variable: així
l'altra queda tapada i no us podeu equivocar.

Si us en descuideu, l'operació retorna `ErrNeedWith` de seguida, tant si escriu com
si llegeix. Només no es detecta si ho feu des d'una altra goroutine: llavors
escriure espera 30 segons i dona `ErrBusy`, i llegir no veu els canvis que la
transacció encara no ha desat.

Passa el mateix si crideu una funció vostra que faci servir el `Store` de fora. El
millor és que rebi el `Store` com a paràmetre:

```go
func deactivate(clients *goisam.Store[Client], id int64) error {
	c, err := clients.Get(id)
	if err != nil {
		return err
	}
	c.Inactive = true
	return clients.Update(&c)
}
```

Funciona igual amb `deactivate(clients, 7)` que amb `deactivate(clients.With(tx), 7)`.

## Sense `With`: `OpenAll`

Si el programa té més d'una taula, el més còmode és posar-les totes en una
estructura. `goisam.Tables` s'hi incrusta amb el nom de la mateixa estructura, i el
tag de cada camp és el nom de la taula:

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

// Fora d'una transacció, cada operació és la seva pròpia.
anna, err := shop.Clients.Get(7)
if err != nil {
	return err
}

// Dins, s ja porta totes les taules a punt.
err = shop.Update(func(s *Shop) error {
	anna.Zone++
	if err := s.Clients.Update(&anna); err != nil {
		return err
	}
	return s.Invoices.Insert(&Invoice{ClientID: anna.ID, Date: time.Now()})
})
```

- `OpenAll` crea o adapta totes les taules en una sola transacció: si una no encaixa,
  no en toca cap. Amb [`MustExist`](07-file.md#mustexist) no en crea.
- `shop.View` fa el mateix per llegir.
- `shop.Update` és la transacció, i `s.Clients.Update(&anna)` substitueix un registre, com
  fa `clients.Update` fora: comparteixen el nom però no la feina.
- Dins d'una transacció, `s.Update` i `s.View` **hi continuen**, en lloc d'obrir-ne una
  altra. Podeu escriure mètodes de `Shop` que facin servir `Update` i cridar-los
  sols o des d'un altre. L'exemple de [Relacionar taules](06-relations.md) ho fa.
- Sense tag, la taula es diu com el camp. Amb `goisam:"-"`, el camp no s'obre.
- L'estructura pot tenir altres camps. Dins d'una transacció, `s` n'és una còpia: si
  hi canvieu un d'aquests camps, fora no es veurà. Un `sync.Mutex`, per exemple, hi
  ha de ser com a punter.
- `shop.With(tx)` serveix si ja teniu una `tx` de `db.Update`.

### Un camp per a cada índex

El nom de l'índex a `By("client")` és un text: si està mal escrit, el programa compila, i
l'error surt quan es fa aquella consulta. Si l'estructura té un camp `goisam.Query` per a
l'índex, el nom només s'escriu un cop, al seu tag, amb el de la taula:

```go
type Shop struct {
	goisam.Tables[Shop]
	Clients  *goisam.Store[Client]  `goisam:"clients"`
	Invoices *goisam.Store[Invoice] `goisam:"invoices"`

	InvoicesByClient goisam.Query[Invoice] `goisam:"invoices,index=client"`
}

shop, err := goisam.OpenAll[Shop](db)
if err != nil {
	return err
}
n, err := shop.InvoicesByClient.Eq(7).Count() // el mateix que shop.Invoices.By("client")
fmt.Println(n, err)
```

- Si el nom del camp està mal escrit, el programa no compila. Si ho està el de l'índex al tag,
  `OpenAll` dona `ErrNoIndex` i no toca cap taula.
- És una consulta com la que torna `By`: `Eq`, `Where`, `Reverse` o `GroupBy` funcionen igual, i
  no canvien el camp.
- Dins d'una transacció, feu servir la de `s`, com amb les taules: `s.InvoicesByClient`.
- Els tipus dels valors es continuen comprovant en fer la consulta: `Eq("set")` compila.
- És opcional, i `By` continua servint.

## Retorneu els errors

Dins d'una transacció, una operació que falla (per exemple, un `Insert` amb la clau
repetida) no desfà les anteriors. Si en voleu desfer tot el que s'ha fet, retorneu
l'error. Si el voleu ignorar, podeu continuar:

```go
err := db.Update(func(tx *goisam.Tx) error {
	clients := clients.With(tx)
	for _, name := range []string{"Anna", "Biel"} {
		err := clients.Insert(&Client{Name: name})
		if errors.Is(err, goisam.ErrDuplicate) {
			continue // ja hi era: es continua amb els altres
		}
		if err != nil {
			return err // es desfà tot
		}
	}
	return nil
})
```

Compte: un `Insert` de diversos registres, o un `Update` o `Delete` d'una consulta,
dins d'una transacció pot fallar quan ja n'ha fet uns quants. Si ignoreu l'error,
aquests es desaran.

## Llegir: `View`

Per llegir diverses coses que han de quadrar entre elles:

```go
err := db.View(func(tx *goisam.Tx) error {
	clients, invoices := clients.With(tx), invoices.With(tx)
	c, err := clients.Get(7)
	if err != nil {
		return err
	}
	n, err := invoices.By("client").Eq(c.ID).Count()
	if err != nil {
		return err
	}
	fmt.Println(c.Name, "has", n, "invoices")
	return nil
})
```

Dins d'un `View`, tot es veu tal com era quan ha començat, encara que mentrestant
algú altre hi escrigui. També va més de pressa que fer moltes lectures soltes.

Intentar escriure dins d'un `View` dona `ErrReadOnly`.

## Qui espera qui

- **Només hi ha un `Update` alhora.** Els altres esperen el seu torn.
- **Els `View` no esperen mai**, ni fan esperar ningú. N'hi pot haver tants com
  calgui alhora.

Per això convé que els `Update` siguin curts. No hi feu peticions de xarxa ni hi
espereu l'usuari: prepareu abans el que calgui.

Els `View` també han de ser curts, per una altra raó: mentre n'hi ha un d'obert, no
es pot reutilitzar l'espai que es va alliberant i el fitxer creix. Compta com un
`View` obert un `for` sobre `All()`, mentre dura el bucle.

Si hi ha `Update` de més de 30 segons, apugeu `Options.BusyTimeout`.

## Cancel·lar

`UpdateContext` i `ViewContext` són `Update` i `View` amb un `context.Context`. Quan s'acaba,
s'aturen: mentre esperen el torn, mentre les consultes de la funció llegeixen, i just abans
del commit. Llavors no es desa res, i retornen `ctx.Err()`:

```go
// ctx és, per exemple, el r.Context() d'una petició HTTP
err := db.UpdateContext(ctx, func(tx *goisam.Tx) error {
	return clients.With(tx).Insert(&Client{Name: "Anna"})
})
if errors.Is(err, context.Canceled) {
	return nil // el client se n'ha anat: no s'ha desat res
}
```

- Un cop ha començat el commit, continua fins al final.
- Dins de la funció, `tx.Context()` torna el context.
- Amb `OpenAll`, hi ha `shop.UpdateContext` i `shop.ViewContext`.
- Per a una consulta sola, hi ha [`WithContext`](04-queries.md#cancellar).
- El que llegeix tot el fitxer també es pot aturar: `db.CheckContext`, `db.CopyToContext`,
  `db.BackupContext`, `goisam.RestoreContext` i `goisam.UpgradeContext`. No queda cap fitxer a mitges.

## Goroutines

`DB`, `Store` i `Query` es poden fer servir des de diverses goroutines alhora. El
que ve d'una transacció (`tx` i els `Store` fets amb `With`) és només de la
goroutine que ha rebut la funció, i només mentre dura.

```go
var wg sync.WaitGroup
for i := range 10 {
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := clients.Insert(&Client{Name: fmt.Sprint("Client ", i)}); err != nil {
			log.Print(err)
		}
	}()
}
wg.Wait()
```

Escriuen l'una darrere l'altra, però **comparteixen l'espera del disc**: les que fan el commit mentre
el disc està ocupat hi arriben totes juntes la vegada següent. Per això un servidor web amb moltes
escriptures petites va molt més de pressa que una goroutine que les faci d'una en una. Amb una de sola
no hi ha res a compartir.

- `Update` continua tornant només quan les seves dades són al disc.
- Qui llegeix només veu el que ja hi és. Una escriptura que ve després veu tot el que hi ha abans, i no
  acaba fins que això també és al disc.
- Amb [`Shared`](07-file.md#diversos-processos), cada `Update` espera pel seu compte.

## Modificar mentre es recorre

Fora d'una transacció es pot fer: el bucle veu les dades tal com eren en començar.

```go
for c, err := range clients.All() {
	if err != nil {
		return err
	}
	c.Zone = len(c.City)
	if err := clients.Update(&c); err != nil {
		return err
	}
}
```

Però cada `Update` és una transacció pròpia, que espera el disc. Per a un canvi en
bloc, és més ràpid i segur `clients.By("").Update(...)`. Vegeu
[Modificar i esborrar en bloc](04-queries.md#modificar-i-esborrar-en-bloc).

Dins d'una transacció, si canvieu els camps de l'índex que esteu recorrent, un
registre pot tornar a sortir més endavant.

Següent: [Relacionar taules](06-relations.md).
