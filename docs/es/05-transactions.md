# 5. Transacciones

[English](../en/05-transactions.md) · [Català](../ca/05-transactions.md) · **Español**

Una transacción agrupa operaciones para que se hagan todas o ninguna, y para que nadie
vea un estado a medias.

Cada método de un `Store` ya es una transacción. Solo hay que pensar en ello cuando
quieres juntar varios.

## Escribir: `Update`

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

- Si la función devuelve `nil`, se guarda todo.
- Si devuelve un error, o hay un `panic`, no se guarda nada, y `db.Update` devuelve
  ese error.

## Usa siempre `With`

`clients.With(tx)` es la misma tabla, pero dentro de la transacción. La primera línea
de la función debería ser siempre esta, con el mismo nombre de variable: así
la otra queda tapada y no te puedes equivocar.

Si te olvidas, la operación devuelve `ErrNeedWith` enseguida, tanto si escribe como
si lee. Solo no se detecta si lo haces desde otra goroutine: entonces
escribir espera 30 segundos y da `ErrBusy`, y leer no ve los cambios que la
transacción todavía no ha guardado.

Pasa lo mismo si llamas a una función tuya que use el `Store` de fuera. Lo
mejor es que reciba el `Store` como parámetro:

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

Funciona igual con `deactivate(clients, 7)` que con `deactivate(clients.With(tx), 7)`.

## Sin `With`: `OpenAll`

Si el programa tiene más de una tabla, lo más cómodo es ponerlas todas en una
estructura. `goisam.Tables` se incrusta en ella con el nombre de la misma estructura, y el
tag de cada campo es el nombre de la tabla:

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

// Fuera de una transacción, cada operación es la suya propia.
anna, err := shop.Clients.Get(7)
if err != nil {
	return err
}

// Dentro, s ya trae todas las tablas listas.
err = shop.Update(func(s *Shop) error {
	anna.Zone++
	if err := s.Clients.Update(&anna); err != nil {
		return err
	}
	return s.Invoices.Insert(&Invoice{ClientID: anna.ID, Date: time.Now()})
})
```

- `OpenAll` crea o adapta todas las tablas en una sola transacción: si una no encaja,
  no toca ninguna. Con [`MustExist`](07-file.md#mustexist) no las crea.
- `shop.View` hace lo mismo para leer.
- `shop.Update` es la transacción, y `s.Clients.Update(&anna)` sustituye un registro, como
  hace `clients.Update` fuera: comparten el nombre pero no el trabajo.
- Dentro de una transacción, `s.Update` y `s.View` **continúan en ella**, en lugar de abrir
  otra. Puedes escribir métodos de `Shop` que usen `Update` y llamarlos
  solos o desde otro. El ejemplo de [Relacionar tablas](06-relations.md) lo hace.
- Sin tag, la tabla se llama como el campo. Con `goisam:"-"`, el campo no se abre.
- La estructura puede tener otros campos. Dentro de una transacción, `s` es una copia: si
  cambias en ella uno de esos campos, fuera no se verá. Un `sync.Mutex`, por ejemplo,
  tiene que estar como puntero.
- `shop.With(tx)` sirve si ya tienes una `tx` de `db.Update`.

### Un campo para cada índice

El nombre del índice en `By("client")` es un texto: si está mal escrito, el programa compila, y
el error sale cuando se hace esa consulta. Si la estructura tiene un campo `goisam.Query` para
el índice, el nombre solo se escribe una vez, en su tag, con el de la tabla:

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
n, err := shop.InvoicesByClient.Eq(7).Count() // lo mismo que shop.Invoices.By("client")
fmt.Println(n, err)
```

- Si el nombre del campo está mal escrito, el programa no compila. Si lo está el del índice en el
  tag, `OpenAll` da `ErrNoIndex` y no toca ninguna tabla.
- Es una consulta como la que devuelve `By`: `Eq`, `Where`, `Reverse` o `GroupBy` funcionan igual, y
  no cambian el campo.
- Dentro de una transacción, usa la de `s`, como con las tablas: `s.InvoicesByClient`.
- Los tipos de los valores se siguen comprobando al hacer la consulta: `Eq("siete")` compila.
- Es opcional, y `By` sigue sirviendo.

## Devuelve los errores

Dentro de una transacción, una operación que falla (por ejemplo, un `Insert` con la clave
repetida) no deshace las anteriores. Si quieres deshacer todo lo que se ha hecho, devuelve
el error. Si lo quieres ignorar, puedes continuar:

```go
err := db.Update(func(tx *goisam.Tx) error {
	clients := clients.With(tx)
	for _, name := range []string{"Anna", "Biel"} {
		err := clients.Insert(&Client{Name: name})
		if errors.Is(err, goisam.ErrDuplicate) {
			continue // ya estaba: se sigue con los demás
		}
		if err != nil {
			return err // se deshace todo
		}
	}
	return nil
})
```

Cuidado: un `Insert` de varios registros, o un `Update` o `Delete` de una consulta,
dentro de una transacción puede fallar cuando ya ha hecho unos cuantos. Si ignoras el error,
esos se guardarán.

## Leer: `View`

Para leer varias cosas que tienen que cuadrar entre ellas:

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

Dentro de un `View`, todo se ve tal como era cuando ha empezado, aunque mientras tanto
alguien más escriba. También va más deprisa que hacer muchas lecturas sueltas.

Intentar escribir dentro de un `View` da `ErrReadOnly`.

## Quién espera a quién

- **Solo hay un `Update` a la vez.** Los demás esperan su turno.
- **Los `View` no esperan nunca**, ni hacen esperar a nadie. Puede haber tantos como
  haga falta a la vez.

Por eso conviene que los `Update` sean cortos. No hagas en ellos peticiones de red ni
esperes al usuario: prepara antes lo que haga falta.

Los `View` también tienen que ser cortos, por otra razón: mientras hay uno abierto, no
se puede reutilizar el espacio que se va liberando y el fichero crece. Cuenta como un
`View` abierto un `for` sobre `All()`, mientras dura el bucle.

Si hay `Update` de más de 30 segundos, sube `Options.BusyTimeout`.

## Cancelar

`UpdateContext` y `ViewContext` son `Update` y `View` con un `context.Context`. Cuando se acaba,
se detienen: mientras esperan el turno, mientras las consultas de la función leen, y justo antes
del commit. Entonces no se guarda nada, y devuelven `ctx.Err()`:

```go
// ctx es, por ejemplo, el r.Context() de una petición HTTP
err := db.UpdateContext(ctx, func(tx *goisam.Tx) error {
	return clients.With(tx).Insert(&Client{Name: "Anna"})
})
if errors.Is(err, context.Canceled) {
	return nil // el cliente se ha ido: no se ha guardado nada
}
```

- Una vez ha empezado el commit, continúa hasta el final.
- Dentro de la función, `tx.Context()` devuelve el contexto.
- Con `OpenAll`, están `shop.UpdateContext` y `shop.ViewContext`.
- Para una consulta sola, está [`WithContext`](04-queries.md#cancelar).
- Lo que lee todo el fichero también se puede detener: `db.CheckContext`, `db.CopyToContext`,
  `db.BackupContext`, `goisam.RestoreContext` y `goisam.UpgradeContext`. No queda ningún fichero a medias.

## Goroutines

`DB`, `Store` y `Query` se pueden usar desde varias goroutines a la vez. Lo
que viene de una transacción (`tx` y los `Store` hechos con `With`) es solo de la
goroutine que ha recibido la función, y solo mientras dura.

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

Escriben una detrás de otra, pero **comparten la espera del disco**: las que hacen el commit mientras el
disco está ocupado llegan a él todas juntas la vez siguiente. Por eso un servidor web con muchas
escrituras pequeñas va mucho más deprisa que una goroutine que las haga de una en una. Con una sola no
hay nada que compartir.

- `Update` sigue volviendo solo cuando sus datos están en el disco.
- Quien lee solo ve lo que ya está allí. Una escritura que viene después ve todo lo anterior, y no
  acaba hasta que eso también está en el disco.
- Con [`Shared`](07-file.md#varios-procesos), cada `Update` espera por su cuenta.

## Modificar mientras se recorre

Fuera de una transacción se puede hacer: el bucle ve los datos tal como eran al empezar.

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

Pero cada `Update` es una transacción propia, que espera al disco. Para un cambio en
bloque, es más rápido y seguro `clients.By("").Update(...)`. Véase
[Modificar y borrar en bloque](04-queries.md#modificar-y-borrar-en-bloque).

Dentro de una transacción, si cambias los campos del índice que estás recorriendo, un
registro puede volver a salir más adelante.

Siguiente: [Relacionar tablas](06-relations.md).
