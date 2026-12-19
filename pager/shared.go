package pager

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"time"
)

// # Mode compartit
//
// Amb Options.Shared, diversos processos de la mateixa màquina poden tenir el
// fitxer obert. Les regles són les mateixes que dins d'un procés: un escriptor
// alhora i lectors amb snapshot que no bloquegen ningú. El que canvia és que
// l'estat que en mode exclusiu només és en memòria s'ha de compartir:
//
//   - La meta actual es rellegeix en començar cada transacció (refresh). Si ha
//     canviat, la cache es buida, perquè una pàgina reutilitzada té el mateix ID
//     i un altre contingut. No cal fer-ho mai a mitja transacció: les pàgines
//     que veu un lector viu no canvien.
//   - El torn d'escriptura és un bloqueig del fitxer de dades. Amb el torn, si
//     la meta és d'un altre procés, es torna a carregar la llista de lliures.
//   - Els lectors s'apunten al fitxer path + ReadersSuffix. Cada Pager obert hi
//     té una casella amb el txid del seu lector més antic, i la manté bloquejada
//     mentre viu: una casella sense bloqueig és d'un procés mort i no compta.
//
// Els bloquejos són del sistema operatiu, que els allibera quan el procés mor.
//
// Un lector nou llegeix la meta i s'apunta, i un escriptor mira qui hi ha
// apuntat, tots dos tenint bloquejada la taula. Així, o bé l'escriptor veu el
// lector, o bé el lector arriba després i llegeix la meta actual, de la qual
// l'escriptor no reutilitza res.
//
// Fitxer de lectors (little-endian):
//
//	0   magic      [8]byte   el bloqueig d'aquest byte és el de la taula
//	8*i casella i  u64       txid del lector més antic + 1, o 0 si no n'hi ha
//
// No s'esborra mai sol, perquè un altre procés el podria estar obrint. Es pot
// esborrar si cap procés té obert el fitxer de dades.

// ReadersSuffix s'afegeix al nom del fitxer de dades per obtenir el de lectors.
const ReadersSuffix = "-readers"

// metaRetries és quants cops es torna a llegir la meta si totes dues són
// il·legibles, que pot passar si un altre procés les escriu just llavors.
const metaRetries = 20

var readersMagic = [8]byte{'G', 'O', 'I', 'S', 'A', 'M', 'R', 1}

type shared struct {
	f     *os.File
	slot  int64  // posició de la nostra casella
	value uint64 // el que hi ha escrit
}

// createShared crea el fitxer amb un altre nom i després l'hi canvia: un altre
// procés que l'obri no l'ha de trobar mai a mitges.
func createShared(path string, o Options) (*Pager, error) {
	if err := sharedSupported(); err != nil {
		return nil, err
	}
	tmp := fmt.Sprintf("%s.%016x.tmp", path, rand.Uint64())
	private := o
	private.Shared = false
	p, err := Create(tmp, &private)
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp)
	if err := p.Close(); err != nil {
		return nil, err
	}
	if err := os.Link(tmp, path); err != nil { // falla si path ja existeix
		return nil, err
	}
	if !o.NoSync {
		SyncDir(path)
	}
	return Open(path, &o)
}

func openShared(path string, mode os.FileMode) (*shared, error) {
	if err := sharedSupported(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path+ReadersSuffix, os.O_RDWR|os.O_CREATE, mode)
	if err != nil {
		return nil, err
	}
	s := &shared{f: f}
	if err := s.takeSlot(); err != nil {
		f.Close()
		return nil, err
	}
	return s, nil
}

func (s *shared) takeSlot() error {
	if err := s.lockTable(); err != nil {
		return err
	}
	defer s.unlockTable()
	var b [8]byte
	if n, _ := s.f.ReadAt(b[:], 0); n == 0 {
		if _, err := s.f.WriteAt(readersMagic[:], 0); err != nil {
			return err
		}
	} else if b != readersMagic {
		return fmt.Errorf("%w: %s no és un fitxer de lectors", ErrCorrupt, s.f.Name())
	}
	for s.slot = 8; ; s.slot += 8 {
		ok, err := tryLockRange(s.f, s.slot)
		if err != nil {
			return err
		}
		if ok {
			// La casella pot ser d'un procés mort.
			s.value = 1
			return s.set(0)
		}
	}
}

// close allibera la casella: tancar el fitxer en treu el bloqueig.
func (s *shared) close() { s.f.Close() }

func (s *shared) lockTable() error { return lockRange(s.f, 0) }
func (s *shared) unlockTable()     { unlockRange(s.f, 0) }

// set escriu la casella. Cal tenir bloquejada la taula.
func (s *shared) set(v uint64) error {
	if v == s.value {
		return nil
	}
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	if _, err := s.f.WriteAt(b[:], s.slot); err != nil {
		return err
	}
	s.value = v
	return nil
}

// minReader és el lector més antic dels altres processos vius. Cal tenir
// bloquejada la taula.
func (s *shared) minReader() (uint64, error) {
	lowest := unknownTxID
	st, err := s.f.Stat()
	if err != nil {
		return 0, err
	}
	b := make([]byte, st.Size())
	if _, err := s.f.ReadAt(b, 0); err != nil {
		return 0, err
	}
	for off := int64(8); off+8 <= int64(len(b)); off += 8 {
		v := binary.LittleEndian.Uint64(b[off:])
		if v == 0 || off == s.slot || v-1 >= lowest {
			continue
		}
		alive, err := rangeLocked(s.f, off)
		if err != nil {
			return 0, err
		}
		if alive {
			lowest = v - 1
		}
	}
	return lowest, nil
}

// refresh posa al dia la meta si un altre procés ha fet commits. Cal tenir p.mu.
func (p *Pager) refresh() error {
	if p.shared == nil || p.writing {
		return nil
	}
	m, err := p.readMeta()
	for i := 0; err != nil && i < metaRetries; i++ {
		time.Sleep(time.Millisecond)
		m, err = p.readMeta()
	}
	if err != nil {
		return err
	}
	if m.TxID > p.meta.TxID {
		p.cache.clear()
		p.meta, p.counts = m, m.counts
	}
	return nil
}

func (p *Pager) readMeta() (Meta, error) {
	m0, err0 := readMetaAt(p.f, 0)
	m1, err1 := readMetaAt(p.f, int64(p.pageSize))
	if err0 != nil || (err1 == nil && m1.TxID > m0.TxID) {
		m0, err0 = m1, err1
	}
	if err0 != nil {
		return m0, fmt.Errorf("%w: cap meta-pàgina vàlida: %v", ErrCorrupt, err0)
	}
	if int(m0.PageSize) != p.pageSize {
		return m0, fmt.Errorf("%w: la mida de pàgina ha canviat", ErrCorrupt)
	}
	return m0, nil
}

// enterReader posa al dia la meta que veurà un lector nou i, si cal, l'apunta.
// Cal tenir p.mu.
func (p *Pager) enterReader() error {
	if p.shared == nil {
		return nil
	}
	if len(p.readers) > 0 {
		// La casella ja té un txid més antic, que protegeix també aquest.
		return p.refresh()
	}
	if err := p.shared.lockTable(); err != nil {
		return err
	}
	defer p.shared.unlockTable()
	if err := p.refresh(); err != nil {
		return err
	}
	return p.shared.set(p.meta.TxID + 1)
}

// leaveReader actualitza la casella quan ja no queda cap lector d'un snapshot.
// Si falla, la casella queda amb un txid massa antic, que no és perillós.
// Cal tenir p.mu.
func (p *Pager) leaveReader() error {
	if p.shared == nil || p.closed {
		return nil
	}
	v := p.minReader() + 1 // 0 si no en queda cap
	if v == p.shared.value {
		return nil
	}
	if err := p.shared.lockTable(); err != nil {
		return err
	}
	defer p.shared.unlockTable()
	return p.shared.set(v)
}

// enterWriter es crida amb el torn d'escriptura d'aquest procés. Agafa el de
// tots els processos, posa al dia l'estat i retorna el lector més antic.
func (p *Pager) enterWriter() (oldest uint64, err error) {
	if p.shared == nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.minReader(), nil
	}
	if err := lockWrite(p.f, p.busy); err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			unlockWrite(p.f)
		}
	}()
	p.mu.Lock()
	defer p.mu.Unlock()
	if oldest, err = p.scanReaders(); err != nil {
		return 0, err
	}
	if p.flTxID != p.meta.TxID {
		if err := p.loadFreelist(); err != nil {
			return 0, err
		}
	}
	// Un commit fallit d'un altre procés també pot haver fet créixer el fitxer.
	st, err := p.f.Stat()
	if err != nil {
		return 0, err
	}
	p.fileSize = st.Size()
	p.writing = true
	return oldest, nil
}

func (p *Pager) scanReaders() (uint64, error) {
	if err := p.shared.lockTable(); err != nil {
		return 0, err
	}
	defer p.shared.unlockTable()
	if err := p.refresh(); err != nil {
		return 0, err
	}
	others, err := p.shared.minReader()
	return min(others, p.minReader()), err
}

// lockWrite espera el torn d'escriptura entre processos, com a màxim busy (<=0 =
// sense límit). Qui espera té bloquejada la cua: un procés que no para
// d'escriure hi ha de passar, i així no deixa mai els altres sense torn.
func lockWrite(f *os.File, busy time.Duration) error {
	var deadline time.Time
	if busy > 0 {
		deadline = time.Now().Add(busy)
	}
	if err := pollRange(f, queueLock, deadline); err != nil {
		return err
	}
	defer unlockRange(f, queueLock)
	return pollRange(f, writeLock, deadline)
}

func unlockWrite(f *os.File) { unlockRange(f, writeLock) }

// Posicions dels bloquejos al fitxer de dades, on no arribarà mai.
const (
	queueLock = 1<<62 + iota
	writeLock
)

// pollRange prova de bloquejar fins a deadline. El sistema operatiu permet
// esperar, però no amb un límit de temps.
func pollRange(f *os.File, off int64, deadline time.Time) error {
	for wait := 20 * time.Microsecond; ; wait = min(2*wait, time.Millisecond) {
		ok, err := tryLockRange(f, off)
		if ok || err != nil {
			return err
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			return ErrBusy
		}
		time.Sleep(wait)
	}
}

// ErrNoShared indica que aquesta plataforma encara no admet Options.Shared.
var ErrNoShared = fmt.Errorf("pager: mode compartit: %w", errors.ErrUnsupported)
