//go:build !windows

package pager

import "os"

// openFile opens a file that already exists, with os.O_RDWR or os.O_RDONLY.
func openFile(path string, flag int) (*os.File, error) { return os.OpenFile(path, flag, 0) }

// publish gives tmp the name path, and fails if path already exists. A link,
// unlike a rename, never overwrites anything.
func publish(tmp, path string) error {
	if err := os.Link(tmp, path); err != nil {
		return err
	}
	os.Remove(tmp)
	return nil
}
