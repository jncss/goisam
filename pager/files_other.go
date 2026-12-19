//go:build !windows

package pager

import "os"

// openFile obre un fitxer que ja existeix.
func openFile(path string) (*os.File, error) { return os.OpenFile(path, os.O_RDWR, 0) }

// publish dona a tmp el nom path, i falla si path ja existeix. Un enllaç, a
// diferència d'un canvi de nom, no sobreescriu mai res.
func publish(tmp, path string) error {
	if err := os.Link(tmp, path); err != nil {
		return err
	}
	os.Remove(tmp)
	return nil
}
