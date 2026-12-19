package fileid

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOf(t *testing.T) {
	// Deep enough to need Windows' long path form.
	dir := filepath.Join(t.TempDir(), strings.Repeat("d", 120), strings.Repeat("e", 120))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	a, b, c := filepath.Join(dir, "ä.png"), filepath.Join(dir, "b.png"), filepath.Join(dir, "c.png")
	for _, p := range []string{a, c} {
		if err := os.WriteFile(p, []byte("same"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !CanLink(a) {
		t.Skip("no hard links here")
	}
	if err := os.Link(a, b); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(a) // open elsewhere
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ia, err := Of(a)
	if err != nil {
		t.Fatal(err)
	}
	ib, _ := Of(b)
	ic, _ := Of(c)
	if ia.ID != ib.ID || ia.Links != 2 || ib.Links != 2 {
		t.Errorf("linked: %+v %+v", ia, ib)
	}
	if ic.ID == ia.ID || ic.Links != 1 {
		t.Errorf("a copy: %+v beside %+v", ic, ia)
	}
	if _, err := Of(filepath.Join(dir, "none")); !os.IsNotExist(err) {
		t.Errorf("missing: %v", err)
	}
}
