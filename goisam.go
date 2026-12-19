// Package goisam és un motor d'emmagatzematge embegut: taules amb esquema,
// clau primària i índexs secundaris dins d'un sol fitxer, amb transaccions.
//
//	type Client struct {
//		ID     int64  `goisam:"id,key,serial"`
//		Nom    string `goisam:"nom"`
//		Ciutat string `goisam:"ciutat,index"`
//	}
//
//	db, err := goisam.Open("dades.db", nil)
//	...
//	clients, err := goisam.OpenStore[Client](db, "clients")
//	...
//	err = clients.Insert(&Client{Nom: "Anna", Ciutat: "Girona"})
//
// OpenStore explica els tags. Per treballar amb taules definides en temps
// d'execució hi ha Tx.CreateTable, Table i Cursor.
//
// # Transaccions
//
// Només hi ha una transacció d'escriptura alhora (Update espera que acabi
// l'anterior) i tantes de lectura com calgui (View). Les de lectura veuen
// l'estat de quan van començar i no bloquegen ni són bloquejades. Mentre una
// és oberta, però, l'espai que s'allibera no es reutilitza: convé que siguin
// curtes.
//
// Una Tx, les seves taules i els seus cursors només són vàlids dins la funció
// que els rep i des d'una sola goroutine. Cridar Update o Close des de dins d'un
// Update no pot funcionar, perquè s'esperarien a ells mateixos: retornen ErrBusy
// quan passa Options.BusyTimeout.
//
// # Diversos processos
//
// Normalment només un procés pot tenir el fitxer obert, i els altres reben
// ErrLocked. (A Windows encara no es comprova.) Amb Options.Shared el poden
// tenir obert tots els que també ho demanin, amb les mateixes regles que dins
// d'un sol procés: un Update alhora, i tants View com calgui.
package goisam

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jncss/goisam/btree"
	"github.com/jncss/goisam/keyenc"
	"github.com/jncss/goisam/pager"
	"github.com/jncss/goisam/record"
	"github.com/jncss/goisam/table"
)

// Tipus de les taules. Vegeu-ne la documentació al paquet table.
type (
	Def      = table.Def
	Field    = table.Field
	KeyField = table.KeyField
	Index    = table.Index
	Table    = table.Table
	Cursor   = table.Cursor
	Kind     = keyenc.Kind
	Stats    = pager.Stats
)

// Tipus de camp.
const (
	Int64   = keyenc.Int64
	Uint64  = keyenc.Uint64
	Float64 = keyenc.Float64
	String  = keyenc.String
	Bytes   = keyenc.Bytes
	Bool    = keyenc.Bool
)

// Errors que es poden comprovar amb errors.Is.
var (
	ErrNotFound      = table.ErrNotFound
	ErrDuplicate     = table.ErrDuplicate
	ErrRow           = table.ErrRow
	ErrSchema        = table.ErrSchema
	ErrNoTable       = table.ErrNoTable
	ErrTableExists   = table.ErrTableExists
	ErrNoIndex       = table.ErrNoIndex
	ErrIndexExists   = table.ErrIndexExists
	ErrNoSerial      = table.ErrNoSerial
	ErrSerialFull    = table.ErrSerialFull
	ErrReadOnly      = table.ErrReadOnly
	ErrTxBroken      = table.ErrTxBroken
	ErrKeyType       = keyenc.ErrType
	ErrKeyTooLarge   = btree.ErrKeyTooLarge
	ErrValueTooLarge = btree.ErrValueTooLarge
	ErrLocked        = pager.ErrLocked
	ErrNoShared      = pager.ErrNoShared
	ErrClosed        = pager.ErrClosed
	ErrTxDone        = pager.ErrTxDone
	ErrFailed        = pager.ErrFailed

	// ErrBusy indica que una altra transacció d'escriptura ha trigat més de
	// Options.BusyTimeout. Si surt sempre, segurament es crida Update, o un
	// Store sense With, des de dins d'un altre Update.
	ErrBusy = pager.ErrBusy

	// ErrCorrupt indica que el fitxer està malmès, sigui quina sigui la capa
	// que ho ha detectat.
	ErrCorrupt = errors.New("goisam: fitxer corrupte")
)

// DefaultBusyTimeout és el valor per defecte d'Options.BusyTimeout.
const DefaultBusyTimeout = 30 * time.Second

// Options configura Open. nil equival als valors per defecte.
type Options struct {
	// PageSize només s'aplica en crear el fitxer: potència de 2 entre 512 i
	// 65536 (per defecte, 4096). Limita la mida de les claus: una clau, o una
	// entrada d'índex amb la clau primària inclosa, no pot passar d'un quart
	// de pàgina ni de 1024 bytes.
	PageSize   int
	CachePages int         // pàgines en memòria (0 = 2048, negatiu = cap)
	FileMode   os.FileMode // permisos en crear el fitxer (per defecte, 0600)
	MustExist  bool        // no crear el fitxer si no existeix

	// NoSync no espera que les dades arribin al disc. És molt més ràpid, però
	// si cau la màquina es poden perdre dades o malmetre el fitxer.
	NoSync bool

	// BusyTimeout és el temps màxim que Update i Close esperen que acabi
	// l'Update en curs abans de retornar ErrBusy (0 = DefaultBusyTimeout,
	// negatiu = sense límit). Convé apujar-lo si hi ha Updates molt llargs.
	BusyTimeout time.Duration

	// Shared permet que altres processos de la mateixa màquina tinguin el
	// fitxer obert alhora, si també el demanen. Crea un fitxer auxiliar amb el
	// nom acabat en "-readers", que no s'ha d'esborrar mentre algú el tingui
	// obert. No serveix en discos de xarxa. Ara només és a Linux; a la resta,
	// Open retorna ErrNoShared.
	Shared bool
}

// pager tradueix les opcions a les del pager.
func (o *Options) pager() *pager.Options {
	busy := o.BusyTimeout
	if busy == 0 {
		busy = DefaultBusyTimeout
	}
	return &pager.Options{
		PageSize: o.PageSize, CachePages: o.CachePages, NoSync: o.NoSync,
		FileMode: o.FileMode, BusyTimeout: busy, Shared: o.Shared,
	}
}

// DB és un fitxer obert. El poden fer servir diverses goroutines alhora.
type DB struct{ p *pager.Pager }

// Open obre el fitxer, o el crea si no existeix.
func Open(path string, opts *Options) (*DB, error) {
	var o Options
	if opts != nil {
		o = *opts
	}
	po := o.pager()
	p, err := pager.Open(path, po)
	if errors.Is(err, os.ErrNotExist) && !o.MustExist {
		if p, err = pager.Create(path, po); errors.Is(err, os.ErrExist) {
			p, err = pager.Open(path, po) // l'acaba de crear algú altre
		}
	}
	if err != nil {
		return nil, wrap(err)
	}
	return &DB{p}, nil
}

// Close tanca el fitxer. Espera que acabi l'Update en curs; si triga massa
// retorna ErrBusy i el fitxer continua obert. Els View han d'haver acabat abans.
func (db *DB) Close() error { return db.p.Close() }

// Stats retorna comptadors interns, tal com eren en acabar l'últim Update.
func (db *DB) Stats() Stats { return db.p.Stats() }

// Tx és una transacció.
type Tx struct{ tx *table.Tx }

// Table obre una taula, o retorna ErrNoTable.
func (tx *Tx) Table(name string) (*Table, error) { return tx.tx.Table(name) }

// Tables retorna els noms de les taules, ordenats.
func (tx *Tx) Tables() ([]string, error) { return tx.tx.Tables() }

// CreateTable crea una taula buida.
func (tx *Tx) CreateTable(d Def) (*Table, error) { return tx.tx.CreateTable(d) }

// DropTable esborra una taula amb totes les dades.
func (tx *Tx) DropTable(name string) error { return tx.tx.DropTable(name) }

// Update executa f dins d'una transacció d'escriptura. Si f retorna nil, els
// canvis es confirmen i, quan Update retorna, ja són al disc. Si retorna un
// error, o hi ha un panic, es descarten tots.
//
// Si el que falla és el disc just en confirmar, no se sap si els canvis s'hi han
// desat. A partir de llavors Update retorna ErrFailed, i cal tancar i tornar a
// obrir el fitxer: es trobaran tots els canvis o cap.
func (db *DB) Update(f func(tx *Tx) error) error {
	tx, err := table.BeginWrite(db.p)
	if err != nil {
		return err
	}
	defer tx.Rollback() // després del Commit no fa res
	if err := f(&Tx{tx}); err != nil {
		return wrap(err)
	}
	return wrap(tx.Commit())
}

// View executa f dins d'una transacció de lectura.
func (db *DB) View(f func(tx *Tx) error) error {
	tx, err := table.BeginRead(db.p)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return wrap(f(&Tx{tx}))
}

// Check comprova tot el fitxer: checksums, estructura, que els índexs quadrin
// amb les dades i que no hi hagi pàgines perdudes ni compartides. Llegeix totes
// les dades, però no bloqueja les escriptures. Les pàgines que ja són a la
// cache no es tornen a llegir del disc.
func (db *DB) Check() error {
	// Els comptadors només serveixen si són del mateix instant que el snapshot.
	// Si hi ha massa escriptures per aconseguir-ho, no es miren.
	var tx *table.Tx
	var st Stats
	same := false
	for range 10 {
		before := db.p.Stats()
		var err error
		if tx, err = table.BeginRead(db.p); err != nil {
			return err
		}
		st = db.p.Stats()
		if same = st.TxID == before.TxID; same {
			break
		}
		tx.Rollback()
		tx = nil
	}
	if tx == nil {
		var err error
		if tx, err = table.BeginRead(db.p); err != nil {
			return err
		}
	}
	defer tx.Rollback()
	seen := make(map[pager.PageID]bool)
	shared := pager.PageID(0)
	if err := tx.Check(func(id pager.PageID) {
		if seen[id] {
			shared = id
		}
		seen[id] = true
	}); err != nil {
		return wrap(err)
	}
	if shared != 0 {
		return fmt.Errorf("%w: la pàgina %d és de dos arbres", ErrCorrupt, shared)
	}
	used := pager.MetaPages + len(seen) + st.FreePages + st.PendingPages + st.FreelistPages
	if same && uint64(used) != st.NumPages {
		return fmt.Errorf("%w: hi ha %d pàgines i se'n compten %d", ErrCorrupt, st.NumPages, used)
	}
	return nil
}

// wrap afegeix ErrCorrupt als errors de corrupció de les capes inferiors.
func wrap(err error) error {
	if err == nil || errors.Is(err, ErrCorrupt) {
		return err
	}
	for _, e := range []error{pager.ErrCorrupt, btree.ErrCorrupt, table.ErrCorrupt, record.ErrCorrupt, keyenc.ErrCorrupt, keyenc.ErrShortKey} {
		if errors.Is(err, e) {
			return fmt.Errorf("%w: %w", ErrCorrupt, err)
		}
	}
	return err
}
