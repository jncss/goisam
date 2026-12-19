package pager

import (
	"errors"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var procMoveFileEx = kernel32.NewProc("MoveFileExW")

const (
	movefileWriteThrough = 0x8

	errorSharingViolation syscall.Errno = 32
)

// openFile obre un fitxer que ja existeix. Mentre un altre programa en canvia el
// nom (com publish) o el revisa (com un antivirus), Windows no el deixa obrir: com
// que sol ser un moment, es reintenta durant mig segon.
func openFile(path string) (*os.File, error) {
	for deadline := time.Now().Add(500 * time.Millisecond); ; time.Sleep(time.Millisecond) {
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if !errors.Is(err, errorSharingViolation) || time.Now().After(deadline) {
			return f, err
		}
	}
}

// publish dona a tmp el nom path, i falla si path ja existeix. A Windows no es pot
// fer amb un enllaç com a la resta: si algú obrís path de seguida, ja no es podria
// esborrar tmp, perquè és el mateix fitxer. En canvi, aquí es pot canviar un nom
// sense sobreescriure res.
func publish(tmp, path string) error {
	fail := func(err error) error { return &os.LinkError{Op: "rename", Old: tmp, New: path, Err: err} }
	from, err := syscall.UTF16PtrFromString(tmp)
	if err != nil {
		return fail(err)
	}
	to, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return fail(err)
	}
	ok, _, err := procMoveFileEx.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), movefileWriteThrough)
	if ok == 0 {
		return fail(err)
	}
	return nil
}
