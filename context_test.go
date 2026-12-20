package goisam

import (
	"context"
	"testing"
	"time"
)

func TestUpdateContext(t *testing.T) {
	db := emptyDB(t)
	clients := store[client](t, db, "clients")
	count := func() int {
		t.Helper()
		n, err := clients.By("").Count()
		must(t, err)
		return n
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	wantErr(t, db.UpdateContext(ctx, func(*Tx) error { t.Fatal("it must not start"); return nil }), context.Canceled)
	wantErr(t, db.ViewContext(ctx, func(*Tx) error { t.Fatal("it must not start"); return nil }), context.Canceled)

	// Cancelled halfway: nothing is saved.
	ctx, cancel = context.WithCancel(context.Background())
	err := db.UpdateContext(ctx, func(tx *Tx) error {
		if tx.Context() != ctx {
			t.Fatal("tx.Context")
		}
		must(t, clients.With(tx).Insert(&client{Name: "Anna"}))
		cancel()
		return nil
	})
	wantErr(t, err, context.Canceled)
	if n := count(); n != 0 {
		t.Fatal(n)
	}
	must(t, db.Update(func(tx *Tx) error {
		if tx.Context() != context.Background() {
			t.Fatal("tx.Context")
		}
		return nil
	}))

	// Waiting for the turn.
	inside, release := make(chan struct{}), make(chan struct{})
	go db.Update(func(*Tx) error { close(inside); <-release; return nil })
	<-inside
	ctx, cancel = context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	wantErr(t, db.UpdateContext(ctx, func(*Tx) error { return nil }), context.DeadlineExceeded)
	if d := time.Since(start); d > time.Second {
		t.Fatal("it waited", d)
	}
	close(release)
	must(t, db.Update(func(*Tx) error { return nil }))
}

func TestQueryContext(t *testing.T) {
	db := emptyDB(t)
	clients := store[client](t, db, "clients")
	must(t, db.Update(func(tx *Tx) error {
		for range 3000 {
			must(t, clients.With(tx).Insert(&client{Name: "x"}))
		}
		return nil
	}))
	ctx, cancel := context.WithCancel(context.Background())
	n := 0
	var err error
	for _, e := range clients.By("").WithContext(ctx).All() {
		if err = e; err != nil {
			break
		}
		if n++; n == 10 {
			cancel()
		}
	}
	wantErr(t, err, context.Canceled)
	if n > 10+checkEvery {
		t.Fatal("it read", n)
	}
	_, err = clients.By("").WithContext(ctx).Count()
	wantErr(t, err, context.Canceled)
	_, err = clients.OrderBy(Asc(func(c *client) string { return c.Name })).WithContext(ctx).Slice()
	wantErr(t, err, context.Canceled)
	_, err = clients.By("").WithContext(ctx).Update(func(c *client) { c.Name = "y" })
	wantErr(t, err, context.Canceled)
	_, err = clients.By("").WithContext(ctx).Delete()
	wantErr(t, err, context.Canceled)
	if n, err := clients.Where(func(c *client) bool { return c.Name == "x" }).Count(); err != nil || n != 3000 {
		t.Fatal(n, err)
	}

	// The context of the transaction applies to the queries of its Stores.
	ctx, cancel = context.WithCancel(context.Background())
	err = db.ViewContext(ctx, func(tx *Tx) error {
		cancel()
		_, err := clients.With(tx).By("").Count()
		return err
	})
	wantErr(t, err, context.Canceled)
	type shop struct {
		Tables[shop]
		Clients *Store[client] `goisam:"clients"`
	}
	s, err := OpenAll[shop](db)
	must(t, err)
	err = s.ViewContext(ctx, func(s *shop) error { return nil })
	wantErr(t, err, context.Canceled)
	err = s.UpdateContext(ctx, func(s *shop) error { return nil })
	wantErr(t, err, context.Canceled)
	ctx2, cancel2 := context.WithCancel(context.Background())
	err = s.ViewContext(ctx2, func(s *shop) error {
		cancel2()
		_, err := s.Clients.By("").Slice()
		return err
	})
	wantErr(t, err, context.Canceled)
}
