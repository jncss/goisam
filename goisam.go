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
// Update no pot funcionar, perquè s'esperarien a ells mateixos: retornen ErrBusy.
//
// # Diversos processos
//
// Normalment només un procés pot tenir el fitxer obert, i els altres reben
// ErrLocked. Amb Options.Shared el poden tenir obert tots els que també ho
// demanin, amb les mateixes regles que dins d'un sol procés: un Update alhora, i
// tants View com calgui.
package goisam

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/jncss/goisam/btree"
	"github.com/jncss/goisam/keyenc"
	"github.com/jncss/goisam/pager"
	"github.com/jncss/goisam/record"
	"github.com/jncss/goisam/table"
)

// Tipus de les taules. Vegeu-ne la documentació al paquet table.
type (
	Def           = table.Def
	Field         = table.Field
	KeyField      = table.KeyField
	Index         = table.Index
	Table         = table.Table
	Cursor        = table.Cursor
	Prefix        = table.Prefix
	ConflictError = table.ConflictError
	Kind          = keyenc.Kind
	Stats         = pager.Stats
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

// Errors que es poden comprovar amb errors.Is. ErrDuplicate, ErrNoRef i ErrInUse
// porten un *ConflictError, que diu la taula i els camps.
var (
	ErrNotFound      = table.ErrNotFound
	ErrDuplicate     = table.ErrDuplicate
	ErrBadRow        = table.ErrBadRow
	ErrSchema        = table.ErrSchema
	ErrNoTable       = table.ErrNoTable
	ErrTableExists   = table.ErrTableExists
	ErrNoIndex       = table.ErrNoIndex
	ErrIndexExists   = table.ErrIndexExists
	ErrNoSerial      = table.ErrNoSerial
	ErrSerialFull    = table.ErrSerialFull
	ErrNoRef         = table.ErrNoRef
	ErrInUse         = table.ErrInUse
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
	// Options.BusyTimeout, o que s'escriu fora de la transacció des de dins d'un
	// Update (llavors també és ErrNeedWith, i no cal esperar).
	ErrBusy = pager.ErrBusy

	// ErrNeedWith indica que, dins d'un Update, s'ha fet servir un Store que no
	// és de la transacció, o amb la d'un altre DB. Cal passar-l'hi amb With.
	ErrNeedWith = errors.New("goisam: dins d'un Update cal fer servir la seva transacció (vegeu With)")

	// ErrInvalid indica que el mètode Validate del registre ha retornat un error,
	// que també es pot comprovar amb errors.Is o errors.As. Vegeu Validator.
	ErrInvalid = errors.New("goisam: registre no vàlid")

	// ErrCorrupt indica que el fitxer està malmès, sigui quina sigui la capa
	// que ho ha detectat.
	ErrCorrupt = errors.New("goisam: fitxer corrupte")
)

// Fold simplifica un text com ho fan els índexs amb l'opció text: en minúscules i
// sense accents. Serveix per a Where i OrderBy:
//
//	clients.OrderBy(goisam.Asc(func(c *Client) string { return goisam.Fold(c.Nom) }))
func Fold(s string) string { return keyenc.Fold(s) }

// DefaultBusyTimeout és el valor per defecte d'Options.BusyTimeout.
const DefaultBusyTimeout = 30 * time.Second

// Options configura Open. nil equival als valors per defecte.
type Options struct {
	// PageSize només s'aplica en crear el fitxer: potència de 2 entre 512 i
	// 65536 (per defecte, 4096). Limita la mida de les claus: una clau, o una
	// entrada d'índex amb la clau primària inclosa, no pot passar d'un quart
	// de pàgina ni de 1024 bytes.
	PageSize   int
	CachePages int // pàgines en memòria (0 = 2048, negatiu = cap)

	// TxPages són les pàgines modificades que un Update té en memòria: quan en té
	// més, les va escrivint al fitxer, i no es veuen fins que es confirma (0 = les
	// que fan 64 MB, negatiu = sense límit).
	TxPages int

	FileMode  os.FileMode // permisos en crear el fitxer (per defecte, 0600)
	MustExist bool        // no crear el fitxer si no existeix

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
		PageSize: o.PageSize, CachePages: o.CachePages, TxPages: o.TxPages, NoSync: o.NoSync,
		FileMode: o.FileMode, BusyTimeout: busy, Shared: o.Shared,
	}
}

// DB és un fitxer obert. El poden fer servir diverses goroutines alhora.
type DB struct {
	p    *pager.Pager
	path string // com es va donar a Open

	// updater és la goroutine que és dins d'un Update, o 0. Només serveix per
	// avisar de seguida d'un error que, si no, s'hauria d'esperar o no es veuria.
	updater atomic.Uint64
}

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
	return &DB{p: p, path: path}, nil
}

// Close tanca el fitxer. Espera que acabi l'Update en curs; si triga massa
// retorna ErrBusy i el fitxer continua obert. Els View han d'haver acabat abans.
func (db *DB) Close() error {
	if db.insideUpdate() {
		return fmt.Errorf("%w: Close dins d'un Update", ErrBusy)
	}
	return db.p.Close()
}

// Stats retorna comptadors interns, tal com eren en acabar l'últim Update.
func (db *DB) Stats() Stats { return db.p.Stats() }

// Tx és una transacció.
type Tx struct {
	tx *table.Tx
	db *DB
}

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
	me := goroutineID()
	if me != 0 && db.updater.Load() == me {
		return nestedError{}
	}
	tx, err := table.BeginWrite(db.p)
	if err != nil {
		return err
	}
	defer tx.Rollback() // després del Commit no fa res
	// Es treu abans de deixar anar el torn. El CompareAndSwap és perquè, després
	// del Commit, ja hi pot haver el d'una altra goroutine.
	db.updater.Store(me)
	defer db.updater.CompareAndSwap(me, 0)
	if err := f(&Tx{tx, db}); err != nil {
		return wrap(err)
	}
	db.updater.CompareAndSwap(me, 0)
	return wrap(tx.Commit())
}

// nestedError és l'ErrNeedWith de qui, dins d'un Update, vol el torn d'escriptura.
type nestedError struct{}

func (nestedError) Error() string        { return ErrNeedWith.Error() }
func (nestedError) Is(target error) bool { return target == ErrBusy || target == ErrNeedWith }

// viewStore és View per a un Store sense transacció. Dins d'un Update és un error:
// no en veuria els canvis. Si es vol l'estat confirmat, es pot demanar amb View.
func (db *DB) viewStore(f func(tx *Tx) error) error {
	if db.insideUpdate() {
		return ErrNeedWith
	}
	return db.View(f)
}

// insideUpdate diu si aquesta goroutine és dins d'un Update.
func (db *DB) insideUpdate() bool {
	id := db.updater.Load()
	return id != 0 && id == goroutineID()
}

// goroutineID retorna el número de la goroutine, o 0 si no el troba. Go no en
// dona cap manera oficial: surt de la capçalera "goroutine N [running]:".
func goroutineID() uint64 {
	var b [32]byte
	s, ok := bytes.CutPrefix(b[:runtime.Stack(b[:], false)], []byte("goroutine "))
	if !ok {
		return 0
	}
	var id uint64
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		id = id*10 + uint64(c-'0')
	}
	return id
}

// View executa f dins d'una transacció de lectura.
func (db *DB) View(f func(tx *Tx) error) error {
	tx, err := table.BeginRead(db.p)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return wrap(f(&Tx{tx, db}))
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
