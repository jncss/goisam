package pager

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// TestLockedByAnotherProcess obre el fitxer des d'un altre procés i després el mata.
func TestLockedByAnotherProcess(t *testing.T) {
	const env = "GOISAM_LOCK_FILE"
	if path := os.Getenv(env); path != "" {
		if _, err := Open(path, nil); err != nil {
			t.Fatal(err)
		}
		os.Stdout.WriteString("obert\n")
		time.Sleep(time.Minute) // el maten abans
		return
	}
	switch runtime.GOOS {
	case "linux", "darwin", "windows", "freebsd", "netbsd", "openbsd", "dragonfly":
	default:
		t.Skip("sense bloqueig de fitxer a", runtime.GOOS)
	}

	path := filepath.Join(t.TempDir(), "p.db")
	p, err := Create(path, &Options{NoSync: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockedByAnotherProcess$")
	cmd.Env = append(os.Environ(), env+"="+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "obert\n" {
		t.Fatalf("l'altre procés diu %q (%v)", line, err)
	}
	if _, err := Open(path, nil); !errors.Is(err, ErrLocked) {
		t.Fatalf("esperava ErrLocked, rebut %v", err)
	}
	// El bloqueig no ha d'impedir copiar el fitxer.
	if b, err := os.ReadFile(path); err != nil || len(b) == 0 {
		t.Fatalf("no es pot llegir: %d bytes, %v", len(b), err)
	}

	cmd.Process.Kill()
	cmd.Wait()
	// El sistema pot trigar una mica a alliberar-lo.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		p, err := Open(path, nil)
		if err == nil {
			p.Close()
			return
		}
		if !errors.Is(err, ErrLocked) || time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}
