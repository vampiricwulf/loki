package tasks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stevecastle/shrike/fileid"
	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
)

func sameFileOnDisk(t *testing.T, a, b string) bool {
	t.Helper()
	x, err := fileid.Of(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := fileid.Of(b)
	if err != nil {
		t.Fatal(err)
	}
	return x.ID == y.ID
}

func needLinks(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if !fileid.CanLink(write(t, filepath.Join(dir, "probe.txt"), []byte("x"))) {
		t.Skip("no hard links here")
	}
	return dir
}

func TestIngestLinksANewCopyWhenAsked(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	a := write(t, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	big := write(t, filepath.Join(dir, "big.mp4"), fileBytes(2, media.ContentHeadBytes+4096))
	ingest(t, db, dir, "--link")
	b := write(t, filepath.Join(dir, "b.png"), fileBytes(1, 5000))
	big2 := write(t, filepath.Join(dir, "big2.mp4"), fileBytes(2, media.ContentHeadBytes+4096))
	// Starts as big does and ends otherwise.
	tail := fileBytes(2, media.ContentHeadBytes+4096)
	tail[len(tail)-1]++
	big3 := write(t, filepath.Join(dir, "big3.mp4"), tail)
	// An older copy: the file keeps the oldest date, as with the link job.
	old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(big2, old, old); err != nil {
		t.Fatal(err)
	}

	if _, err := ingestWith(t, db, dir); err != nil || sameFileOnDisk(t, a, b) {
		t.Fatalf("linked without being asked (%v)", err)
	}
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM media WHERE path IN (?, ?, ?)`, b, big2, big3); err != nil {
		t.Fatal(err)
	}
	write(t, b, fileBytes(1, 5000))

	log, _ := ingest(t, db, dir, "--link")
	if !sameFileOnDisk(t, a, b) || !sameFileOnDisk(t, big, big2) || sameFileOnDisk(t, big, big3) {
		t.Fatalf("a=b %v, big=big2 %v, big=big3 %v\n%s", sameFileOnDisk(t, a, b), sameFileOnDisk(t, big, big2), sameFileOnDisk(t, big, big3), log)
	}
	if !strings.Contains(log, "Linked 2 file(s)") {
		t.Errorf("the log doesn't say so:\n%s", log)
	}
	if st, _ := os.Stat(big); !st.ModTime().Equal(old) {
		t.Errorf("the linked file's date is %v, want the older copy's %v", st.ModTime(), old)
	}
	if data, err := os.ReadFile(b); err != nil || len(data) != 5000 {
		t.Errorf("b reads %d bytes (%v)", len(data), err)
	}
	// The library knows how the files look now: nothing is read next time.
	heads, _ := countReads(t)
	log, out := ingest(t, db, dir, "--link")
	if heads.Load() != 0 || len(out) != 0 {
		t.Errorf("%d read(s) and output %v on the next run\n%s", heads.Load(), out, log)
	}
	for _, p := range []string{a, b, big, big2} {
		if e := entryOf(t, db, p); e.seenFileID == "" || e.content == 0 {
			t.Errorf("%s is recorded as %+v", filepath.Base(p), e)
		}
	}
}

// A copy is only linked to a file that is still what the library saw.
func TestIngestDoesNotLinkToAFileThatChanged(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	a := write(t, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	ingest(t, db, dir)
	// Other bytes, and the library isn't told: only this folder is ingested.
	write(t, a, fileBytes(7, 5000))
	sub := filepath.Join(dir, "sub")
	b := write(t, filepath.Join(sub, "b.png"), fileBytes(1, 5000))
	ingest(t, db, sub, "--link")
	if sameFileOnDisk(t, a, b) {
		t.Error("linked to a file with other bytes")
	}
}

func TestHashStepLinksCopiesWhenAsked(t *testing.T) {
	dir := needLinks(t)
	db := mediatest.NewLibrary(t, true)
	a := libraryFile(t, db, filepath.Join(dir, "a.png"), fileBytes(1, 5000))
	b := libraryFile(t, db, filepath.Join(dir, "b.png"), fileBytes(1, 5000))
	c := libraryFile(t, db, filepath.Join(dir, "c.png"), fileBytes(2, 5000))
	log := runOps(t, db, "hash", []string{"--hash-link", "--workers=1"}, a, b, c)
	if !sameFileOnDisk(t, a, b) || sameFileOnDisk(t, a, c) {
		t.Errorf("a=b %v, a=c %v\n%s", sameFileOnDisk(t, a, b), sameFileOnDisk(t, a, c), log)
	}
	if !strings.Contains(log, "Linked 1 file(s)") {
		t.Errorf("the log doesn't say so:\n%s", log)
	}
}

// Copies that were hashed before content numbers get their number while the
// first of them is looked at, and are linked all the same.
func TestHashStepLinksCopiesThatWereHashedBefore(t *testing.T) {
	for name, size := range map[string]int{"small": 5000, "large": media.ContentHeadBytes + 4096} {
		t.Run(name, func(t *testing.T) {
			dir := needLinks(t)
			db := mediatest.NewLibrary(t, true)
			var copies []string
			for _, n := range []string{"a.mp4", "b.mp4", "c.mp4", "d.mp4"} {
				copies = append(copies, hashedBefore(t, db, filepath.Join(dir, n), fileBytes(1, size)))
			}
			log := runOps(t, db, "hash", []string{"--hash-link", "--workers=2"}, copies...)
			for _, p := range copies[1:] {
				if !sameFileOnDisk(t, copies[0], p) {
					t.Errorf("%s is not linked to %s", filepath.Base(p), filepath.Base(copies[0]))
				}
			}
			if !strings.Contains(log, "Linked 3 file(s)") {
				t.Errorf("the log doesn't say three were linked:\n%s", log)
			}
		})
	}
}
