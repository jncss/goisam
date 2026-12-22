package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOldFiles reads everything that old versions wrote (see
// testdata/format.go): the database once converted, its backup and its dump
// must have the same data. If it fails, the change that broke it needs a new version of the format,
// and the old one must still be read.
func TestOldFiles(t *testing.T) {
	files, err := filepath.Glob("../../testdata/v*.goisam")
	must(t, err)
	if len(files) == 0 {
		t.Fatal("there are no files")
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			dir := t.TempDir()
			data, err := os.ReadFile(file)
			must(t, err)
			old := filepath.Join(dir, "old.db")
			must(t, os.WriteFile(old, data, 0o600))
			if code, _, errOut := exec("check", old); code == 0 || !strings.Contains(errOut, "goisam upgrade") {
				t.Fatal("an old format must be refused:", errOut)
			}
			db := filepath.Join(dir, "data.db")
			if code, _, errOut := exec("upgrade", old, db); code != 0 {
				t.Fatal(errOut)
			}
			if code, out, errOut := exec("check", db); code != 0 || !strings.HasSuffix(out, ", format 4\n") {
				t.Fatal(out, errOut)
			}
			want := dumpOf(t, db)

			recovered := filepath.Join(dir, "recovered.db")
			if code, _, errOut := exec("recover", old, recovered); code != 0 {
				t.Fatal(errOut)
			}
			if dumpOf(t, recovered) != want {
				t.Error("recover does not save the same data")
			}

			restored := filepath.Join(dir, "restored.db")
			if code, _, errOut := exec("restore", file+".gz", restored); code != 0 {
				t.Fatal(errOut)
			}
			if dumpOf(t, restored) != want {
				t.Error("the backup does not have the same data as the database")
			}

			// Through load, because dump could write more things some day.
			dump, err := os.ReadFile(strings.TrimSuffix(file, ".goisam") + ".json")
			must(t, err)
			loaded := filepath.Join(dir, "loaded.db")
			mustLoad(t, string(dump), loaded)
			if dumpOf(t, loaded) != want {
				t.Error("the dump does not have the same data as the database")
			}
		})
	}
}
