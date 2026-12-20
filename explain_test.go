package goisam

import (
	"testing"
	"time"
)

func TestExplain(t *testing.T) {
	s := clientStore(t) // C Girona 30, B Reus 50, A Girona 40, D Vic 30
	old := func(c *client) bool { return c.Age >= 40 }
	carla := must2(s.Get(1))
	for _, c := range []struct {
		q    Query[client]
		want Plan
	}{
		{s.By(""), Plan{Index: "", Read: 4, Returned: 4}},
		{s.By("").Eq(2), Plan{Index: "", Read: 1, Returned: 1}},
		{s.By("").Eq(9), Plan{Index: ""}},
		{s.Where(old), Plan{Index: "", Read: 4, Returned: 2}},
		{s.Where(old).Limit(1), Plan{Index: "", Read: 2, Returned: 1}},
		{s.By("").Limit(0), Plan{Index: ""}},
		{s.By("city_name").Eq("Girona").Where(old), Plan{Index: "city_name", Read: 2, Returned: 1}},
		{s.By("city_name").Reverse().Limit(3), Plan{Index: "city_name", Read: 3, Returned: 3}},
		{s.By("city_name").AfterRecord(&carla), Plan{Index: "city_name", Read: 2, Returned: 2}},
		{s.OrderBy(Asc(name)).Limit(1), Plan{Index: "", Read: 4, Returned: 1, Sorted: true}},
	} {
		c.want.Table = "clients"
		p, err := c.q.Explain()
		must(t, err)
		if p.Time < 0 {
			t.Error("negative time: ", p)
		}
		if p.Time = 0; p != c.want {
			t.Errorf("%v, want %v", p, c.want)
		}
	}
	_, err := s.By("nothing").Explain()
	wantErr(t, err, ErrNoIndex)

	// Within a transaction it sees its changes.
	must(t, s.db.Update(func(tx *Tx) error {
		s := s.With(tx)
		must(t, s.Delete(1))
		if p := must2(s.By("").Explain()); p.Read != 3 {
			t.Error(p)
		}
		return nil
	}))

	for want, p := range map[string]Plan{
		"t by primary key: 3 read, 2 returned, 1.235ms":         {"t", "", 3, 2, false, 1234567 * time.Nanosecond},
		"t by x: 3 read, 2 returned, sorted in memory, 1.235ms": {"t", "x", 3, 2, true, 1234567 * time.Nanosecond},
	} {
		if p.String() != want {
			t.Error(p)
		}
	}
}
