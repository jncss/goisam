// Shop is an example program for goisam: a web to manage clients and invoices.
//
//	go run ./examples/shop -db shop.db
//
// It has no users or passwords: that is why it only listens on the same
// machine.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/jncss/goisam"
)

func main() {
	path := flag.String("db", "shop.db", "data file")
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on")
	backups := flag.String("backups", "", "folder for a daily backup")
	flag.Parse()
	if err := run(*path, *addr, *backups); err != nil {
		log.Fatal(err)
	}
}

func run(path, addr, backups string) (err error) {
	db, err := goisam.Open(path, nil)
	if errors.Is(err, goisam.ErrLocked) {
		return fmt.Errorf("%s is already open: maybe the program is already running", path)
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	b, err := goisam.OpenAll[Shop](db)
	if err != nil {
		return err
	}

	srv := &http.Server{Addr: addr, Handler: newWeb(b), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	if backups != "" {
		done := make(chan struct{})
		go func() {
			defer close(done)
			makeBackups(ctx, db, backups, 24*time.Hour)
		}()
		defer func() { <-done }() // before closing the database
	}
	defer stop()
	stopped := make(chan error, 1)
	go func() {
		<-ctx.Done()
		// Requests in progress are waited for before closing the database.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		stopped <- srv.Shutdown(ctx)
	}()
	log.Printf("open http://%s", addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-stopped
}

// makeBackups makes a backup now and another one each time the given interval
// passes, and keeps 30 of them. If one fails, it reports it and tries again the
// next time.
func makeBackups(ctx context.Context, db *goisam.DB, folder string, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		if name, err := db.Backup(folder, &goisam.BackupOptions{Keep: 30}); err != nil {
			log.Print("WARNING, backup: ", err)
		} else {
			log.Print("backup: ", name)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
