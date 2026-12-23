package pager

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

// Commits apart from the disk: group commit, and relaxed durability
// (Options.SyncEvery).
//
// A commit writes its pages, without fsync, only changes the meta in memory, and
// lets the next writer in. Later, a flush makes durable everything that has been
// committed until then, with two steps: fsync of the pages, then the meta page
// and another fsync. If the process dies or the power goes out, the file is as in
// the last flush.
//
// With group commit, which is the normal way, Commit then waits for its flush.
// The first one that arrives makes it, and those that commit meanwhile are all in
// the next one (settle): the slower the disk, the larger the groups. Nobody sees
// what is not on disk yet, except the writers, which build on top of it: readers
// begin from the last durable meta (Pager.synced), and a writer does not end,
// not even with a Rollback, until what it has seen is durable. With SyncEvery,
// Commit does not wait, everybody sees its changes, and a timer makes the flush.
//
// With Shared, a commit does both things on its own, with the write turn: another
// process starts from the meta in the file. With NoSync there is nothing to wait
// for, so it is done that way too.
//
// For that, the pages of the last durable meta, D, must stay as they are until
// the next one is on disk, and those of the one that is being flushed, S, too.
// It is as if both had a reader. A page that a commit T frees can be
//
//   - fresh: written after S was taken. Neither D nor S have it, so it only waits
//     for the readers, in Pager.pending, as always. As most commits rewrite the
//     same few pages, this keeps the file from growing between flushes. With
//     group commit no reader can have it either, and the next writer reuses it.
//   - held: it waits first for a durable meta >= T, and then for the readers.
//
// The free list is only needed in the file to open it again, so the commits do
// not write it: each one leaves in base what a flush needs to do so. The flush
// cannot take pages for it from Pager.free, which belongs to the current writer,
// and waiting for that one could take long: each commit makes sure that there
// are enough in reserve.
//
// The meta pages alternate with the parity of the txid, and here not all the
// txids reach the disk. If S has the parity of D it would be written over it, so
// a flush first gives S the next txid, as if there had been an empty commit.
type relaxed struct {
	group bool          // Commit waits for the flush
	every time.Duration // otherwise, when it is made
	limit int           // fresh pages with which Commit waits for a flush

	flushing sync.Mutex // held during a flush; it is taken before commit

	// commit is held while a commit is being written and while a flush takes its
	// snapshot, but not during its fsyncs. It is taken before Pager.mu, and
	// protects the rest.
	commit  sync.Mutex
	fresh   map[PageID]struct{}
	held    []PageID    // freed since the last snapshot
	waiting []heldPages // freed before it; immutable, it is replaced
	reserve []PageID    // free pages for the free list
	chain   []PageID    // free list of D
	next    []PageID    // free list of S, during a flush
	base    freeState   // free pages of the last commit
	timer   *time.Timer // nil if there is nothing to flush
}

// heldPages are pages freed by transactions up to txid.
type heldPages struct {
	txid uint64
	ids  []PageID
}

// freeState is what a commit leaves free, besides held and reserve. What it has
// is not modified afterwards, unlike the fields of the Pager, which the next
// writer changes as it goes.
type freeState struct {
	free    spans
	pending map[uint64]spans
	waiting []heldPages
}

var errRelaxedShared = errors.New("goisam: SyncEvery cannot be used with Shared")

// maxUnsynced is what can be written without fsync before Commit waits: without
// a limit, a slow disk would fall further and further behind.
const maxUnsynced = 64 << 20

func newRelaxed(o Options, p *Pager) *relaxed {
	if o.Shared || o.NoSync || o.ReadOnly {
		return nil
	}
	return &relaxed{
		group: o.SyncEvery <= 0,
		every: o.SyncEvery,
		limit: maxUnsynced / p.pageSize,
		fresh: map[PageID]struct{}{},
		chain: p.flPages,
	}
}

// release hands over to p.pending the pages that waited for a meta that is
// already durable. It needs the write turn.
func (r *relaxed) release(p *Pager) {
	r.commit.Lock()
	defer r.commit.Unlock()
	durable := p.durableTxID()
	n := 0
	for ; n < len(r.waiting) && r.waiting[n].txid <= durable; n++ {
		w := r.waiting[n]
		p.pending[w.txid], _ = union(p.pending[w.txid], spansOf(w.ids))
	}
	r.waiting = r.waiting[n:]
}

// split separates the pages that are fresh from those that are not.
func (r *relaxed) split(ids []PageID) (fresh, old []PageID) {
	for _, id := range ids {
		if _, ok := r.fresh[id]; ok {
			fresh = append(fresh, id)
		} else {
			old = append(old, id)
		}
	}
	return fresh, old
}

// listPages is how many pages the free list can take at most, with this many
// spans in this many runs, of a file of n pages.
func (p *Pager) listPages(nspans, runs int, n PageID) int {
	var b [binary.MaxVarintLen64]byte
	spanSize := 2 * binary.PutUvarint(b[:], uint64(n))
	// Each page can waste what packFreelist does not use at the end, and repeat the
	// header of the chunk.
	room := p.pageSize - flHeader - PageTrailer - 2*chunkHeader - maxSpanSize
	return (nspans*spanSize+runs*chunkHeader)/room + 1
}

// missing is how many pages have to be added to the reserve so that there are
// enough for any flush of a commit that leaves this.
func (r *relaxed) missing(p *Pager, b freeState, held int, numPages PageID) int {
	nspans, runs := len(b.free)+held, len(b.pending)+len(b.waiting)+4
	for _, s := range b.pending {
		nspans += len(s)
	}
	for _, w := range b.waiting {
		nspans += len(w.ids)
	}
	// The chains and the reserve itself are in the list too. Those that are added
	// now are few, and there is one to spare.
	nspans += len(r.chain) + len(r.next) + 2*len(r.reserve) + 16
	return p.listPages(nspans, runs, numPages+PageID(nspans)) + 1 - len(r.reserve)
}

// committed records what a commit has written and freed, and makes sure that
// there will be a flush.
func (r *relaxed) committed(p *Pager, t *WriteTx, b freeState, held, reserve []PageID) {
	r.base = b
	r.held = append(r.held, held...)
	r.reserve = append(r.reserve, reserve...)
	for id := range t.dirty {
		r.fresh[id] = struct{}{}
	}
	for id := range t.spilled {
		r.fresh[id] = struct{}{}
	}
	if r.timer == nil && !r.group {
		r.timer = time.AfterFunc(r.every, func() { p.Sync() }) // an error stays in p.failed
	}
}

// count adds the pages that only relaxed knows about.
func (r *relaxed) count(c *counts) {
	r.commit.Lock()
	defer r.commit.Unlock()
	r.countLocked(c)
}

func (r *relaxed) countLocked(c *counts) {
	c.freelist = len(r.chain) + len(r.next)
	c.pending += len(r.held) + len(r.reserve)
	for _, w := range r.waiting {
		c.pending += len(w.ids)
	}
}

// full tells whether there is too much without fsync.
func (r *relaxed) full() bool {
	r.commit.Lock()
	defer r.commit.Unlock()
	return len(r.fresh) >= r.limit
}

func (p *Pager) durableTxID() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.durable
}

// Sync waits until everything committed so far is on disk. Without
// Options.SyncEvery, what Commit has returned already is. It does not wait for the current writer.
func (p *Pager) Sync() error {
	if p.relaxed == nil {
		return nil
	}
	return p.flush(unknownTxID)
}

// settle waits, with group commit, until txid is durable. Whoever finds nobody
// flushing does it for all those that have committed until then.
func (p *Pager) settle(txid uint64) error {
	if r := p.relaxed; r == nil || !r.group || p.durableTxID() >= txid {
		return nil // also if it is not known: then nobody has written yet
	}
	return p.flush(txid)
}

// flush makes durable the last commit, unless txid has become durable while it
// waited for the flush before.
func (p *Pager) flush(txid uint64) error {
	r := p.relaxed
	r.flushing.Lock()
	defer r.flushing.Unlock()
	if d := p.durableTxID(); d != unknownTxID && d >= txid {
		return nil // also if a later flush has failed
	}

	s, err := r.snapshot(p)
	if err != nil || s == nil {
		return err
	}
	if err := s.write(p); err != nil {
		// The next flush could be of a later commit that already counts on this one.
		return p.fail(err)
	}
	p.mu.Lock()
	p.durable = s.meta.TxID
	p.synced = s.meta
	p.mu.Unlock()
	r.commit.Lock()
	r.reserve = append(r.reserve, r.chain...) // nobody else reads the previous one
	r.chain, r.next = r.next, nil
	r.commit.Unlock()
	return nil
}

// flush is what is needed to make a commit durable.
type flush struct {
	meta  Meta
	fl    []PageID
	pages []flPage
}

// snapshot takes the last commit to flush it; nil if it is already durable.
func (r *relaxed) snapshot(p *Pager) (*flush, error) {
	r.commit.Lock()
	defer r.commit.Unlock()
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.failed != nil:
		return nil, fmt.Errorf("%w: %v", ErrFailed, p.failed)
	case p.closed, p.durable == unknownTxID, p.durable == p.meta.TxID: // unknown: it has not written yet
		return nil, nil
	}

	if len(r.held) > 0 {
		h := heldPages{p.meta.TxID, r.held}
		r.waiting = append(slices.Clip(r.waiting), h)
		r.base.waiting = append(slices.Clip(r.base.waiting), h)
		r.held = nil
	}
	if p.meta.TxID%2 == p.durable%2 {
		p.meta.TxID++
	}
	r.fresh = make(map[PageID]struct{})

	// Whoever reads the list from the file starts from this meta, without readers
	// and without any previous one: the chain of D and the reserve are free.
	runs := []freeRun{{reusable, r.base.free}}
	for txid, s := range r.base.pending {
		runs = append(runs, freeRun{txid, s})
	}
	for _, w := range r.base.waiting {
		runs = append(runs, freeRun{w.txid, spansOf(w.ids)})
	}
	runs = append(runs, freeRun{reusable, spansOf(r.chain)}, freeRun{})
	f := &flush{}
	n := 0
	for {
		runs[len(runs)-1] = freeRun{reusable, spansOf(r.reserve[n:])}
		if f.pages = p.packFreelist(runs); len(f.pages) <= n {
			break
		}
		if len(f.pages) > len(r.reserve) { // see missing
			p.failed = fmt.Errorf("goisam: internal error: %d pages in reserve and the free list needs %d", len(r.reserve), len(f.pages))
			return nil, p.failed
		}
		n = len(f.pages)
	}
	f.fl = r.reserve[:n:n]
	r.next, r.reserve = f.fl, slices.Clone(r.reserve[n:])

	p.meta.Freelist = 0
	if n > 0 {
		p.meta.Freelist = f.fl[0]
	}
	f.meta = p.meta
	f.meta.counts = counts{freelist: n}
	for _, run := range runs {
		if run.txid == reusable {
			f.meta.counts.free += run.pages.count()
		} else {
			f.meta.counts.pending += run.pages.count()
		}
	}
	return f, nil
}

func (f *flush) write(p *Pager) error {
	if err := p.writeFreelist(f.fl, f.pages, f.meta.TxID); err != nil {
		return err
	}
	if err := p.sync(); err != nil {
		return err
	}
	if err := p.writeMeta(f.meta); err != nil {
		return err
	}
	return p.sync()
}
