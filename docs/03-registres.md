# 3. Desar i llegir registres

| Mètode | Si ja existeix | Si no existeix |
|---|---|---|
| `Insert` | `ErrDuplicate` | L'afegeix |
| `Update` | El substitueix | `ErrNotFound` |
| `Upsert` | El substitueix | L'afegeix |
| `Delete` | L'esborra | `ErrNotFound`, o `ErrInUse` si un altre hi fa [referència](06-relacions.md#referències) |
| `Get` | El retorna | `ErrNotFound` |

«Existeix» vol dir que hi ha un registre amb la mateixa clau primària.

## Inserir

```go
anna := Client{Nom: "Anna", Ciutat: "Girona", Alta: time.Now()}
if err := clients.Insert(&anna); err != nil {
	return err
}
fmt.Println(anna.ID) // el número assignat
```

Se li passa l'adreça perquè hi pugui escriure el número. Accepta diversos
registres, i **els insereix tots o cap**:

```go
var nous []*Client
for _, nom := range []string{"Biel", "Carla", "David"} {
	nous = append(nous, &Client{Nom: nom, Ciutat: "Vic"})
}
err := clients.Insert(nous...)
```

Inserir-los junts és moltíssim més ràpid que d'un en un, perquè només s'espera el
disc un cop. Vegeu [Velocitat](07-fitxer.md#velocitat).

## Llegir

```go
c, err := clients.Get(7)
if errors.Is(err, goisam.ErrNotFound) {
	fmt.Println("no hi ha cap client 7")
	return nil
}
if err != nil {
	return err
}
fmt.Println(c.Nom)
```

Si la clau té diversos camps, es donen tots en ordre:

```go
linia, err := linies.Get(facturaID, 1)
```

`Get` retorna una còpia: modificar-la no canvia la base de dades fins que crideu
`Update`.

## Modificar

```go
c, err := clients.Get(7)
if err != nil {
	return err
}
c.Ciutat = "Olot"
err = clients.Update(&c)
```

`Update` substitueix el registre sencer. Per això cal llegir-lo primer: si en
féssiu un de nou amb només l'ID i la ciutat, la resta de camps quedarien a zero.

Entre el `Get` i l'`Update`, una altra goroutine podria haver modificat el mateix
client, i es perdria el seu canvi. Si pot passar, feu-ho en
[una transacció](05-transaccions.md), o amb una consulta, que ja ho és:

```go
_, err := clients.By("").Eq(7).Update(func(c *Client) { c.Ciutat = "Olot" })
```

La clau primària no es pot modificar. Cal esborrar el registre i inserir-ne un
altre, dins d'una transacció.

## Inserir o modificar

`Upsert` va bé per carregar dades que poden venir repetides, com quan se
sincronitza amb un altre sistema:

```go
type Producte struct {
	Codi string `goisam:"codi,key"`
	Nom  string `goisam:"nom"`
}

productes, err := goisam.OpenStore[Producte](db, "productes")
if err != nil {
	return err
}
err = productes.Upsert(&Producte{"A1", "Cadira"}, &Producte{"A2", "Taula"})
```

## Esborrar

```go
err := clients.Delete(7)
if errors.Is(err, goisam.ErrNotFound) {
	err = nil // ja no hi era
}
```

Per modificar o esborrar molts registres alhora, vegeu
[Consultes](04-consultes.md#modificar-i-esborrar-en-bloc).

## Repetits

`ErrDuplicate` surt tant si es repeteix la clau primària com un camp `unique`. El
text de l'error diu quin:

```go
nif := "12345678Z"
err := clients.Insert(&Client{Nom: "Eva", NIF: &nif})
if errors.Is(err, goisam.ErrDuplicate) {
	return fmt.Errorf("aquest NIF ja és d'un altre client: %w", err)
}
```

Següent: [Consultes](04-consultes.md).
