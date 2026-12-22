// Package damage has the error that every layer returns when the file is
// damaged, so that goisam.ErrCorrupt matches all of them, wherever they come
// from.
package damage

import "errors"

// ErrCorrupt means that the file is damaged. It is goisam.ErrCorrupt.
var ErrCorrupt = errors.New("goisam: corrupt file")

// New returns the error of a layer, with its own message, which is also
// ErrCorrupt.
func New(msg string) error { return &layerError{msg} }

type layerError struct{ msg string }

func (e *layerError) Error() string        { return e.msg }
func (e *layerError) Is(target error) bool { return target == ErrCorrupt }
