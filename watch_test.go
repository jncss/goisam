package goisam

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// logBuffer is a Logger whose lines can be read back.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(l, &slog.HandlerOptions{AddSource: true}))
}

type slowLine struct {
	Msg, At, Err             string
	Total, Wait, Run, Commit time.Duration
	Source                   struct {
		File string
		Line int
	}
}

// take returns the lines written since the last time.
func (l *logBuffer) take(t *testing.T) []slowLine {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []slowLine
	for d := json.NewDecoder(&l.b); d.More(); {
		var s slowLine
		must(t, d.Decode(&s))
		out = append(out, s)
	}
	l.b.Reset()
	return out
}

func (l *logBuffer) one(t *testing.T, msg string) slowLine {
	t.Helper()
	lines := l.take(t)
	if len(lines) != 1 || lines[0].Msg != msg {
		t.Fatalf("%+v, want one %q", lines, msg)
	}
	return lines[0]
}

func TestSlowTx(t *testing.T) {
	const slow, long = 20 * time.Millisecond, 40 * time.Millisecond
	var log logBuffer
	db := must2(Open(filepath.Join(t.TempDir(), "a.db"), &Options{NoSync: true, Logger: log.logger(), SlowTx: slow}))
	defer db.Close()
	b := must2(OpenAll[shop](db))
	log.take(t) // a busy machine can take long to do anything

	// here is the line of the call after it.
	here := func() (string, int) {
		_, file, line, _ := runtime.Caller(1)
		return filepath.Base(file), line + 1
	}
	check := func(s slowLine, file string, line int) {
		t.Helper()
		if s.Source.Line != line || filepath.Base(s.Source.File) != file || !strings.HasSuffix(s.At, "/"+file+":"+itoa(line)) {
			t.Errorf("at %s, source %+v, want %s:%d", s.At, s.Source, file, line)
		}
	}

	file, line := here()
	must(t, db.Update(func(*Tx) error { time.Sleep(long); return nil }))
	s := log.one(t, "goisam: slow Update")
	check(s, file, line)
	if s.Run < slow || s.Total < s.Run || s.Err != "" {
		t.Errorf("%+v", s)
	}

	// The program's own line, whatever goisam function has made the transaction.
	file, line = here()
	must(t, b.Update(func(*shop) error { time.Sleep(long); return nil }))
	check(log.one(t, "goisam: slow Update"), file, line)
	must(t, b.Clients.Insert(&client{Name: "Anna"}, &client{Name: "Pere"}))
	log.take(t)
	file, line = here()
	for _, err := range b.Clients.All() {
		must(t, err)
		time.Sleep(slow)
	}
	s = log.one(t, "goisam: slow View")
	check(s, file, line)
	if s.Total < slow {
		t.Errorf("%+v", s)
	}

	// The error is told too, and that of a panic is not lost.
	fail := errors.New("no")
	if err := db.View(func(*Tx) error { time.Sleep(long); return fail }); err != fail {
		t.Fatal(err)
	}
	if s = log.one(t, "goisam: slow View"); s.Err != "no" {
		t.Errorf("%+v", s)
	}
	func() {
		defer func() { recover() }()
		db.Update(func(*Tx) error { time.Sleep(long); panic("no") })
	}()
	if s = log.one(t, "goisam: slow Update"); s.Run < slow {
		t.Errorf("%+v", s)
	}

	// The one that waits says so. The one that makes it wait is slow too.
	in, done := make(chan bool), make(chan error)
	go func() {
		done <- db.Update(func(*Tx) error { close(in); time.Sleep(5 * long); return nil })
	}()
	<-in
	must(t, db.Update(func(*Tx) error { return nil }))
	must(t, <-done)
	lines := log.take(t)
	if len(lines) != 2 {
		t.Fatalf("%+v", lines)
	}
	if lines[0].Wait < lines[1].Wait {
		lines[0], lines[1] = lines[1], lines[0]
	}
	if w := lines[0]; w.Wait < slow || w.Run > w.Wait {
		t.Errorf("%+v", w)
	}
	if r := lines[1]; r.Run < long || r.Wait > r.Run {
		t.Errorf("%+v", r)
	}

	// One that gives up while it waits.
	in = make(chan bool)
	out := make(chan bool)
	go func() {
		done <- db.Update(func(*Tx) error { close(in); <-out; return nil })
	}()
	<-in
	ctx, cancel := context.WithTimeout(context.Background(), long)
	defer cancel()
	if err := db.UpdateContext(ctx, func(*Tx) error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if s = log.one(t, "goisam: slow Update"); s.Wait < slow || s.Run != 0 || s.Commit != 0 || s.Err == "" {
		t.Errorf("%+v", s)
	}
	close(out)
	must(t, <-done)
}

func TestSlowTxRounding(t *testing.T) {
	var log logBuffer
	db := must2(OpenMemory(&Options{Logger: log.logger(), SlowTx: 1}))
	defer db.Close()
	for range 100 { // the total of one can be 0 where the clock is coarse
		must(t, db.Update(func(*Tx) error { time.Sleep(50 * time.Microsecond); return nil }))
	}
	for _, s := range log.take(t) {
		if s.Total > 0 {
			return
		}
	}
	t.Fatal("they are all 0")
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestSlowTxOptions(t *testing.T) {
	var log logBuffer
	for _, c := range []struct {
		o    *Options
		want time.Duration
	}{
		{nil, 0},
		{&Options{SlowTx: time.Minute}, 0},
		{&Options{Logger: log.logger()}, DefaultSlowTx},
		{&Options{Logger: log.logger(), SlowTx: time.Minute}, time.Minute},
		{&Options{Logger: log.logger(), SlowTx: -1}, 0},
	} {
		db := must2(OpenMemory(c.o))
		if db.watch.slow != c.want {
			t.Errorf("%+v: %v", c.o, db.watch.slow)
		}
		db.Close()
	}
	// Nothing is told of what is fast, nor to a Logger that does not want warnings.
	db := must2(OpenMemory(&Options{Logger: log.logger(), SlowTx: time.Minute}))
	must(t, db.Update(func(*Tx) error { return nil }))
	db.Close()
	quiet := slog.New(slog.NewJSONHandler(&log, &slog.HandlerOptions{Level: slog.LevelError}))
	db = must2(OpenMemory(&Options{Logger: quiet, SlowTx: 1}))
	must(t, db.Update(func(*Tx) error { return nil }))
	db.Close()
	if lines := log.take(t); len(lines) != 0 {
		t.Fatalf("%+v", lines)
	}
}
