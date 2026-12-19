package goisam

import (
	"errors"
	"fmt"
	"reflect"
)

// ErrSumOverflow indica que una suma no cap al tipus dels valors.
var ErrSumOverflow = errors.New("goisam: la suma no hi cap")

// Number són els tipus que es poden sumar, també si se'n defineix un de nou, com
// time.Duration.
type Number interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 |
		~float32 | ~float64
}

// Summary resumeix els valors d'uns quants registres. Sense cap registre, tot és 0.
type Summary[V Number] struct {
	Count         int // quants registres
	Sum, Min, Max V
}

// Mean és la mitjana, o 0 si no hi ha cap registre.
func (s Summary[V]) Mean() float64 {
	if s.Count == 0 {
		return 0
	}
	return float64(s.Sum) / float64(s.Count)
}

func (s *Summary[V]) add(v V) error {
	sum := s.Sum + v
	if v > 0 && sum < s.Sum || v < 0 && sum > s.Sum {
		return fmt.Errorf("%w en un %T", ErrSumOverflow, v)
	}
	if s.Count == 0 {
		s.Min, s.Max = v, v
	}
	s.Count++
	s.Sum, s.Min, s.Max = sum, min(s.Min, v), max(s.Max, v)
	return nil
}

// Group és el resum dels registres que tenen la mateixa clau.
type Group[K comparable, V Number] struct {
	Key K
	Summary[V]
}

// KeyCount diu quants registres tenen una clau.
type KeyCount[K comparable] struct {
	Key   K
	Count int
}

// Sum suma un valor de cada registre de la consulta:
//
//	total, err := goisam.Sum(factures.By("client").Eq(7), func(f *Factura) int64 { return f.Total })
//
// Si la suma no cap al tipus V, retorna ErrSumOverflow.
func Sum[T any, V Number](q Query[T], value func(*T) V) (V, error) {
	s, err := Summarize(q, value)
	return s.Sum, err
}

// Summarize és com Sum, però també diu quants registres hi ha, el valor més petit, el
// més gran i la mitjana.
func Summarize[T any, V Number](q Query[T], value func(*T) V) (Summary[V], error) {
	var s Summary[V]
	err := q.visit(func(rec *T) error { return s.add(value(rec)) })
	if err != nil {
		return Summary[V]{}, err
	}
	return s, nil
}

// GroupBy ajunta els registres de la consulta que tenen la mateixa clau, i resumeix
// els valors de cada grup:
//
//	perClient, err := goisam.GroupBy(factures.By("client"),
//		func(f *Factura) int64 { return f.Client },
//		func(f *Factura) int64 { return f.Total })
//	for _, g := range perClient {
//		fmt.Println(g.Key, g.Count, g.Sum)
//	}
//
// Els grups surten en l'ordre en què la consulta en troba el primer registre. Només
// guarda els resums en memòria, no els registres. Per agrupar per més d'una cosa, la
// clau pot ser una estructura. No pot ser un punter: dos d'iguals apuntarien a llocs
// diferents.
func GroupBy[T any, K comparable, V Number](q Query[T], key func(*T) K, value func(*T) V) ([]Group[K, V], error) {
	if reflect.TypeFor[K]().Kind() == reflect.Pointer {
		return nil, fmt.Errorf("%w: no es pot agrupar per un punter (%v): cal el valor", ErrKeyType, reflect.TypeFor[K]())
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
			return fmt.Errorf("grup %v: %w", k, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return groups, nil
}

// CountBy compta quants registres de la consulta té cada clau. Els ordena com GroupBy.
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

// visit crida f amb cada registre de la consulta, fins que retorna un error.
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
