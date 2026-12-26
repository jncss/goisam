# goisam

[English](README.md) · [Català](README.ca.md) · **Español**

Base de datos embebida para Go: tablas con índices y transacciones en un solo
fichero, sin servidor ni dependencias. Las tablas se definen con
estructuras de Go y tags.

```go
type Client struct {
	ID    int64   `goisam:"id,key,serial"`
	Name  string  `goisam:"name"`
	City  string  `goisam:"city,index"`
	TaxID *string `goisam:"taxid,unique"` // un puntero admite nil
}

db, err := goisam.Open("data.db", nil)
defer db.Close()

clients, err := goisam.OpenStore[Client](db, "clients") // crea la tabla, o la adapta

anna := Client{Name: "Anna", City: "Girona"}
err = clients.Insert(&anna) // anna.ID ya tiene el número asignado

c, err := clients.Get(anna.ID)
c.City = "Vic"
err = clients.Update(&c)

for c, err := range clients.By("city").Eq("Girona").All() {
	fmt.Println(c.Name, err)
}

n, err := clients.Where(func(c *Client) bool { return c.TaxID == nil }).Delete()
```

## Qué ofrece

- **Estructuras con tags**: claves compuestas, numeración automática, índices, valores
  únicos, `nil`, JSON y [referencias](docs/es/06-relations.md#referencias) entre tablas. Si
  cambias la estructura, la tabla se adapta sola.
- **Tablas leídas juntas** con
  [`Join` y `JoinMany`](docs/es/06-relations.md#leer-dos-tablas-juntas).
- **Validación**: un método `Validate` en la estructura decide qué se puede guardar.
- **Consultas** por índice, por rango, con filtros y en cualquier orden, y
  [sumas por grupos](docs/es/04-queries.md#sumar-y-agrupar). Los
  [índices de texto](docs/es/02-structs.md#índices-de-texto) no distinguen mayúsculas ni
  acentos.
- **Transacciones**: se hace todo o nada, y los que leen no esperan nunca a los que
  escriben. [`OpenAll`](docs/es/05-transactions.md#sin-with-openall) pone en ellas todas las
  tablas juntas, con [un campo para cada índice](docs/es/05-transactions.md#un-campo-para-cada-índice) si
  quieres que el compilador compruebe sus nombres.
- **Resistente a los cortes**: si el programa muere o se va la luz, está todo lo que
  se había confirmado. Se prueba con un simulador de cortes de corriente.
- **Varios procesos** a la vez sobre el mismo fichero.
- También **[en memoria](docs/es/07-file.md#en-memoria)**, sin fichero, para tests y datos temporales.
- **Copias de seguridad** comprimidas y comprobadas, con la base de datos en uso.
- **Avisa de lo que va lento**: con un [`Logger`](docs/es/07-file.md#logger), qué línea de tu programa ha
  hecho cada transacción lenta, y si esperaba, trabajaba o guardaba.

## Cuándo es mejor otra cosa

- **Necesitas SQL**, o tienen que abrir el fichero programas en otros lenguajes: usa SQLite, que
  también funciona [sin cgo](https://pkg.go.dev/modernc.org/sqlite).
- **Muchas escrituras pequeñas por segundo desde una sola goroutine, cada una segura en el disco antes de
  seguir.** En eso SQLite es más rápido. En nuestra máquina, con un registro por transacción:
  - Esperando al disco cada vez: goisam hace de 130 a 150 por segundo, y SQLite (`synchronous=FULL`), de
    250 a 420. Pero si escriben 8 goroutines a la vez, goisam hace 470, porque
    [comparten la espera](docs/es/05-transactions.md#goroutines), y SQLite, unas 200.
    Aquí están [todas las cifras](compare/README.md) (en inglés).
  - Sin esperarlo: goisam, con [`SyncEvery`](docs/es/07-file.md#syncevery), hace de 16.000 a 20.000, y
    SQLite (`synchronous=NORMAL`), más o menos las mismas. A cambio, se pueden perder las últimas: en los
    dos si se va la luz, y en goisam también si el programa muere.

  Si las puedes agrupar, 100 en cada transacción, goisam hace 12.000 por segundo esperando al disco.
- **Varias máquinas** tienen que usar los mismos datos. goisam no tiene servidor ni réplicas, y no
  funciona en unidades de red: usa PostgreSQL, por ejemplo.
- **El fichero tiene que estar cifrado.** goisam no lo hace: cifra el disco, o los campos desde el
  programa.

## Documentación

**[La guía](docs/es/README.md)** lo explica todo con ejemplos. Para empezar:
[Primeros pasos](docs/es/01-first-steps.md). Para encontrar una función concreta, la
[referencia](docs/es/12-reference.md) las tiene todas, con un ejemplo de cada una.

Para modificar el propio goisam, [DESIGN.md](DESIGN.md) (en inglés) explica cómo es por dentro.

En [examples/shop](examples/shop/README.es.md) hay un programa entero: una web de
clientes y facturas.

## Instalarlo

```
go get github.com/jncss/goisam
```

Hace falta Go 1.26 o posterior: goisam funciona con las dos últimas versiones de Go, las mismas que
mantiene Go.

También hay una
[herramienta](docs/es/07-file.md#la-herramienta-goisam) para ver los datos, comprobar,
exportar, importar, compactar, copiar, recuperar y convertir ficheros, borrar tablas o cambiarles el nombre, y escribir sus estructuras de Go:

```
go install github.com/jncss/goisam/cmd/goisam@latest
```

**Versión 0.19.** La API es la prevista para la 1.0, pero hasta entonces ella y el formato del
fichero aún pueden cambiar, si al usarla surge algún problema. Cada cambio se explica en las
[versiones publicadas](https://github.com/jncss/goisam/releases).

## Licencia

[MIT](LICENSE)
