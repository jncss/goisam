package goisam

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/jncss/goisam/pager"
	"github.com/jncss/goisam/table"
)

// CopyTo copia la base de dades a un fitxer nou, compacte: sense l'espai lliure
// que s'hagi acumulat i amb les pàgines plenes. Serveix per fer còpies de
// seguretat amb la base de dades en ús, i per recuperar espai.
//
// Copia l'estat de quan es crida i no bloqueja les escriptures; mentre dura
// compta com un View. path no ha d'existir (os.ErrExist). Les dades s'escriuen
// primer a path + ".tmp", i path només apareix quan la còpia és completa i al
// disc.
func (db *DB) CopyTo(path string) error { return db.copyTo(path, nil) }

// copyTo és CopyTo. Si check no és nil, la crida amb el fitxer temporal acabat, i la
// còpia només es conserva si no retorna cap error.
func (db *DB) copyTo(path string, check func(tmp string) error) (err error) {
	absent := func() error {
		_, err := os.Lstat(path)
		if err == nil {
			return &fs.PathError{Op: "copy", Path: path, Err: os.ErrExist}
		}
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := absent(); err != nil {
		return err
	}
	tx, err := table.BeginRead(db.p)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	mode, err := db.p.FileMode()
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	p, err := pager.Create(tmp, &pager.Options{PageSize: db.p.PageSize(), FileMode: mode | 0o600})
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("goisam: hi ha una altra còpia en marxa, o en va quedar una a mitges: %w", err)
	}
	if err != nil {
		return err
	}
	// Una altra còpia podia tenir tmp fins ara mateix i haver creat path. Mentre tmp
	// sigui nostre, ja no en pot acabar cap més.
	if err = absent(); err == nil {
		err = table.Copy(tx, p)
	}
	if e := p.Close(); err == nil {
		err = e
	}
	if err == nil && check != nil {
		err = check(tmp)
	}
	if err == nil {
		err = os.Chmod(tmp, mode) // al final: poden ser de només lectura
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return wrap(err)
	}
	pager.SyncDir(path)
	return nil
}
