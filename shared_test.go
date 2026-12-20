//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows

package goisam

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type account struct {
	ID      int   `goisam:"id,key"`
	Balance int64 `goisam:"balance,index"`
}

type movement struct {
	ID   int64  `goisam:"id,key,serial"`
	Who  string `goisam:"who,unique=q:1"`
	Num  int    `goisam:"num,unique=q:2"`
	Text string `goisam:"text"`
}

const (
	accounts = 50
	total    = accounts * 1000
)

func sharedOptions() *Options {
	return &Options{PageSize: 512, CachePages: 40, TxPages: 10, NoSync: true, Shared: true}
}

// TestMain plays the child process when TestSharedProcesses starts it.
func TestMain(m *testing.M) {
	if path := os.Getenv("GOISAM_TEST_WORKER"); path != "" {
		if err := worker(path, fmt.Sprint(os.Getpid())); err != nil {
			fmt.Println("ERROR", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// worker works until it is killed. It writes one line per committed
// transaction.
func worker(path, me string) error {
	db, err := Open(path, sharedOptions())
	if err != nil {
		return err
	}
	accs, err := OpenStore[account](db, "accounts")
	if err != nil {
		return err
	}
	movs, err := OpenStore[movement](db, "movements")
	if err != nil {
		return err
	}
	rng := rand.New(rand.NewSource(int64(os.Getpid())))
	for num := 0; ; {
		switch n := rng.Intn(100); {
		case n < 60:
			num++
			err = db.Update(func(tx *Tx) error {
				accs, movs := accs.With(tx), movs.With(tx)
				a, err := accs.Get(rng.Intn(accounts))
				if err != nil {
					return err
				}
				b, err := accs.Get((a.ID + 1 + rng.Intn(accounts-1)) % accounts)
				if err != nil {
					return err
				}
				q := int64(rng.Intn(100))
				a.Balance -= q
				b.Balance += q
				return errors.Join(
					accs.Update(&a, &b),
					movs.Insert(&movement{Who: me, Num: num, Text: strings.Repeat("x", rng.Intn(700))}),
				)
			})
			if err == nil {
				fmt.Println(me, num)
			}
		case n < 97:
			err = db.View(func(tx *Tx) error {
				first, err := summary(accs.With(tx), movs.With(tx))
				if err != nil {
					return err
				}
				time.Sleep(time.Duration(rng.Intn(5)) * time.Millisecond)
				second, err := summary(accs.With(tx), movs.With(tx))
				if err == nil && first != second {
					err = fmt.Errorf("the snapshot has changed: %v, %v", first, second)
				}
				return err
			})
		default:
			err = db.Check()
		}
		if err != nil {
			return err
		}
	}
}

func summary(accs *Store[account], movs *Store[movement]) (s [3]int64, err error) {
	for a, err := range accs.By("balance").All() {
		if err != nil {
			return s, err
		}
		s[0] += a.Balance
		s[1]++
	}
	if s[0] != total || s[1] != accounts {
		return s, fmt.Errorf("the accounts add up to %d and there are %d", s[0], s[1])
	}
	n, err := movs.By("").Count()
	s[2] = int64(n)
	return s, err
}

func TestSharedProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	db, err := Open(path, sharedOptions())
	must(t, err)
	accs := store[account](t, db, "accounts")
	movs := store[movement](t, db, "movements")
	for i := range accounts {
		must(t, accs.Insert(&account{ID: i, Balance: 1000}))
	}

	type proc struct {
		cmd *exec.Cmd
		out *bytes.Buffer
	}
	var all, running []proc
	start := func() {
		p := proc{exec.Command(os.Args[0]), new(bytes.Buffer)}
		p.cmd.Env = append(os.Environ(), "GOISAM_TEST_WORKER="+path)
		p.cmd.Stdout = p.out
		p.cmd.Stderr = p.out
		must(t, p.cmd.Start())
		all, running = append(all, p), append(running, p)
	}
	kill := func(i int) {
		running[i].cmd.Process.Kill()
		running[i].cmd.Wait()
		running = append(running[:i:i], running[i+1:]...)
	}
	defer func() {
		for len(running) > 0 {
			kill(0)
		}
	}()
	for range 4 {
		start()
	}
	seconds := 2 * time.Second
	if s := os.Getenv("GOISAM_STRESS"); s != "" {
		seconds, err = time.ParseDuration(s)
		must(t, err)
	}
	for end := time.Now().Add(seconds); time.Now().Before(end); {
		time.Sleep(time.Duration(rand.Intn(60)) * time.Millisecond)
		kill(rand.Intn(len(running)))
		start()
		_, err := summary(accs, movs) // this process reads from it too
		must(t, err)
	}
	for len(running) > 0 {
		kill(0)
	}

	acked := 0
	for _, p := range all {
		for _, l := range strings.SplitAfter(p.out.String(), "\n") {
			if !strings.HasSuffix(l, "\n") {
				continue // empty, or cut by the kill
			}
			var who string
			var num int
			if n, _ := fmt.Sscanf(l, "%s %d\n", &who, &num); n != 2 {
				t.Fatalf("a process failed: %s", p.out)
			}
			if _, err := movs.By("q").Eq(who, num).First(); err != nil {
				t.Fatalf("commit %s was lost: %v", l, err)
			}
			acked++
		}
	}
	if acked < 20 {
		t.Fatalf("there were only %d commits", acked)
	}
	must(t, db.Check())
	must(t, db.Close())
	db, err = Open(path, nil) // nobody else has it open
	must(t, err)
	must(t, db.Check())
	_, err = summary(store[account](t, db, "accounts"), store[movement](t, db, "movements"))
	must(t, err)
	st := db.Stats()
	t.Logf("%d processes, %d confirmed commits, %+v", len(all), acked, st)
	must(t, db.Close())
}

func TestSharedStores(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	var s [2]*Store[client]
	for i := range s {
		db, err := Open(path, sharedOptions())
		must(t, err)
		defer db.Close()
		s[i] = store[client](t, db, "clients")
	}
	for i := range 100 { // each one sees right away what the other does
		c := client{Name: fmt.Sprint(i)}
		must(t, s[i%2].Insert(&c))
		if c.ID != int64(i+1) {
			t.Fatalf("serial %d, want %d", c.ID, i+1)
		}
		got, err := s[1-i%2].Get(c.ID)
		must(t, err)
		if got.Name != c.Name {
			t.Fatal(got)
		}
	}
}
