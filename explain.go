package goisam

import (
	"fmt"
	"time"
)

// Plan tells the work that a query takes. See Query.Explain.
type Plan struct {
	Table    string
	Index    string        // "" = the primary key
	Read     int           // how many records it has had to read
	Returned int           // how many it has returned
	Sorted   bool          // OrderBy has sorted them in memory
	Time     time.Duration // how long it has taken
}

// String gives the plan in one line, for example:
//
//	clients by city: 12 read, 3 returned, 85µs
func (p Plan) String() string {
	index, sorted := p.Index, ""
	if index == "" {
		index = "primary key"
	}
	if p.Sorted {
		sorted = ", sorted in memory"
	}
	return fmt.Sprintf("%s by %s: %d read, %d returned%s, %v", p.Table, index, p.Read, p.Returned, sorted, p.Time.Round(time.Microsecond))
}

// Explain runs the query, without giving its records, and tells the work it has
// taken:
//
//	p, err := clients.Where(func(c *Client) bool { return c.City == "Vic" }).Explain()
//	fmt.Println(p) // clients by primary key: 20000 read, 36 returned, 7.011ms
//
// If it reads many more records than it returns, an index on what Where or
// OrderBy look at would make it faster. With few records it is not noticeable:
// it has to be tried with as many as there will really be.
func (q Query[T]) Explain() (Plan, error) {
	p := Plan{Table: q.s.m.def.Name, Index: q.index, Sorted: len(q.order) > 0}
	q.read = &p.Read
	start := time.Now()
	for _, err := range q.all() {
		if err != nil {
			return Plan{}, err
		}
		p.Returned++
	}
	p.Time = time.Since(start)
	return p, nil
}
