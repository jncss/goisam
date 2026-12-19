# 9. Receptes

## Paginació

La manera ràpida és recordar l'última clau i continuar després. Costa el mateix per
a la primera pàgina que per a la mil:

```go
func pagina(clients *goisam.Store[Client], ultimID int64) ([]Client, error) {
	return clients.By("").After(ultimID).Limit(20).Slice()
}
```

La primera crida és `pagina(clients, 0)`, i les següents amb l'ID de l'últim client
rebut. Per a un altre índex cal afegir-hi la clau primària, que desfà els empats:

```go
func paginaPerCiutat(clients *goisam.Store[Client], ultim *Client) ([]Client, error) {
	q := clients.By("ciutat").Limit(20)
	if ultim != nil {
		q = q.After(ultim.Ciutat, ultim.ID)
	}
	return q.Slice()
}
```

## Cercar per prefix

Amb un índex que comenci pel camp de text:

```go
func perPrefix(clients *goisam.Store[Client], ciutat, prefix string) ([]Client, error) {
	const ultim = "\U0010FFFF" // va després de qualsevol lletra
	return clients.By("ciutat_nom").From(ciutat, prefix).To(ciutat, prefix+ultim).Slice()
}
```

## Cercar sense accents ni majúscules

Per cercar el text sencer, o per com comença, poseu-hi un
[índex de text](02-estructures.md#índexs-de-text). Va bé per completar el que
s'escriu en una casella de cerca:

```go
type Persona struct {
	ID  int64  `goisam:"id,key,serial"`
	Nom string `goisam:"nom,index:text"`
}

func completar(gent *goisam.Store[Persona], escrit string) ([]Persona, error) {
	return gent.By("nom").From(escrit).To(escrit + "\U0010FFFF").Limit(10).Slice()
}
```

Per trobar-lo al mig del text s'han de mirar tots els registres:

```go
func conte(clients *goisam.Store[Client], text string) ([]Client, error) {
	text = goisam.Fold(text)
	return clients.Where(func(c *Client) bool {
		return strings.Contains(goisam.Fold(c.Nom), text)
	}).Slice()
}
```

## Comptadors

Llegir i escriure en una sola transacció. Encara que hi vagin moltes goroutines
alhora, no se'n perd cap:

```go
type Comptador struct {
	Nom string `goisam:"nom,key"`
	N   int64  `goisam:"n"`
}

func sumar(db *goisam.DB, comptadors *goisam.Store[Comptador], nom string) (int64, error) {
	var n int64
	err := db.Update(func(tx *goisam.Tx) error {
		comptadors := comptadors.With(tx)
		c, err := comptadors.Get(nom)
		if err != nil && !errors.Is(err, goisam.ErrNotFound) {
			return err
		}
		c.Nom = nom // si no hi era, és tot a zero
		c.N++
		n = c.N
		return comptadors.Upsert(&c)
	})
	return n, err
}
```

## Evitar trepitjar canvis

Si un usuari edita una fitxa durant minuts, no es pot tenir una transacció oberta
tota l'estona. Un número de versió detecta si algú altre l'ha desada mentrestant:

```go
type Fitxa struct {
	ID     int64  `goisam:"id,key,serial"`
	Versio int    `goisam:"versio"`
	Text   string `goisam:"text"`
}

var errCanviada = errors.New("algú altre ha modificat la fitxa")

func desar(db *goisam.DB, fitxes *goisam.Store[Fitxa], f *Fitxa) error {
	return db.Update(func(tx *goisam.Tx) error {
		fitxes := fitxes.With(tx)
		actual, err := fitxes.Get(f.ID)
		if err != nil {
			return err
		}
		if actual.Versio != f.Versio {
			return errCanviada
		}
		nova := *f
		nova.Versio++
		if err := fitxes.Update(&nova); err != nil {
			return err
		}
		*f = nova
		return nil
	})
}
```

## Carregar un fitxer gran

Per lots, perquè no calgui tenir-ho tot en memòria. Si es talla a mitges, els lots
anteriors ja són desats:

```go
func carregar(clients *goisam.Store[Client], r io.Reader) error {
	files := csv.NewReader(r)
	var lot []*Client
	for {
		fila, err := files.Read()
		final := err == io.EOF
		if err != nil && !final {
			return err
		}
		if !final {
			if len(fila) < 2 {
				return fmt.Errorf("falten columnes: %q", fila)
			}
			lot = append(lot, &Client{Nom: fila[0], Ciutat: fila[1]})
		}
		if len(lot) == 10000 || final {
			if err := clients.Insert(lot...); err != nil {
				return err
			}
			lot = lot[:0]
		}
		if final {
			return nil
		}
	}
}
```

## Dades que caduquen

Amb un índex a la data, esborrar les antigues no llegeix la resta:

```go
type Sessio struct {
	Clau   string    `goisam:"clau,key"`
	Caduca time.Time `goisam:"caduca,index"`
}

func netejar(sessions *goisam.Store[Sessio]) (int, error) {
	return sessions.By("caduca").To(time.Now()).Delete()
}
```

## Un servidor web

El `Store` es comparteix entre totes les peticions:

```go
func servidor(clients *goisam.Store[Client]) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /clients/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.Error(w, "identificador incorrecte", http.StatusBadRequest)
			return
		}
		c, err := clients.Get(id)
		switch {
		case errors.Is(err, goisam.ErrNotFound):
			http.NotFound(w, r)
		case err != nil:
			log.Print(err)
			http.Error(w, "error intern", http.StatusInternalServerError)
		default:
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(c)
		}
	})
	return mux
}
```

## Tests

Cada test amb el seu fitxer temporal. `NoSync` els fa anar molt més de pressa:

```go
func novaDB(t *testing.T) *goisam.DB {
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

Següent: [Taules sense estructures](10-taules-dinamiques.md).
