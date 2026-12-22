package damage

import (
	"errors"
	"fmt"
	"testing"
)

func TestNew(t *testing.T) {
	tree := New("goisam: corrupt tree")
	err := fmt.Errorf("page 7: %w", tree)
	if !errors.Is(err, ErrCorrupt) || !errors.Is(err, tree) {
		t.Fatal(err)
	}
	if errors.Is(err, New("goisam: corrupt tree")) {
		t.Fatal("each one is a different error")
	}
	if errors.Is(ErrCorrupt, tree) {
		t.Fatal("ErrCorrupt is not that of a layer")
	}
}
