# 9. Recetas

[English](../en/09-recipes.md) · [Català](../ca/09-recipes.md) · **Español**

## Paginación

La manera rápida es recordar la última clave y continuar después. Cuesta lo mismo para
la primera página que para la mil:

```go
func page(clients *goisam.Store[Client], lastID int64) ([]Client, error) {
	return clients.By("").After(lastID).Limit(20).Slice()
}
```

La primera llamada es `page(clients, 0)`, y las siguientes con el ID del último cliente
recibido. Para otro índice hay que añadir la clave primaria, que deshace los empates:

```go
func pageByCity(clients *goisam.Store[Client], last *Client) ([]Client, error) {
	q := clients.By("city").Limit(20)
	if last != nil {
		q = q.After(last.City, last.ID)
	}
	return q.Slice()
}
```

## Buscar por prefijo

Con un índice que empiece por el campo de texto, o que lo tenga después de los campos que se
dan enteros:

```go
func byPrefix(clients *goisam.Store[Client], city, prefix string) ([]Client, error) {
	return clients.By("city_name").Prefix(city, prefix).Slice()
}
```

## Buscar sin acentos ni mayúsculas

Para buscar el texto entero, o por cómo empieza, pon un
[índice de texto](02-structs.md#índices-de-texto). Va bien para completar lo que se
escribe en una casilla de búsqueda:

```go
type Person struct {
	ID   int64  `goisam:"id,key,serial"`
	Name string `goisam:"name,index:text"`
}

func complete(people *goisam.Store[Person], typed string) ([]Person, error) {
	return people.By("name").Prefix(typed).Limit(10).Slice()
}
```

Para encontrarlo en medio del texto hay que mirar todos los registros:

```go
func contains(clients *goisam.Store[Client], text string) ([]Client, error) {
	text = goisam.Fold(text)
	return clients.Where(func(c *Client) bool {
		return strings.Contains(goisam.Fold(c.Name), text)
	}).Slice()
}
```

## Contadores

Leer y escribir en una sola transacción. Aunque vayan muchas goroutines
a la vez, no se pierde ninguno:

```go
type Counter struct {
	Name string `goisam:"name,key"`
	N    int64  `goisam:"n"`
}

func add(db *goisam.DB, counters *goisam.Store[Counter], name string) (int64, error) {
	var n int64
	err := db.Update(func(tx *goisam.Tx) error {
		counters := counters.With(tx)
		c, err := counters.Get(name)
		if err != nil && !errors.Is(err, goisam.ErrNotFound) {
			return err
		}
		c.Name = name // si no estaba, todo vale cero
		c.N++
		n = c.N
		return counters.Upsert(&c)
	})
	return n, err
}
```

## Evitar pisar cambios

Si un usuario edita una ficha durante minutos, no se puede tener una transacción abierta
todo el rato. Un número de versión detecta si alguien más la ha guardado mientras tanto:

```go
type Card struct {
	ID      int64  `goisam:"id,key,serial"`
	Version int    `goisam:"version"`
	Text    string `goisam:"text"`
}

var errChanged = errors.New("somebody else has modified the card")

func save(db *goisam.DB, cards *goisam.Store[Card], c *Card) error {
	return db.Update(func(tx *goisam.Tx) error {
		cards := cards.With(tx)
		current, err := cards.Get(c.ID)
		if err != nil {
			return err
		}
		if current.Version != c.Version {
			return errChanged
		}
		updated := *c
		updated.Version++
		if err := cards.Update(&updated); err != nil {
			return err
		}
		*c = updated
		return nil
	})
}
```

## Cargar un fichero grande

Por lotes, para que no haga falta tenerlo todo en memoria. Si se corta a medias, los lotes
anteriores ya están guardados:

```go
func load(clients *goisam.Store[Client], r io.Reader) error {
	rows := csv.NewReader(r)
	var batch []*Client
	for {
		row, err := rows.Read()
		end := err == io.EOF
		if err != nil && !end {
			return err
		}
		if !end {
			if len(row) < 2 {
				return fmt.Errorf("missing columns: %q", row)
			}
			batch = append(batch, &Client{Name: row[0], City: row[1]})
		}
		if len(batch) == 10000 || end {
			if err := clients.Insert(batch...); err != nil {
				return err
			}
			batch = batch[:0]
		}
		if end {
			return nil
		}
	}
}
```

## Datos que caducan

Con un índice en la fecha, borrar los antiguos no lee el resto:

```go
type Session struct {
	Key     string    `goisam:"key,key"`
	Expires time.Time `goisam:"expires,index"`
}

func clean(sessions *goisam.Store[Session]) (int, error) {
	return sessions.By("expires").To(time.Now()).Delete()
}
```

## Un servidor web

El `Store` se comparte entre todas las peticiones:

```go
func server(clients *goisam.Store[Client]) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /clients/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.Error(w, "invalid identifier", http.StatusBadRequest)
			return
		}
		c, err := clients.Get(id)
		switch {
		case errors.Is(err, goisam.ErrNotFound):
			http.NotFound(w, r)
		case err != nil:
			log.Print(err)
			http.Error(w, "internal error", http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(c)
		}
	})
	return mux
}
```

## Tests

Cada test con su fichero temporal. `NoSync` los hace ir mucho más deprisa:

```go
func newDB(t *testing.T) *goisam.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	db, err := goisam.Open(path, &goisam.Options{NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
```

Siguiente: [Tablas sin estructuras](10-dynamic-tables.md).
