package goisam

import (
	"context"

	"github.com/jncss/goisam/internal/pager"
)

// Upgrade converts a file of the previous version of the format, which Open
// refuses with ErrVersion, into a new file to with the current one. Like Open,
// it does not modify from; to must not exist (os.ErrExist). The new file is
// checked whole before it gets its name, and it is compacted, like CopyTo does.
// A file that already has the current version is only copied.
//
// The data does not change: only the way it is kept. Restore and goisam recover
// also accept files of the previous version, and make them new.
func Upgrade(from, to string) error { return UpgradeContext(context.Background(), from, to) }

// UpgradeContext is Upgrade, but it stops with ctx.Err() when ctx ends, and then
// it leaves no file.
func UpgradeContext(ctx context.Context, from, to string) error {
	p, err := pager.Open(from, &pager.Options{ReadOnly: true, ReadOld: true, CachePages: -1})
	if err != nil {
		return err
	}
	db := &DB{p: p, path: from, readOnly: true}
	defer db.Close()
	return db.copyTo(ctx, to, func(tmp string) error { return checkCopy(ctx, tmp) })
}
