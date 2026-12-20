package goisam

import (
	"fmt"
	"strings"
	"testing"
)

func TestExistsAndKeys(t *testing.T) {
	db := emptyDB(t)
	clients := store[client](t, db, "clients")
	for i, name := range []string{"Anna", "Biel", "Carla", "Dani"} {
		must(t, clients.Insert(&client{Name: name, City: []string{"Vic", "Olot"}[i%2], Age: 20 + i}))
	}
	for key, want := range map[int64]bool{1: true, 4: true, 0: false, 5: false} {
		if got, err := clients.Exists(key); err != nil || got != want {
			t.Fatal(key, got, err)
		}
	}
	_, err := clients.Exists("x")
	wantErr(t, err, ErrKeyType)

	keys := func(q Query[client]) string {
		t.Helper()
		var out []string
		for k, err := range q.Keys() {
			must(t, err)
			out = append(out, strings.TrimSpace(fmt.Sprintln(k...)))
		}
		return strings.Join(out, ",")
	}
	for want, q := range map[string]Query[client]{
		"1,2,3,4":                 clients.By(""),
		"Olot Biel 2,Olot Dani 4": clients.By("city_name").Eq("Olot"),
		"Vic Carla 3,Vic Anna 1":  clients.By("city_name").Eq("Vic").Reverse(),
		"23 4,22 3":               clients.By("age").Limit(2),
		"21 2,20 1":               clients.By("age").AfterRecord(&client{ID: 3, Age: 22}),
		"":                        clients.By("").Limit(0),
	} {
		if got := keys(q); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	for range clients.By("").Keys() {
		break // stopping does not give an error
	}
	for _, q := range []Query[client]{clients.Where(func(*client) bool { return true }), clients.OrderBy(Asc(func(c *client) int { return c.Age }))} {
		for _, err := range q.Keys() {
			if err == nil || !strings.Contains(err.Error(), "Keys") {
				t.Fatal(err)
			}
		}
	}
	for _, err := range clients.By("nothing").Keys() {
		wantErr(t, err, ErrNoIndex)
	}
}
