// Botiga és un programa d'exemple de goisam: una web per portar clients i factures.
//
//	go run ./examples/botiga -db botiga.db
//
// No té usuaris ni contrasenyes: per això només escolta a la mateixa màquina.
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
	path := flag.String("db", "botiga.db", "fitxer de dades")
	addr := flag.String("addr", "127.0.0.1:8080", "adreça on escolta")
	flag.Parse()
	if err := run(*path, *addr); err != nil {
		log.Fatal(err)
	}
}

func run(path, addr string) (err error) {
	db, err := goisam.Open(path, nil)
	if errors.Is(err, goisam.ErrLocked) {
		return fmt.Errorf("%s ja és obert: potser el programa ja està en marxa", path)
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	b, err := goisam.OpenAll[Botiga](db)
	if err != nil {
		return err
	}

	srv := &http.Server{Addr: addr, Handler: novaWeb(b), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	aturat := make(chan error, 1)
	go func() {
		<-ctx.Done()
		// S'esperen les peticions en curs abans de tancar la base de dades.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		aturat <- srv.Shutdown(ctx)
	}()
	log.Printf("obriu http://%s", addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return <-aturat
}
