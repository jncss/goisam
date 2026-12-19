package goisam

import (
	"errors"
	"fmt"
	"reflect"
)

// ErrSumOverflow means that a sum does not fit in the type of the values.
var ErrSumOverflow = errors.New("goisam: the sum does not fit")

// Number is the types that can be added up, also when a new one is defined from
// them, like time.Duration.
type Number interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 |
		~float32 | ~float64
}

// Summary summarizes the values of some records. Without any record, everything
// is 0.
type Summary[V Number] struct {
	Count         int // how many records
	Sum, Min, Max V
}

// Mean is the average, or 0 if there are no records.
func (s Summary[V]) Mean() float64 {
	if s.Count == 0 {
		return 0
	}
	return float64(s.Sum) / float64(s.Count)
}

func (s *Summary[V]) add(v V) error {
	sum := s.Sum + v
	if v > 0 && sum < s.Sum || v < 0 && sum > s.Sum {
		return fmt.Errorf("%w in type %T", ErrSumOverflow, v)
	}
	if s.Count == 0 {
		s.Min, s.Max = v, v
	}
	s.Count++
	s.Sum, s.Min, s.Max = sum, min(s.Min, v), max(s.Max, v)
	return nil
}

// Group is the summary of the records that have the same key.
type Group[K comparable, V Number] struct {
	Key K
	Summary[V]
}

// KeyCount tells how many records have a key.
type KeyCount[K comparable] struct {
	Key   K
	Count int
}

// Sum adds up a value of each record of the query:
//
//	total, err := goisam.Sum(invoices.By("client").Eq(7), func(i *Invoice) int64 { return i.Total })
//
// If the sum does not fit in type V, it returns ErrSumOverflow.
func Sum[T any, V Number](q Query[T], value func(*T) V) (V, error) {
	s, err := Summarize(q, value)
	return s.Sum, err
}

// Summarize is like Sum, but it also tells how many records there are, the
// smallest value, the largest one and the average.
func Summarize[T any, V Number](q Query[T], value func(*T) V) (Summary[V], error) {
	var s Summary[V]
	err := q.visit(func(rec *T) error { return s.add(value(rec)) })
	if err != nil {
		return Summary[V]{}, err
	}
	return s, nil
}

// GroupBy puts together the records of the query that have the same key, and
// summarizes the values of each group:
//
//	perClient, err := goisam.GroupBy(invoices.By("client"),
//		func(i *Invoice) int64 { return i.Client },
//		func(i *Invoice) int64 { return i.Total })
//	for _, g := range perClient {
//		fmt.Println(g.Key, g.Count, g.Sum)
//	}
//
// The groups come out in the order in which the query finds the first record of
// each. Only the summaries are kept in memory, not the records. To group by
// more than one thing, the key can be a struct. It cannot be a pointer: two
// equal ones would point to different places.
func GroupBy[T any, K comparable, V Number](q Query[T], key func(*T) K, value func(*T) V) ([]Group[K, V], error) {
	if reflect.TypeFor[K]().Kind() == reflect.Pointer {
		return nil, fmt.Errorf("%w: cannot group by a pointer (%v): use the value", ErrKeyType, reflect.TypeFor[K]())
	}
	var groups []Group[K, V]
	at := map[K]int{}
	err := q.visit(func(rec *T) error {
		k := key(rec)
		i, ok := at[k]
		if !ok {
			i = len(groups)
			at[k] = i
			groups = append(groups, Group[K, V]{Key: k})
		}
		if err := groups[i].add(value(rec)); err != nil {
			return fmt.Errorf("group %v: %w", k, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return groups, nil
}

// CountBy counts how many records of the query have each key. It sorts them
// like GroupBy.
func CountBy[T any, K comparable](q Query[T], key func(*T) K) ([]KeyCount[K], error) {
	groups, err := GroupBy(q, key, func(*T) int8 { return 0 })
	if err != nil {
		return nil, err
	}
	counts := make([]KeyCount[K], len(groups))
	for i, g := range groups {
		counts[i] = KeyCount[K]{g.Key, g.Count}
	}
	return counts, nil
}

// visit calls f with each record of the query, until it returns an error.
func (q Query[T]) visit(f func(*T) error) error {
	for rec, err := range q.All() {
		if err == nil {
			err = f(&rec)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
