# 5. Transaccions

Una transacció agrupa operacions perquè es facin totes o cap, i perquè ningú no
vegi un estat a mitges.

Cada mètode d'un `Store` ja és una transacció. Només cal pensar-hi quan en voleu
ajuntar diversos.

## Escriure: `Update`

```go
err := db.Update(func(tx *goisam.Tx) error {
	clients := clients.With(tx)
	factures := factures.With(tx)

	c, err := clients.Get(7)
	if err != nil {
		return err
	}
	c.Zona++
	if err := clients.Update(&c); err != nil {
		return err
	}
	return factures.Insert(&Factura{ClientID: c.ID, Data: time.Now()})
})
```

- Si la funció retorna `nil`, es desa tot.
- Si retorna un error, o hi ha un `panic`, no es desa res, i `db.Update` retorna
  aquest error.

## Feu servir sempre `With`

`clients.With(tx)` és la mateixa taula, però dins de la transacció. La primera línia
de la funció hauria de ser sempre aquesta, amb el mateix nom de variable: així
l'altra queda tapada i no us podeu equivocar.

Si us en descuideu:

- **Escriure** espera que acabi la transacció on sou, que mai no acabarà. Al cap de
  30 segons dona `ErrBusy`.
- **Llegir** funciona, però no veu els canvis que acabeu de fer.

Passa el mateix si crideu una funció vostra que faci servir el `Store` de fora. El
millor és que rebi el `Store` com a paràmetre:

```go
func baixa(clients *goisam.Store[Client], id int64) error {
	c, err := clients.Get(id)
	if err != nil {
		return err
	}
	c.Baixa = true
	return clients.Update(&c)
}
```

Funciona igual amb `baixa(clients, 7)` que amb `baixa(clients.With(tx), 7)`.

## Retorneu els errors

Dins d'una transacció, una operació que falla (per exemple, un `Insert` amb la clau
repetida) no desfà les anteriors. Si en voleu desfer tot el que s'ha fet, retorneu
l'error. Si el voleu ignorar, podeu continuar:

```go
err := db.Update(func(tx *goisam.Tx) error {
	clients := clients.With(tx)
	for _, nom := range []string{"Anna", "Biel"} {
		err := clients.Insert(&Client{Nom: nom})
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
	clients, factures := clients.With(tx), factures.With(tx)
	c, err := clients.Get(7)
	if err != nil {
		return err
	}
	n, err := factures.By("client").Eq(c.ID).Count()
	if err != nil {
		return err
	}
	fmt.Println(c.Nom, "té", n, "factures")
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
		if err := clients.Insert(&Client{Nom: fmt.Sprint("Client ", i)}); err != nil {
			log.Print(err)
		}
	}()
}
wg.Wait()
```

## Modificar mentre es recorre

Fora d'una transacció es pot fer: el bucle veu les dades tal com eren en començar.

```go
for c, err := range clients.All() {
	if err != nil {
		return err
	}
	c.Zona = len(c.Ciutat)
	if err := clients.Update(&c); err != nil {
		return err
	}
}
```

Però cada `Update` és una transacció pròpia, que espera el disc. Per a un canvi en
bloc, és més ràpid i segur `clients.By("").Update(...)`. Vegeu
[Modificar i esborrar en bloc](04-consultes.md#modificar-i-esborrar-en-bloc).

Dins d'una transacció, si canvieu els camps de l'índex que esteu recorrent, un
registre pot tornar a sortir més endavant.

Següent: [Relacionar taules](06-relacions.md).
