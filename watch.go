package goisam

import (
	"context"
	"log/slog"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// DefaultSlowTx is the default value of Options.SlowTx.
const DefaultSlowTx = time.Second

// watcher tells the Logger of the options about what goes slowly or fails.
type watcher struct {
	log  *slog.Logger
	slow time.Duration // 0 = nothing is measured
}

func (o *Options) watcher() watcher {
	if o == nil {
		return watcher{}
	}
	w := watcher{log: o.Logger, slow: o.SlowTx}
	if w.slow == 0 {
		w.slow = DefaultSlowTx
	}
	if w.log == nil || w.slow < 0 {
		w.slow = 0
	}
	return w
}

// onFail is what the pager calls when the file cannot be written any more.
func (o *Options) onFail() func(error) {
	if o.Logger == nil {
		return nil
	}
	return func(err error) {
		o.Logger.Error("goisam: writing has failed: the file has to be closed and opened again", "err", err)
	}
}

// txTimes are the moments of a transaction. For a View there is only start.
type txTimes struct {
	start  time.Time
	turn   time.Time // when it got the write turn
	commit time.Time // when f ended
}

// report writes a line if the transaction has been slow. It is called when it
// has already ended, so that a slow Logger does not hold up the others.
func (w watcher) report(ctx context.Context, kind string, t *txTimes, err error) {
	total := time.Since(t.start)
	if total < w.slow || !w.log.Enabled(ctx, slog.LevelWarn) {
		return
	}
	at, pc := caller()
	r := slog.NewRecord(time.Now(), slog.LevelWarn, "goisam: slow "+kind, pc)
	if at != "" {
		r.AddAttrs(slog.String("at", at))
	}
	unit := time.Millisecond
	if total < 100*unit {
		unit = time.Microsecond
	}
	round := func(d time.Duration) time.Duration { return d.Round(unit) }
	r.AddAttrs(slog.Duration("total", round(total)))
	if kind == "Update" {
		var wait, run, commit time.Duration
		switch {
		case t.turn.IsZero():
			wait = total
		case t.commit.IsZero(): // f has panicked
			wait = t.turn.Sub(t.start)
			run = total - wait
		default:
			wait, run = t.turn.Sub(t.start), t.commit.Sub(t.turn)
			commit = total - wait - run
		}
		r.AddAttrs(slog.Duration("wait", round(wait)), slog.Duration("run", round(run)), slog.Duration("commit", round(commit)))
	}
	if err != nil {
		r.AddAttrs(slog.Any("err", err))
	}
	w.log.Handler().Handle(ctx, r)
}

var pkgPath = reflect.TypeFor[DB]().PkgPath()

// caller finds the line of the program that has made the transaction: the first
// one that is not from this package, as Store, Query and Tables also make them.
// It is "" within an iter.Pull, which walks the query apart from the program.
func caller() (at string, pc uintptr) {
	var pcs [64]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		f, more := frames.Next()
		inside := strings.HasPrefix(f.Function, pkgPath+".") && !strings.HasSuffix(f.File, "_test.go")
		if f.Function != "" && !inside && !strings.HasPrefix(f.Function, "runtime.") && !strings.HasPrefix(f.Function, "iter.") {
			// CallersFrames takes one from the pc, and slog calls it again.
			return filepath.Base(filepath.Dir(f.File)) + "/" + filepath.Base(f.File) + ":" + strconv.Itoa(f.Line), f.PC + 1
		}
		if !more {
			return "", 0
		}
	}
}
