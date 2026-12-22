# 9. Receptes

[English](../en/09-recipes.md) · **Català** · [Español](../es/09-recipes.md)

## Paginació

`AfterRecord` continua després d'un registre, en l'ordre que tingui la consulta. Per exemple, amb
un índex a la data de les factures:

```go
func page(invoices *goisam.Store[Invoice], last *Invoice) ([]Invoice, error) {
	return invoices.By("date").AfterRecord(last).Limit(20).Slice()
}
```

La primera pàgina és `page(invoices, nil)`, i per a les següents se li dona l'última factura de
la pàgina anterior. Amb un índex costa el mateix per a la primera pàgina que per a la mil.

- Serveix amb qualsevol consulta, també amb `Eq`, `Where` o `Reverse`. Amb `OrderBy` també, però
  cada pàgina ha de llegir tots els registres.
- No se'n repeteix ni se'n salta cap, encara que n'hi hagi amb la mateixa data, o que mentrestant
  algú insereixi o esborri factures.
- Per a la pàgina anterior, feu servir `Reverse()` amb la primera factura de l'actual. Surten del
  revés: gireu-les amb `slices.Reverse`.

En una pàgina web, n'hi ha prou que l'enllaç porti l'ID de l'última:

```go
func clientPage(invoices *goisam.Store[Invoice], clientID, lastID int64) ([]Invoice, error) {
	var last *Invoice // nil = la primera pàgina
	if lastID != 0 {
		inv, err := invoices.Get(lastID)
		if err != nil {
			return nil, err
		}
		last = &inv
	}
	return invoices.By("client").Eq(clientID).AfterRecord(last).Limit(20).Slice()
}
```

## Cercar per prefix

Amb un índex que comenci pel camp de text, o que el tingui després dels camps que es
donen sencers:

```go
func byPrefix(clients *goisam.Store[Client], city, prefix string) ([]Client, error) {
	return clients.By("city_name").Prefix(city, prefix).Slice()
}
```

## Cercar sense accents ni majúscules

Per cercar el text sencer, o per com comença, poseu-hi un
[índex de text](02-structs.md#índexs-de-text). Va bé per completar el que
s'escriu en una casella de cerca:

```go
type Person struct {
	ID   int64  `goisam:"id,key,serial"`
	Name string `goisam:"name,index:text"`
}

func complete(people *goisam.Store[Person], typed string) ([]Person, error) {
	return people.By("name").Prefix(typed).Limit(10).Slice()
}
```

Per trobar-lo al mig del text s'han de mirar tots els registres:

```go
func contains(clients *goisam.Store[Client], text string) ([]Client, error) {
	text = goisam.Fold(text)
	return clients.Where(func(c *Client) bool {
		return strings.Contains(goisam.Fold(c.Name), text)
	}).Slice()
}
```

## Comptadors

Llegir i escriure en una sola transacció. Encara que hi vagin moltes goroutines
alhora, no se'n perd cap:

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
		c.Name = name // si no hi era, és tot a zero
		c.N++
		n = c.N
		return counters.Upsert(&c)
	})
	return n, err
}
```

## Evitar trepitjar canvis

Si un usuari edita una fitxa durant minuts, no es pot tenir una transacció oberta
tota l'estona. Un número de versió detecta si algú altre l'ha desada mentrestant:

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

## Carregar un fitxer gran

Per lots, perquè no calgui tenir-ho tot en memòria. Si es talla a mitges, els lots
anteriors ja són desats:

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

## Dades que caduquen

Amb un índex a la data, esborrar les antigues no llegeix la resta:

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

El `Store` es comparteix entre totes les peticions:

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

Cada test amb la seva base de dades [en memòria](07-file.md#en-memòria), sense fitxers per esborrar:

```go
func newDB(t *testing.T) *goisam.DB {
	t.Helper()
	db, err := goisam.OpenMemory(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
```

Si el test ha de tancar la base de dades i tornar-la a obrir, li cal un fitxer: feu servir
`goisam.Open(filepath.Join(t.TempDir(), "test.db"), &goisam.Options{NoSync: true})`. `NoSync` el
fa anar molt més de pressa.

Següent: [Taules sense estructures](10-dynamic-tables.md).
