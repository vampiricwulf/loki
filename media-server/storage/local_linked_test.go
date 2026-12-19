package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, errors.New("cut off") }

// Two library files can be names of one file on disk. Replacing one must not
// change the other.
func TestLocalUploadLeavesOtherNamesAlone(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.png"), filepath.Join(dir, "b.png")
	if err := os.WriteFile(a, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(a, b); err != nil {
		t.Skip("no hard links here:", err)
	}
	l := NewLocalBackend(dir, "t")
	is := func(p, want string) {
		t.Helper()
		if got, _ := os.ReadFile(p); string(got) != want {
			t.Errorf("%s = %q, want %q", filepath.Base(p), got, want)
		}
	}
	if err := l.Upload(context.Background(), a, io.MultiReader(strings.NewReader("ne"), failing{}), ""); err == nil {
		t.Error("a failed upload went through")
	}
	is(a, "old")
	is(b, "old")
	if err := l.Upload(context.Background(), a, strings.NewReader("new"), ""); err != nil {
		t.Fatal(err)
	}
	is(a, "new")
	is(b, "old")
	if left, _ := os.ReadDir(dir); len(left) != 2 {
		t.Errorf("%d files left, want 2", len(left))
	}
}
