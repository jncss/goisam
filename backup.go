package goisam

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// backupTime és la data que porta el nom d'una còpia. És en UTC perquè l'ordre
// alfabètic sigui el del temps, també quan canvia l'hora.
const backupTime = "20060102-150405Z"

// oldTmp és quan fa que no s'ha tocat un fitxer temporal per donar-lo per abandonat.
const oldTmp = 24 * time.Hour

// Backup fa una còpia de seguretat a la carpeta dir, que ha d'existir, i retorna el
// camí del fitxer nou. Es diu com la base de dades, amb la data i l'hora en UTC:
// de dades.db, dades-20261231-235959Z.db. Com CopyTo, no atura les escriptures.
//
// Abans de donar-la per bona, la comprova sencera com Check. Si no és correcta
// retorna ErrCorrupt i no la conserva: segurament el que està malmès és l'original.
//
// Amb keep > 0, quan la còpia nova ja és feta esborra les més antigues d'aquesta
// base de dades fins que en queden keep, comptant la nova. Només toca fitxers amb un
// nom com aquests; si dues bases de dades es diuen igual, cal una carpeta per a
// cadascuna. Si falla la neteja, retorna l'error i també el camí: la còpia hi és.
func (db *DB) Backup(dir string, keep int) (string, error) {
	// Sense crear la carpeta: si és en un disc que no està muntat, les còpies
	// anirien a parar al d'aquí sense que ningú se n'adonés.
	if fi, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("goisam: carpeta de còpies: %w", err)
	} else if !fi.IsDir() {
		return "", fmt.Errorf("goisam: %s no és una carpeta", dir)
	}
	ext := filepath.Ext(db.path)
	prefix := strings.TrimSuffix(filepath.Base(db.path), ext) + "-"

	var path string
	at := time.Now().UTC()
	for try := 0; ; try++ {
		path = filepath.Join(dir, prefix+at.Format(backupTime)+ext)
		err := db.copyTo(path, checkBackup)
		if err == nil {
			break
		}
		if try == 10 || !errors.Is(err, os.ErrExist) {
			return "", err
		}
		at = at.Add(time.Second) // n'hi ha una altra d'aquest mateix segon
	}
	if err := cleanBackups(dir, prefix, ext, filepath.Base(path), keep); err != nil {
		return path, fmt.Errorf("goisam: la còpia s'ha fet, però no s'han pogut esborrar les antigues: %w", err)
	}
	return path, nil
}

func checkBackup(path string) error {
	c, err := Open(path, &Options{MustExist: true})
	if err != nil {
		return err
	}
	err = c.Check()
	if e := c.Close(); err == nil {
		err = e
	}
	if err != nil {
		return fmt.Errorf("goisam: la còpia no és correcta, i no es conserva: %w", err)
	}
	return nil
}

// cleanBackups deixa les keep còpies més noves, comptant newest, que no s'esborra
// mai encara que el rellotge hagi anat enrere. També treu els fitxers temporals que
// hagi deixat un procés mort a mitja còpia.
func cleanBackups(dir, prefix, ext, newest string, keep int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var old []string
	var errs []error
	remove := func(name string) {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	for _, e := range entries {
		name, isTmp := strings.CutSuffix(e.Name(), ".tmp")
		date, ok := strings.CutPrefix(name, prefix)
		if ok {
			date, ok = strings.CutSuffix(date, ext)
		}
		if !ok || !e.Type().IsRegular() || name == newest {
			continue
		}
		if _, err := time.Parse(backupTime, date); err != nil || len(date) != len(backupTime) {
			continue
		}
		if !isTmp {
			old = append(old, name)
		} else if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > oldTmp {
			remove(e.Name())
		}
	}
	if keep > 0 {
		slices.Sort(old)
		for _, name := range old[:max(0, len(old)-(keep-1))] {
			remove(name)
		}
	}
	return errors.Join(errs...)
}
