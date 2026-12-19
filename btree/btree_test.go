package btree

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jncss/goisam/keyenc"
	"github.com/jncss/goisam/pager"
)

func newPager(t testing.TB, pageSize int) (*pager.Pager, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	p, err := pager.Create(path, &pager.Options{PageSize: pageSize, NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, path
}

func begin(t testing.TB, p *pager.Pager) *pager.WriteTx {
	t.Helper()
	tx, err := p.BeginWrite()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback() }) // si ja és acabada, no fa res
	return tx
}

func beginRead(t testing.TB, p *pager.Pager) *pager.ReadTx {
	t.Helper()
	r, err := p.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func commit(t testing.TB, tx *pager.WriteTx, tr *Tree) {
	t.Helper()
	if err := tx.SetRoot(tr.Root()); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func put(t testing.TB, tr *Tree, k, v []byte) {
	t.Helper()
	if err := tr.Put(k, v); err != nil {
		t.Fatal(err)
	}
}

func del(t testing.TB, tr *Tree, k []byte, want bool) {
	t.Helper()
	if ok, err := tr.Delete(k); err != nil || ok != want {
		t.Fatalf("Delete(%q) = %v, %v", k, ok, err)
	}
}

func check(t testing.TB, tr *Tree) Stats {
	t.Helper()
	st, err := tr.Check(nil)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func value(t testing.TB, c *Cursor) []byte {
	t.Helper()
	v, err := c.Value()
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func intKey(i int) []byte { return keyenc.AppendInt64(nil, int64(i), false) }

// verify comprova que l'arbre conté exactament el model, recorrent-lo en tots
// dos sentits i amb cerques puntuals.
func verify(t testing.TB, tr *Tree, model map[string]string) {
	t.Helper()
	if st := check(t, tr); st.Entries != len(model) {
		t.Fatalf("hi ha %d entrades i n'esperava %d", st.Entries, len(model))
	}
	keys := slices.Sorted(maps.Keys(model))
	c := tr.Cursor()
	i := 0
	for ok := c.First(); ok; ok = c.Next() {
		if i >= len(keys) || string(c.Key()) != keys[i] || string(value(t, c)) != model[keys[i]] {
			t.Fatalf("recorregut endavant incorrecte a la posició %d", i)
		}
		i++
	}
	if c.Err() != nil || i != len(keys) {
		t.Fatalf("endavant: %d de %d, err %v", i, len(keys), c.Err())
	}
	for ok := c.Last(); ok; ok = c.Prev() {
		i--
		if i < 0 || string(c.Key()) != keys[i] || string(value(t, c)) != model[keys[i]] {
			t.Fatalf("recorregut enrere incorrecte a la posició %d", i)
		}
	}
	if c.Err() != nil || i != 0 {
		t.Fatalf("enrere: en falten %d, err %v", i, c.Err())
	}
	for _, k := range keys {
		if v, ok, err := tr.Get([]byte(k)); err != nil || !ok || string(v) != model[k] {
			t.Fatalf("Get(%q) = %q, %v, %v", k, v, ok, err)
		}
	}
}

// checkNoLeaks comprova que cada pàgina del fitxer és de l'arbre, lliure, o de
// la llista de lliures.
func checkNoLeaks(t testing.TB, p *pager.Pager) {
	t.Helper()
	r, err := p.BeginRead()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	n := 0
	if _, err := View(r, r.Root()).Check(func(pager.PageID) { n++ }); err != nil {
		t.Fatal(err)
	}
	st := p.Stats()
	if got := pager.MetaPages + n + st.FreePages + st.PendingPages + st.FreelistPages; got != int(st.NumPages) {
		t.Fatalf("pàgines perdudes: %d comptades de %d (%+v, arbre %d)", got, st.NumPages, st, n)
	}
}

func TestEmpty(t *testing.T) {
	p, _ := newPager(t, 512)
	tr := Edit(begin(t, p), 0)
	if _, ok, err := tr.Get([]byte("a")); ok || err != nil {
		t.Fatal(ok, err)
	}
	del(t, tr, []byte("a"), false)
	c := tr.Cursor()
	if c.Next() || c.Prev() || c.First() || c.Last() || c.Seek(nil) || c.SeekLT([]byte("z")) || c.Err() != nil {
		t.Fatal("un arbre buit no té entrades")
	}
	if st := check(t, tr); st != (Stats{}) {
		t.Fatalf("%+v", st)
	}
}

func TestEmptyKeyAndValue(t *testing.T) {
	p, _ := newPager(t, 512)
	tr := Edit(begin(t, p), 0)
	model := map[string]string{"": "buida", "a": ""}
	put(t, tr, nil, []byte("buida"))
	put(t, tr, []byte("a"), nil)
	for i := range 200 {
		put(t, tr, intKey(i), []byte("xxxxxxxx"))
		model[string(intKey(i))] = "xxxxxxxx"
	}
	verify(t, tr, model)
	del(t, tr, nil, true)
	delete(model, "")
	verify(t, tr, model)
}

func TestReadOnly(t *testing.T) {
	p, _ := newPager(t, 512)
	tr := View(beginRead(t, p), 0)
	if err := tr.Put(nil, nil); !errors.Is(err, ErrReadOnly) {
		t.Fatal(err)
	}
	if _, err := tr.Delete(nil); !errors.Is(err, ErrReadOnly) {
		t.Fatal(err)
	}
}

func TestSizeLimits(t *testing.T) {
	for ps := pager.MinPageSize; ps <= pager.MaxPageSize; ps *= 2 {
		t.Run(fmt.Sprint(ps), func(t *testing.T) {
			p, _ := newPager(t, ps)
			tx := begin(t, p)
			tr := Edit(tx, 0)
			mk, me := MaxKey(ps), MaxInline(ps)
			if err := tr.Put(make([]byte, mk+1), nil); !errors.Is(err, ErrKeyTooLarge) {
				t.Fatal(err)
			}
			if err := tr.Put([]byte("k"), make([]byte, MaxValue+1)); !errors.Is(err, ErrValueTooLarge) {
				t.Fatal(err)
			}
			// Els errors de mida no espatllen l'arbre. Entrades màximes amb
			// prefix comú llarg, perquè els separadors també siguin màxims.
			model := map[string]string{}
			rng := rand.New(rand.NewSource(1))
			for _, i := range rng.Perm(300) {
				k := bytes.Repeat([]byte{'p'}, mk)
				binary.BigEndian.PutUint16(k[mk-2:], uint16(i))
				v := strings.Repeat("v", me-mk)
				put(t, tr, k, []byte(v))
				model[string(k)] = v
			}
			verify(t, tr, model)
			for _, k := range slices.Sorted(maps.Keys(model)) {
				del(t, tr, []byte(k), true)
				delete(model, k)
				if len(model)%50 == 0 {
					verify(t, tr, model)
				}
			}
			if tr.Root() != 0 {
				t.Fatal("l'arbre havia de quedar buit")
			}
		})
	}
}

func TestSequentialInsertFillsPages(t *testing.T) {
	p, _ := newPager(t, 4096)
	tr := Edit(begin(t, p), 0)
	for i := range 50000 {
		put(t, tr, intKey(i), []byte("valor-de-prova"))
	}
	st := check(t, tr)
	if fill := float64(st.LeafBytes) / float64(st.LeafPages*(4096-headerSize)); fill < 0.95 {
		t.Fatalf("ocupació de les fulles amb claus creixents: %.2f (%+v)", fill, st)
	}
}

// Amb claus aleatòries l'ocupació d'un B+tree ronda el 69% (ln 2).
func TestRandomInsertFill(t *testing.T) {
	p, _ := newPager(t, 512)
	tr := Edit(begin(t, p), 0)
	for _, i := range rand.New(rand.NewSource(6)).Perm(30000) {
		put(t, tr, intKey(i), make([]byte, 80))
	}
	st := check(t, tr)
	if fill := float64(st.LeafBytes) / float64(st.LeafPages*(512-headerSize)); fill < 0.62 {
		t.Fatalf("ocupació de les fulles amb claus aleatòries: %.2f (%+v)", fill, st)
	}
}

func TestFillAfterDeletes(t *testing.T) {
	p, _ := newPager(t, 1024)
	tr := Edit(begin(t, p), 0)
	const n = 20000
	for i := range n {
		put(t, tr, intKey(i), []byte("valor-de-prova"))
	}
	before := check(t, tr)
	for _, i := range rand.New(rand.NewSource(2)).Perm(n)[:n*95/100] {
		del(t, tr, intKey(i), true)
	}
	if st := check(t, tr); st.LeafPages > before.LeafPages/4 {
		t.Fatalf("les fulles no es fusionen: de %d a %d pàgines", before.LeafPages, st.LeafPages)
	}
}

func TestShrinkByOverwriteMerges(t *testing.T) {
	p, _ := newPager(t, 1024)
	tr := Edit(begin(t, p), 0)
	for i := range 2000 {
		put(t, tr, intKey(i), make([]byte, 200))
	}
	before := check(t, tr)
	for i := range 2000 {
		put(t, tr, intKey(i), nil)
	}
	if st := check(t, tr); st.LeafPages > before.LeafPages/4 {
		t.Fatalf("de %d a %d pàgines", before.LeafPages, st.LeafPages)
	}
}

func TestPutAliasedValue(t *testing.T) {
	p, _ := newPager(t, 512)
	tr := Edit(begin(t, p), 0)
	model := map[string]string{}
	for i := range 30 {
		k, v := intKey(i), strings.Repeat(string(rune('a'+i%26)), 60)
		put(t, tr, k, []byte(v))
		model[string(k)] = v
	}
	rng := rand.New(rand.NewSource(3))
	for range 2000 {
		a, b := intKey(rng.Intn(30)), intKey(rng.Intn(30))
		v, _, _ := tr.Get(a)
		model[string(b)] = string(v)
		put(t, tr, b, v) // v apunta dins d'una pàgina que es modifica
	}
	verify(t, tr, model)
}

func TestCursorSeek(t *testing.T) {
	p, _ := newPager(t, 512)
	tr := Edit(begin(t, p), 0)
	const n = 1000
	for i := range n {
		put(t, tr, intKey(i*2), nil)
	}
	// Separadors antics que ja no corresponen a cap clau.
	for i := 100; i < 200; i++ {
		del(t, tr, intKey(i*2), true)
	}
	exists := func(i int) bool { return i >= 0 && i < 2*n && i%2 == 0 && (i < 200 || i >= 400) }
	c := tr.Cursor()
	for i := -1; i <= 2*n; i++ {
		ge := i
		for ge < 2*n && !exists(ge) {
			ge++
		}
		if ok := c.Seek(intKey(i)); ok != (ge < 2*n) || ok && !bytes.Equal(c.Key(), intKey(ge)) {
			t.Fatalf("Seek(%d): %v %x", i, ok, c.Key())
		}
		lt := i - 1
		for lt >= 0 && !exists(lt) {
			lt--
		}
		if ok := c.SeekLT(intKey(i)); ok != (lt >= 0) || ok && !bytes.Equal(c.Key(), intKey(lt)) {
			t.Fatalf("SeekLT(%d): %v %x", i, ok, c.Key())
		}
	}
	if c.Err() != nil {
		t.Fatal(c.Err())
	}
}

func TestCursorPrefixRange(t *testing.T) {
	p, _ := newPager(t, 512)
	tr := Edit(begin(t, p), 0)
	spec := keyenc.Spec{{Name: "ciutat", Kind: keyenc.String}, {Name: "id", Kind: keyenc.Int64}}
	for _, city := range []string{"Girona", "Lleida", "Reus"} {
		for id := range 100 {
			k, err := spec.Encode(nil, city, int64(id))
			if err != nil {
				t.Fatal(err)
			}
			put(t, tr, k, nil)
		}
	}
	lo, err := spec.Encode(nil, "Lleida")
	if err != nil {
		t.Fatal(err)
	}
	hi := keyenc.PrefixEnd(lo)
	fwd, back := 0, 0
	c := tr.Cursor()
	for ok := c.Seek(lo); ok && bytes.Compare(c.Key(), hi) < 0; ok = c.Next() {
		fwd++
	}
	for ok := c.SeekLT(hi); ok && bytes.Compare(c.Key(), lo) >= 0; ok = c.Prev() {
		back++
	}
	if fwd != 100 || back != 100 {
		t.Fatalf("endavant %d, enrere %d", fwd, back)
	}
}

func TestCursorDuringModification(t *testing.T) {
	p, _ := newPager(t, 512)
	for _, dir := range []string{"endavant", "enrere"} {
		tr := Edit(begin(t, p), 0)
		const n = 1000
		for i := range n {
			put(t, tr, intKey(i), []byte("valor"))
		}
		c := tr.Cursor()
		ok, move, at := c.First(), c.Next, func(s int) int { return s }
		if dir == "enrere" {
			ok, move, at = c.Last(), c.Prev, func(s int) int { return n - 1 - s }
		}
		seen := 0
		for ; ok; ok = move() {
			i := at(seen)
			if !bytes.Equal(c.Key(), intKey(i)) {
				t.Fatalf("%s: esperava %d, rebut %x", dir, i, c.Key())
			}
			seen++
			if i%3 != 0 {
				del(t, tr, intKey(i), true) // l'actual
			} else {
				put(t, tr, intKey(i), []byte("un valor més llarg que abans"))
			}
		}
		if c.Err() != nil || seen != n {
			t.Fatalf("%s: vistes %d, err %v", dir, seen, c.Err())
		}
		if st := check(t, tr); st.Entries != (n+2)/3 {
			t.Fatalf("%+v", st)
		}
		tr.w.(*pager.WriteTx).Rollback()
	}
}

// TestModel fa operacions aleatòries contra un map, amb commits, rollbacks,
// snapshots de lectura vius, reobertures i caigudes simulades.
func TestModel(t *testing.T) {
	for _, ps := range []int{512, 1024, 4096} {
		for seed := int64(1); seed <= 6; seed++ {
			t.Run(fmt.Sprintf("%d/%d", ps, seed), func(t *testing.T) { runModel(t, ps, seed) })
		}
	}
}

type snapshot struct {
	r     *pager.ReadTx
	model map[string]string
}

func runModel(t *testing.T, ps int, seed int64) {
	rng := rand.New(rand.NewSource(seed))
	p, path := newPager(t, ps)
	model := map[string]string{}
	var snaps []snapshot
	closeSnap := func(i int) {
		verify(t, View(snaps[i].r, snaps[i].r.Root()), snaps[i].model)
		snaps[i].r.Close()
		snaps = slices.Delete(snaps, i, i+1)
	}
	reopen := func() {
		for len(snaps) > 0 {
			closeSnap(0)
		}
		p.Close()
		var err error
		if p, err = pager.Open(path, &pager.Options{NoSync: true, CachePages: 16, TxPages: 5}); err != nil {
			t.Fatal(err)
		}
		q := p
		t.Cleanup(func() { q.Close() })
	}
	metas := func() []byte {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b[:pager.MetaPages*ps]
	}
	randKey := func() []byte {
		// Longituds molt variades i prefixos comuns llargs: així els
		// separadors tenen mides ben diferents.
		n := rng.Intn(1500)
		k := fmt.Appendf(nil, "%04d", n)
		if n%3 == 0 {
			k = append(bytes.Repeat([]byte{'z'}, n%(MaxKey(ps)-3)), k...)
		}
		return k
	}

	for round := range 60 {
		next := maps.Clone(model)
		before := metas()
		tx := begin(t, p)
		tr := Edit(tx, tx.Root())
		delBias := []int{20, 50, 90}[round/5%3] // fases de creixement i de buidatge
		for range rng.Intn(400) {
			k := randKey()
			if rng.Intn(100) < delBias {
				_, want := next[string(k)]
				del(t, tr, k, want)
				delete(next, string(k))
			} else {
				n := rng.Intn(MaxInline(ps) - len(k) + 1)
				if rng.Intn(8) == 0 {
					n = rng.Intn(5 * ps) // sovint, overflow
				}
				v := make([]byte, n)
				rng.Read(v)
				put(t, tr, k, v)
				next[string(k)] = string(v)
			}
		}
		verify(t, tr, next)
		if rng.Intn(5) == 0 {
			tx.Rollback()
		} else {
			commit(t, tx, tr)
			if rng.Intn(6) == 0 {
				// Caiguda abans d'escriure la meta-pàgina: es restauren les
				// d'abans del commit i s'ha de veure l'estat anterior.
				for len(snaps) > 0 {
					closeSnap(0)
				}
				p.Close()
				f, err := os.OpenFile(path, os.O_RDWR, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.WriteAt(before, 0); err != nil {
					t.Fatal(err)
				}
				f.Close()
				reopen()
			} else {
				model = next
			}
		}
		checkNoLeaks(t, p)
		r := beginRead(t, p)
		verify(t, View(r, r.Root()), model)
		if rng.Intn(3) == 0 {
			snaps = append(snaps, snapshot{r, maps.Clone(model)})
		} else {
			r.Close()
		}
		if len(snaps) > 3 {
			closeSnap(rng.Intn(len(snaps)))
		}
		if rng.Intn(10) == 0 {
			reopen()
		}
	}
	for len(snaps) > 0 {
		closeSnap(0)
	}
}

func TestConcurrentReaders(t *testing.T) {
	p, _ := newPager(t, 512)
	const n = 200
	write := func(gen int) {
		tx, err := p.BeginWrite()
		if err != nil {
			t.Error(err)
			return
		}
		defer tx.Rollback()
		tr := Edit(tx, tx.Root())
		for i := range n {
			if err := tr.Put(intKey(i), intKey(gen)); err != nil {
				t.Error(err)
				return
			}
		}
		tx.SetRoot(tr.Root())
		if err := tx.Commit(); err != nil {
			t.Error(err)
		}
	}
	write(0)
	done := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-done:
					return
				default:
				}
				r, err := p.BeginRead()
				if err != nil {
					t.Error(err)
					return
				}
				c := View(r, r.Root()).Cursor()
				var gen []byte
				seen := 0
				for ok := c.First(); ok; ok = c.Next() {
					if gen == nil {
						gen, _ = c.Value()
					}
					if v, err := c.Value(); err != nil || !bytes.Equal(gen, v) {
						t.Error("un snapshot barreja dues transaccions")
					}
					seen++
				}
				if c.Err() != nil || seen != n {
					t.Errorf("vistes %d, err %v", seen, c.Err())
				}
				r.Close()
			}
		}()
	}
	for gen := 1; gen <= 100; gen++ {
		write(gen)
	}
	close(done)
	wg.Wait()
}

// memPages és un Writer en memòria que permet espatllar pàgines i injectar
// errors.
type memPages struct {
	ps      int
	pages   map[pager.PageID][]byte
	next    pager.PageID
	noDirty bool
	failIn  int // falla la n-èsima operació (0 = mai)
}

var errInjected = errors.New("error injectat")

func (m *memPages) tick() error {
	if m.failIn > 0 {
		if m.failIn--; m.failIn == 0 {
			return errInjected
		}
	}
	return nil
}

func (m *memPages) PageSize() int { return m.ps }

func (m *memPages) Read(id pager.PageID) ([]byte, error) {
	b, ok := m.pages[id]
	if !ok {
		return nil, pager.ErrInvalidPage
	}
	return b, m.tick()
}

func (m *memPages) Alloc() (pager.PageID, []byte, error) {
	if err := m.tick(); err != nil {
		return 0, nil, err
	}
	m.next++
	m.pages[m.next] = make([]byte, m.ps)
	return m.next, m.pages[m.next], nil
}

func (m *memPages) Spill() error { return m.tick() }

func (m *memPages) Free(id pager.PageID) error {
	if _, ok := m.pages[id]; !ok {
		return pager.ErrInvalidPage
	}
	delete(m.pages, id)
	return m.tick()
}

func (m *memPages) IsDirty(pager.PageID) bool { return !m.noDirty }

func (m *memPages) clone() *memPages {
	c := *m
	c.pages = make(map[pager.PageID][]byte, len(m.pages))
	for id, b := range m.pages {
		c.pages[id] = slices.Clone(b)
	}
	return &c
}

func buildMem(t testing.TB, n int) (*memPages, *Tree) {
	m := &memPages{ps: 512, pages: map[pager.PageID][]byte{}, next: 1}
	tr := Edit(m, 0)
	for _, i := range rand.New(rand.NewSource(4)).Perm(n) {
		v := []byte("un valor qualsevol")
		if i%10 == 0 {
			v = make([]byte, 1200) // 3 pàgines d'overflow
		}
		put(t, tr, intKey(i), v)
	}
	return m, tr
}

// Un fitxer corrupte ha de donar errors, mai un panic ni un bucle infinit.
func TestCorruptPagesNeverPanic(t *testing.T) {
	base, orig := buildMem(t, 400)
	ids := slices.Sorted(maps.Keys(base.pages))
	rng := rand.New(rand.NewSource(5))
	detected := 0
	for range 2000 {
		m := base.clone()
		for range 1 + rng.Intn(4) {
			b := m.pages[ids[rng.Intn(len(ids))]]
			off := rng.Intn(len(b))
			if rng.Intn(2) == 0 {
				off = rng.Intn(64) // capçalera i primers slots
			}
			b[off] = byte(rng.Intn(256))
		}
		if _, err := Edit(m, orig.Root()).Check(nil); err != nil {
			detected++
		}
		tr := Edit(m, orig.Root())
		c := tr.Cursor()
		for ok, i := c.First(), 0; ok && i < 2000; ok, i = c.Next(), i+1 {
			c.Value()
		}
		for ok, i := c.Last(), 0; ok && i < 2000; ok, i = c.Prev(), i+1 {
		}
		for range 30 {
			k := intKey(rng.Intn(400))
			tr.Get(k)
			tr.Put(k, make([]byte, rng.Intn(100)))
			tr.Put(k, make([]byte, rng.Intn(2000)))
			tr.Delete(intKey(rng.Intn(400)))
		}
	}
	if detected < 500 {
		t.Fatalf("Check només ha detectat %d corrupcions de 2000", detected)
	}
}

func TestOverflow(t *testing.T) {
	for _, ps := range []int{512, 4096} {
		p, _ := newPager(t, ps)
		tx := begin(t, p)
		tr := Edit(tx, 0)
		inline, page := MaxInline(ps)-1, ps-overflowHeader
		sizes := map[int]int{ // longitud del valor -> pàgines d'overflow
			inline: 0, inline + 1: 1, page: 1, page + 1: 2, 3 * page: 3, 3*page + 1: 4,
			MaxValue: (MaxValue + page - 1) / page,
		}
		for size, pages := range sizes {
			v := make([]byte, size)
			rand.New(rand.NewSource(int64(size))).Read(v)
			put(t, tr, []byte("k"), v) // substitueix l'anterior i n'allibera les pàgines
			if st := check(t, tr); st.OverflowPages != pages || st.Entries != 1 {
				t.Fatalf("valor de %d: %+v, esperava %d pàgines", size, st, pages)
			}
			if got, ok, err := tr.Get([]byte("k")); err != nil || !ok || !bytes.Equal(got, v) {
				t.Fatalf("valor de %d: ok=%v err=%v", size, ok, err)
			}
		}
		del(t, tr, []byte("k"), true)
		commit(t, tx, tr)
		checkNoLeaks(t, p)
	}
}

func TestOverflowAliasedValue(t *testing.T) {
	p, _ := newPager(t, 512)
	tr := Edit(begin(t, p), 0)
	want := bytes.Repeat([]byte("abc"), 150) // una pàgina: Get no la copia
	put(t, tr, []byte("a"), want)
	for _, k := range []string{"a", "b", "a"} {
		v, _, err := tr.Get([]byte("a"))
		if err != nil {
			t.Fatal(err)
		}
		put(t, tr, []byte(k), v)
	}
	verify(t, tr, map[string]string{"a": string(want), "b": string(want)})
}

func TestCursorValueAfterModification(t *testing.T) {
	p, _ := newPager(t, 512)
	tr := Edit(begin(t, p), 0)
	put(t, tr, []byte("a"), make([]byte, 3000))
	put(t, tr, []byte("b"), []byte("b"))
	c := tr.Cursor()
	if c.First(); len(value(t, c)) != 3000 {
		t.Fatal("valor incorrecte")
	}
	put(t, tr, []byte("a"), []byte("nou"))
	if string(value(t, c)) != "nou" {
		t.Fatal("s'ha de veure el valor nou")
	}
	del(t, tr, []byte("a"), true)
	if _, err := c.Value(); !errors.Is(err, ErrDeleted) {
		t.Fatal(err)
	}
	if !c.Next() || string(value(t, c)) != "b" || c.Next() {
		t.Fatal("el cursor ha de continuar")
	}
	if v, err := c.Value(); v != nil || err != nil {
		t.Fatal(v, err)
	}
}

func TestCheckDetectsOverflow(t *testing.T) {
	cases := map[string]func(m *memPages, ref, first []byte){
		"massa llarg": func(m *memPages, ref, first []byte) { le.PutUint32(ref, MaxValue+1) },
		"zero":        func(m *memPages, ref, first []byte) { le.PutUint32(ref, 0) },
		"curta":       func(m *memPages, ref, first []byte) { le.PutUint32(ref, 400) },
		"llarga":      func(m *memPages, ref, first []byte) { le.PutUint32(ref, 5000) },
		"cicle":       func(m *memPages, ref, first []byte) { copy(first[8:16], ref[4:12]) },
		"tipus":       func(m *memPages, ref, first []byte) { first[4] = kindLeaf },
	}
	for name, breakIt := range cases {
		m := &memPages{ps: 512, pages: map[pager.PageID][]byte{}, next: 1}
		tr := Edit(m, 0)
		put(t, tr, []byte("k"), make([]byte, 1200))
		check(t, tr)
		ref, _ := node(m.pages[tr.Root()]).payload(0)
		breakIt(m, ref, m.pages[parseOverflowRef(ref).first])
		if _, err := tr.Check(nil); !errors.Is(err, ErrCorrupt) {
			t.Errorf("Check, %s: %v", name, err)
		}
		if _, _, err := tr.Get([]byte("k")); name != "cicle" && !errors.Is(err, ErrCorrupt) {
			t.Errorf("Get, %s: %v", name, err)
		}
	}
}

func TestCheckDetects(t *testing.T) {
	cases := map[string]func(m *memPages, root node){
		"cicle": func(m *memPages, r node) { r.setChild(1, r.child(0)) },
		"claus": func(m *memPages, r node) {
			n := node(m.pages[r.child(0)])
			n[headerSize], n[headerSize+2] = n[headerSize+2], n[headerSize]
		},
		"rang":         func(m *memPages, r node) { a, b := r.child(0), r.child(1); r.setChild(0, b); r.setChild(1, a) },
		"bytes vius":   func(m *memPages, r node) { r.setLive(r.live() - 1) },
		"tipus":        func(m *memPages, r node) { m.pages[r.child(0)][4] = 9 },
		"overflow":     func(m *memPages, r node) { n := node(m.pages[r.child(0)]); n[n.cellOffset(1)+3] |= 0x80 },
		"fulla buida":  func(m *memPages, r node) { node(m.pages[r.child(0)]).setCount(0) },
		"primera clau": func(m *memPages, r node) { n := r; n[n.cellOffset(0)+8] = 1 },
	}
	for name, breakIt := range cases {
		m, tr := buildMem(t, 60)
		root := node(m.pages[tr.Root()])
		if root.isLeaf() {
			t.Fatal("cal un arbre amb nodes interiors")
		}
		check(t, tr)
		breakIt(m, root)
		if _, err := tr.Check(nil); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: esperava ErrCorrupt, rebut %v", name, err)
		}
	}
}

// Separadors molt curts i molt llargs barrejats, amb pocs fills per node: és
// el que fa redistribuir nodes interiors i que un separador nou més llarg faci
// vessar el pare.
func TestExtremeSeparators(t *testing.T) {
	const ps = 512
	for seed := range int64(40) {
		rng := rand.New(rand.NewSource(seed))
		tr := Edit(&memPages{ps: ps, pages: map[pager.PageID][]byte{}, next: 1}, 0)
		model := map[string]string{}
		key := func() []byte {
			k := []byte{byte(rng.Intn(40))}
			if k[0]%2 == 0 {
				k = append(k, bytes.Repeat([]byte{'p'}, MaxKey(ps)-3)...)
			}
			return binary.BigEndian.AppendUint16(k, uint16(rng.Intn(30)))
		}
		for i := range 6000 {
			k := key()
			if _, ok := model[string(k)]; ok && i/1000%2 == 1 {
				del(t, tr, k, true)
				delete(model, string(k))
			} else if i/1000%2 == 0 {
				v := strings.Repeat("v", rng.Intn(MaxInline(ps)-len(k)+1))
				put(t, tr, k, []byte(v))
				model[string(k)] = v
			}
			if i%10 == 0 {
				if st := check(t, tr); st.Entries != len(model) {
					t.Fatalf("llavor %d, pas %d: %d entrades de %d", seed, i, st.Entries, len(model))
				}
			}
		}
		verify(t, tr, model)
	}
}

func TestDrop(t *testing.T) {
	m, tr := buildMem(t, 400)
	if st := check(t, tr); st.Depth < 3 || st.OverflowPages == 0 {
		t.Fatalf("cal un arbre més variat: %+v", st)
	}
	c := tr.Cursor()
	c.First()
	if err := tr.Drop(); err != nil {
		t.Fatal(err)
	}
	if len(m.pages) != 0 || tr.Root() != 0 {
		t.Fatalf("han quedat %d pàgines", len(m.pages))
	}
	if c.Next() || c.Err() != nil {
		t.Fatal("el cursor s'havia d'acabar", c.Err())
	}
	put(t, tr, []byte("a"), nil) // es pot tornar a fer servir
	verify(t, tr, map[string]string{"a": ""})
}

func TestPageCycle(t *testing.T) {
	m, tr := buildMem(t, 60)
	root := node(m.pages[tr.Root()])
	for i := range root.count() {
		root.setChild(i, tr.Root())
	}
	if _, _, err := tr.Get(intKey(1)); !errors.Is(err, ErrCorrupt) {
		t.Fatal(err)
	}
	if err := tr.Put(intKey(1), nil); !errors.Is(err, ErrCorrupt) {
		t.Fatal(err)
	}
	if c := tr.Cursor(); c.First() || !errors.Is(c.Err(), ErrCorrupt) {
		t.Fatal(c.Err())
	}
}

// Si una operació falla a mitges, l'arbre s'ha de negar a continuar; si falla
// abans de modificar res, ha de seguir sencer.
func TestInjectedErrors(t *testing.T) {
	base, orig := buildMem(t, 300)
	base.noDirty = true // obliga a copiar cada pàgina
	broken := 0
	for fail := 1; fail < 400; fail++ {
		m := base.clone()
		tr := Edit(m, orig.Root())
		m.failIn = fail
		var err error
		for i := 0; err == nil && i < 300; i++ {
			if i%4 == 3 {
				err = tr.Put(intKey(1000+i), make([]byte, 100+i%8*100))
			} else {
				_, err = tr.Delete(intKey(i))
			}
		}
		if !errors.Is(err, errInjected) {
			t.Fatalf("fallada %d: %v", fail, err)
		}
		if tr.err == nil {
			check(t, tr)
			continue
		}
		broken++
		_, _, errGet := tr.Get(intKey(1))
		_, errDel := tr.Delete(intKey(1))
		_, errCheck := tr.Check(nil)
		c := tr.Cursor()
		if c.First() || c.Err() == nil || errGet == nil || errDel == nil || errCheck == nil || tr.Put(nil, nil) == nil {
			t.Fatal("un arbre a mig modificar no s'ha de poder fer servir")
		}
	}
	if broken == 0 {
		t.Fatal("cap fallada a mitja modificació")
	}
}

func benchTree(b *testing.B, n int) *Tree {
	p, _ := newPager(b, 4096)
	tr := Edit(begin(b, p), 0)
	for i := range n {
		put(b, tr, intKey(i), make([]byte, 100))
	}
	return tr
}

func BenchmarkGet(b *testing.B) {
	tr := benchTree(b, 100000)
	b.ResetTimer()
	for i := range b.N {
		tr.Get(intKey(i * 7919 % 100000))
	}
}

func BenchmarkPutRandom(b *testing.B) {
	tr := benchTree(b, 0)
	rng := rand.New(rand.NewSource(1))
	v := make([]byte, 100)
	b.ResetTimer()
	for range b.N {
		put(b, tr, intKey(rng.Int()), v)
	}
}

func BenchmarkScan(b *testing.B) {
	c := benchTree(b, 100000).Cursor()
	b.ResetTimer()
	for range b.N {
		if !c.Next() {
			c.First()
		}
	}
}
