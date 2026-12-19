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
	copies := flag.String("copies", "", "carpeta on fer una còpia de seguretat cada dia")
	flag.Parse()
	if err := run(*path, *addr, *copies); err != nil {
		log.Fatal(err)
	}
}

func run(path, addr, copies string) (err error) {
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
	if copies != "" {
		acabat := make(chan struct{})
		go func() {
			defer close(acabat)
			ferCopies(ctx, db, copies, 24*time.Hour)
		}()
		defer func() { <-acabat }() // abans de tancar la base de dades
	}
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

// ferCopies fa una còpia de seguretat ara i una cada cop que passa el temps donat,
// i en conserva 30. Si una falla, ho avisa i ho torna a provar el cop següent.
func ferCopies(ctx context.Context, db *goisam.DB, carpeta string, cada time.Duration) {
	rellotge := time.NewTicker(cada)
	defer rellotge.Stop()
	for {
		if nom, err := db.Backup(carpeta, 30); err != nil {
			log.Print("ATENCIÓ, còpia de seguretat: ", err)
		} else {
			log.Print("còpia de seguretat: ", nom)
		}
		select {
		case <-ctx.Done():
			return
		case <-rellotge.C:
		}
	}
}
