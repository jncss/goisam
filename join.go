package goisam

import (
	"errors"
	"fmt"
	"iter"
	"reflect"
	"slices"
)

// Pair is a record together with what Join or JoinMany has found for it in the
// other table.
type Pair[L, R any] struct {
	Left  L
	Right R
}

// Join walks the records of the query, each with the one that its field ref
// refers to in table to:
//
//	for p, err := range goisam.Join(invoices.By("date").Limit(20), "client", clients) {
//		if err != nil {
//			return err
//		}
//		fmt.Println(p.Left.ID, p.Right.Name)
//	}
//
// ref is the name of a field with the option ref=table; if it has none, or it is
// of another table, Join returns ErrSchema. Right is nil only if the field is
// nil. Each pair has its own copy of the record.
//
// The pairs come out in the order of the query, and errors are given as in
// Query.All. Both tables are read in the same transaction: that of With, if
// either has one, or else one for the whole walk.
func Join[L, R any](q Query[L], ref string, to *Store[R]) iter.Seq2[Pair[L, *R], error] {
	return join(q, to, func(q Query[L], to *Store[R]) (func(*L) (*R, error), error) {
		from := q.s.m
		if err := from.checkRef(ref, to.m); err != nil {
			return nil, err
		}
		f := &from.fields[from.byName[ref]]
		return func(rec *L) (*R, error) {
			key, err := f.encode(reflect.ValueOf(rec).Elem().FieldByIndex(f.path))
			if err != nil || key == nil {
				return nil, err
			}
			r, err := to.Get(key)
			if errors.Is(err, ErrNotFound) {
				// It only happens if another program has removed the reference.
				return nil, fmt.Errorf("%w: %v in table %q, from field %q of %q", err, key, to.m.def.Name, ref, from.def.Name)
			}
			if err != nil {
				return nil, err
			}
			return &r, nil
		}, nil
	})
}

// JoinMany is Join from the other side. It walks the records of the query, each
// with all those of table from whose field ref refers to it:
//
//	for p, err := range goisam.JoinMany(clients.By("city").Eq("Girona"), invoices, "client") {
//		if err != nil {
//			return err
//		}
//		fmt.Println(p.Left.Name, len(p.Right))
//	}
//
// Those without any also come out, with an empty Right. Right follows the order
// of the primary key, if it begins with ref, or else that of the first index of
// the struct that begins with it. Only the Right of one record is in memory at
// a time.
//
// The rest is as in Join.
func JoinMany[L, R any](q Query[L], from *Store[R], ref string) iter.Seq2[Pair[L, []R], error] {
	return join(q, from, func(q Query[L], from *Store[R]) (func(*L) ([]R, error), error) {
		if err := from.m.checkRef(ref, q.s.m); err != nil {
			return nil, err
		}
		index := from.m.refIndex(ref)
		return func(rec *L) ([]R, error) {
			key, err := q.s.m.key(reflect.ValueOf(rec).Elem())
			if err != nil {
				return nil, err
			}
			return from.By(index).Eq(key...).Slice()
		}, nil
	})
}

// join walks the query and adds to each record what find gives for it. prepare
// receives the two tables already bound to the same transaction.
func join[L, R, V any](q Query[L], s *Store[R], prepare func(Query[L], *Store[R]) (func(*L) (V, error), error)) iter.Seq2[Pair[L, V], error] {
	var update uint64
	if q.s.tx == nil && s.tx == nil {
		update = q.s.db.updateHere()
	}
	return func(yield func(Pair[L, V], error) bool) {
		walk := func(tx *Tx) error {
			q := q
			q.s = q.s.With(tx)
			find, err := prepare(q, s.With(tx))
			if err != nil {
				return err
			}
			for rec, err := range q.all() {
				if err != nil {
					return err
				}
				v, err := find(&rec)
				if err != nil {
					return err
				}
				if !yield(Pair[L, V]{rec, v}, nil) {
					return nil
				}
			}
			return nil
		}
		tx := q.s.tx
		if tx == nil {
			tx = s.tx
		}
		var err error
		switch {
		case q.s.db != s.db:
			err = fmt.Errorf("%w: tables %q and %q belong to different DBs", ErrNeedWith, q.s.m.def.Name, s.m.def.Name)
		case s.tx != nil && s.tx != tx:
			err = fmt.Errorf("%w: tables %q and %q are in different transactions", ErrNeedWith, q.s.m.def.Name, s.m.def.Name)
		case tx != nil:
			err = walk(tx)
		case q.s.db.stillIn(update):
			err = ErrNeedWith
		default:
			err = q.s.db.viewStore(walk)
		}
		if err != nil {
			yield(Pair[L, V]{}, err)
		}
	}
}

// checkRef checks that a field refers to the table of another model.
func (m *model) checkRef(field string, to *model) error {
	i, ok := m.byName[field]
	if !ok {
		return fmt.Errorf("%w: %v has no field %q", ErrSchema, m.typ, field)
	}
	if m.def.Fields[i].Ref != to.def.Name {
		return fmt.Errorf("%w: field %q of %v does not have ref=%s", ErrSchema, field, m.typ, to.def.Name)
	}
	return nil
}

// refIndex returns an index that begins with a field with ref ("" = primary
// key). newModel has checked that there is one.
func (m *model) refIndex(field string) string {
	if m.def.Key[0].Name == field {
		return ""
	}
	i := slices.IndexFunc(m.def.Indexes, func(ix Index) bool { return ix.Fields[0].Name == field && !ix.Fields[0].Text })
	return m.def.Indexes[i].Name
}
