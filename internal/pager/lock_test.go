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

// TestLockedByAnotherProcess opens the file from another process and then kills
// it.
func TestLockedByAnotherProcess(t *testing.T) {
	const env = "GOISAM_LOCK_FILE"
	if path := os.Getenv(env); path != "" {
		if _, err := Open(path, nil); err != nil {
			t.Fatal(err)
		}
		os.Stdout.WriteString("opened\n")
		time.Sleep(time.Minute) // it is killed before that
		return
	}
	switch runtime.GOOS {
	case "linux", "darwin", "windows", "freebsd", "netbsd", "openbsd", "dragonfly":
	default:
		t.Skip("no file locking on", runtime.GOOS)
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
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "opened\n" {
		t.Fatalf("the other process says %q (%v)", line, err)
	}
	if _, err := Open(path, nil); !errors.Is(err, ErrLocked) {
		t.Fatalf("expected ErrLocked, got %v", err)
	}
	// The lock must not prevent copying the file.
	if b, err := os.ReadFile(path); err != nil || len(b) == 0 {
		t.Fatalf("it cannot be read: %d bytes, %v", len(b), err)
	}

	cmd.Process.Kill()
	cmd.Wait()
	// The system may take a while to release it.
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
