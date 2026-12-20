package tasks

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/stevecastle/shrike/fileid"
	"github.com/stevecastle/shrike/media"
)

// Identifying a file gives its entry a content number, see media/content.go.
//
// Reading and deciding are apart, because the files are read by several
// workers and two of them must not both decide that a content is new:
//
//	seeFile  stats the file
//	prepare  reads what the decision will need (any worker, writes nothing)
//	settle   decides and writes (one caller at a time: the committer)
//
// settle looks everything up again, so what prepare found is a hint about
// what to read and never the answer.

// seenFile is a file as it was found on disk.
type seenFile struct {
	path    string
	size    int64
	mtimeMs int64
	fileID  string // "volume:file" in hex; empty where the drive has no stable ids
	head    string // SHA-256 of the first media.ContentHeadBytes, once read
	whole   string // SHA-256 of all of it, once read
	// secondName is set when the file turned out to be another name of a
	// file whose content was new in this very call (contentFor).
	secondName bool
}

type identifyOutcome int

const (
	identUnchanged identifyOutcome = iota // as it was last seen
	identLinked                           // another name of a file that has a number
	identFresh                            // a content no other entry has
	identCopy                             // a content another entry has
	identChanged                          // other bytes than its results were made from; those are cleared
	identStale                            // other bytes than its results were made from; left as it is
)

// stalePolicy says what happens to an entry whose file has other bytes than
// the library recorded for it: its tags, faces and fingerprint describe the
// old bytes. Unless redo is set it is left exactly as it is, so that the
// evidence (the old hash, or the old stamp) is still there for a later run.
type stalePolicy struct{ redo bool }

type identifier struct {
	db *sql.DB

	mu     sync.Mutex
	wholes map[int64]wholeRead // whole-file hashes read for contents that had none
	// older counts, by outcome, the entries from before content numbers
	// that were numbered because a file like them was (contentFor).
	older map[identifyOutcome]int64
	// keepCopies has those of them that turned out to be copies kept in
	// copies, for a caller that links copies (takeCopies).
	keepCopies bool
	copies     []*seenFile
	// compared has the whole-file hashes of the files others were held
	// against, by wholeKey: each is read once in a run.
	compared map[string]*comparedRead
}

// comparedRead is the whole-file hash of a file others are held against. ok
// is false when it could not be read.
type comparedRead struct {
	once  sync.Once
	whole string
	ok    bool
}

// wholeRead is a whole-file hash and the file it was read from.
type wholeRead struct{ path, whole string }

// takeCopies hands over the entries from before content numbers that were
// found to be copies since the last call.
func (id *identifier) takeCopies() []*seenFile {
	id.mu.Lock()
	defer id.mu.Unlock()
	out := id.copies
	id.copies = nil
	return out
}

// olderGiven is how many such entries had the outcome o.
func (id *identifier) olderGiven(o identifyOutcome) int64 {
	id.mu.Lock()
	defer id.mu.Unlock()
	return id.older[o]
}

// newIdentifier is nil for a library without content numbers.
func newIdentifier(db *sql.DB) *identifier {
	if !media.HasContentColumns(db) {
		return nil
	}
	return &identifier{db: db, wholes: map[int64]wholeRead{}, compared: map[string]*comparedRead{}, older: map[identifyOutcome]int64{}}
}

// identifiable tells whether a path is a file this can look at.
func identifiable(path string) bool { return !strings.Contains(path, "://") }

func seeFile(path string) (*seenFile, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", path)
	}
	f := &seenFile{path: path, size: st.Size(), mtimeMs: st.ModTime().UnixMilli()}
	// A file id is only kept where it stays with the file: FAT and network
	// drives make them up.
	if fileid.CanLink(path) {
		if info, err := fileid.Of(path); err == nil {
			f.fileID = fileIDString(info.ID)
		}
	}
	return f, nil
}

func fileIDString(id fileid.ID) string { return fmt.Sprintf("%x:%x", id.Volume, id.File) }

// Variables, so that a test can count the reads.
var (
	readHead = func(path string) (string, error) {
		file, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer file.Close()
		return hashFirstNBytes(file, media.ContentHeadBytes)
	}
	readWhole = func(ctx context.Context, path string) (string, error) {
		file, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer file.Close()
		sum := sha256.New()
		buf := make([]byte, 1<<20)
		for {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			n, err := file.Read(buf)
			sum.Write(buf[:n])
			if errors.Is(err, io.EOF) {
				return hex.EncodeToString(sum.Sum(nil)), nil
			}
			if err != nil {
				return "", err
			}
		}
	}
)

type entryRow struct {
	found      bool
	content    int64 // 0: none
	seenSize   int64
	seenMtime  int64
	hash       string
	size       int64
	head       string // of its content
	whole      string
	contentLen int64
}

func (id *identifier) entry(path string) (entryRow, error) {
	var e entryRow
	err := id.db.QueryRow(`SELECT COALESCE(m.content_id, 0), COALESCE(m.seen_size, -1), COALESCE(m.seen_mtime, -1),
		COALESCE(m.hash, ''), COALESCE(m.size, 0), COALESCE(c.head, ''), COALESCE(c.whole, ''), COALESCE(c.size, 0)
		FROM media m LEFT JOIN content c ON c.id = m.content_id WHERE m.path = ?`, path).
		Scan(&e.content, &e.seenSize, &e.seenMtime, &e.hash, &e.size, &e.head, &e.whole, &e.contentLen)
	if errors.Is(err, sql.ErrNoRows) {
		return e, nil
	}
	e.found = err == nil
	return e, err
}

func (e entryRow) asSeen(f *seenFile) bool {
	return e.content != 0 && e.seenSize == f.size && e.seenMtime == f.mtimeMs
}

// sameFile finds an identified entry that is another name of this file, or
// was its name before it was renamed: the drive gives both the same id. An
// id can be used again once a file is deleted, so it only counts together
// with the size and the date, and not while the other path holds another file.
func (id *identifier) sameFile(f *seenFile) (content int64, found bool, err error) {
	if f.fileID == "" {
		return 0, false, nil
	}
	rows, err := id.db.Query(`SELECT path, content_id FROM media
		WHERE seen_file = ? AND seen_file IS NOT NULL AND seen_size = ? AND seen_mtime = ? AND content_id IS NOT NULL AND path <> ?`,
		f.fileID, f.size, f.mtimeMs, f.path)
	if err != nil {
		return 0, false, err
	}
	type other struct {
		path    string
		content int64
	}
	var others []other
	for rows.Next() {
		var o other
		if err := rows.Scan(&o.path, &o.content); err != nil {
			rows.Close()
			return 0, false, err
		}
		others = append(others, o)
	}
	if err := rows.Close(); err != nil {
		return 0, false, err
	}
	for _, o := range others {
		if info, err := fileid.Of(o.path); err == nil {
			if fileIDString(info.ID) == f.fileID {
				return o.content, true, nil
			}
			continue
		}
		if media.PathGone(o.path) {
			return o.content, true, nil
		}
	}
	return 0, false, nil
}

// prepare reads what settle will need. With force every file is read, which
// finds the one that was changed and given its old date back.
func (id *identifier) prepare(ctx context.Context, f *seenFile, force bool) error {
	e, err := id.entry(f.path)
	if err != nil {
		return err
	}
	if !force {
		if e.asSeen(f) {
			return nil
		}
		if e.content == 0 {
			if _, found, err := id.sameFile(f); err != nil || found {
				return err
			}
		}
	}
	head, err := readHead(f.path)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}
	f.head = head
	if f.size <= media.ContentHeadBytes {
		return nil
	}
	// A large file is read through only when another starts the same way.
	others, err := id.contents(f.size, f.head)
	if err != nil || len(others) == 0 {
		return err
	}
	if len(others) == 1 && others[0].id == e.content && others[0].whole == "" {
		// Only its own content starts so, and that was never read to the
		// end: settle holds the file against the content's other files.
		_, _, err := id.heldAgainstOthers(ctx, f, e.content)
		return err
	}
	if f.whole, err = readWhole(ctx, f.path); err != nil {
		return fmt.Errorf("read: %w", err)
	}
	for _, c := range others {
		if c.whole == "" {
			if _, _, err := id.wholeOf(ctx, c.id, f.path); err != nil {
				return err
			}
		}
	}
	return nil
}

type contentRow struct {
	id    int64
	whole string
}

func (id *identifier) contents(size int64, head string) ([]contentRow, error) {
	rows, err := id.db.Query(`SELECT id, whole FROM content WHERE size = ? AND head = ? ORDER BY id`, size, head)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []contentRow
	for rows.Next() {
		var c contentRow
		if err := rows.Scan(&c.id, &c.whole); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// wholeOf reads a file of a content that has no whole-file hash yet, and
// remembers the answer for settle to store. ok is false when none of its
// files can be read just now. A file counts only while it is as it was last
// seen: otherwise its bytes may no longer be that content's.
func (id *identifier) wholeOf(ctx context.Context, content int64, not string) (whole string, ok bool, err error) {
	id.mu.Lock()
	defer id.mu.Unlock()
	if w, ok := id.wholes[content]; ok {
		return w.whole, true, nil
	}
	rows, err := id.db.Query(`SELECT path, seen_size, seen_mtime FROM media WHERE content_id = ? AND content_id IS NOT NULL AND path <> ?`, content, not)
	if err != nil {
		return "", false, err
	}
	type file struct {
		path        string
		size, mtime int64
	}
	var files []file
	for rows.Next() {
		var f file
		if err := rows.Scan(&f.path, &f.size, &f.mtime); err != nil {
			rows.Close()
			return "", false, err
		}
		files = append(files, f)
	}
	if err := rows.Close(); err != nil {
		return "", false, err
	}
	for _, f := range files {
		st, err := os.Stat(f.path)
		if err != nil || st.Size() != f.size || st.ModTime().UnixMilli() != f.mtime {
			continue
		}
		w, err := readWhole(ctx, f.path)
		if err != nil {
			if ctx.Err() != nil {
				return "", false, ctx.Err()
			}
			continue
		}
		id.wholes[content] = wholeRead{f.path, w}
		return w, true, nil
	}
	return "", false, nil
}

// settle gives the entry of f its content number and records how the file
// looked. It is not safe to call from two goroutines at once.
func (id *identifier) settle(ctx context.Context, f *seenFile, force bool, policy stalePolicy) (identifyOutcome, error) {
	return id.settleOne(ctx, f, force, policy, true)
}

// settleOne is settle. older is whether the entries from before content
// numbers that look like copies of f get their number first (contentFor);
// those are settled without it, or each would send for the other.
func (id *identifier) settleOne(ctx context.Context, f *seenFile, force bool, policy stalePolicy, older bool) (identifyOutcome, error) {
	e, err := id.entry(f.path)
	if err != nil {
		return 0, err
	}
	if !e.found {
		return 0, fmt.Errorf("%s is not in the library", f.path)
	}
	if !force {
		if e.asSeen(f) {
			return identUnchanged, nil
		}
		if e.content == 0 {
			if content, found, err := id.sameFile(f); err != nil {
				return 0, err
			} else if found {
				var head string
				if err := id.db.QueryRow(`SELECT head FROM content WHERE id = ?`, content).Scan(&head); err != nil {
					return 0, err
				}
				// The stored hash may be of other bytes, as below.
				if e.hash == "" || e.hash == head || policy.redo {
					if e.hash != "" && e.hash != head {
						if err := clearDerived(id.db, f.path); err != nil {
							return 0, err
						}
					}
					f.head = head
					return identLinked, id.record(f, content, e)
				}
			}
		}
	}
	if f.head == "" {
		if f.head, err = readHead(f.path); err != nil {
			return 0, fmt.Errorf("read: %w", err)
		}
	}

	outcome := identFresh
	switch {
	case e.content != 0 && e.contentLen == f.size && e.head == f.head:
		// Its own content, as far as that was ever read.
		same, content := true, e.content
		switch {
		case f.size <= media.ContentHeadBytes:
		case e.whole != "":
			if err := id.readWholeOf(ctx, f); err != nil {
				return 0, err
			}
			same = f.whole == e.whole
		default:
			// The content was never read to the end: its other files are
			// all there is of how it ends.
			var compared bool
			if same, compared, err = id.heldAgainstOthers(ctx, f, e.content); err != nil {
				return 0, err
			}
			if same && compared {
				if err := id.setWhole(e.content, f.size, e.head, f.whole); err != nil {
					return 0, err
				}
				// Another content may have had that hash: the two are one now.
				if err := id.db.QueryRow(`SELECT content_id FROM media WHERE path = ?`, f.path).Scan(&content); err != nil {
					return 0, err
				}
			}
		}
		if same {
			return identUnchanged, id.record(f, content, e)
		}
		fallthrough
	case e.content != 0, e.hash != "" && (e.hash != f.head || (e.size > 0 && e.size != f.size)):
		if !policy.redo {
			return identStale, nil
		}
		if err := clearDerived(id.db, f.path); err != nil {
			return 0, err
		}
		outcome = identChanged
	}

	content, isNew, err := id.contentFor(ctx, f, older)
	if err != nil {
		return 0, err
	}
	if !isNew && outcome == identFresh {
		outcome = identCopy
		if f.secondName {
			outcome = identLinked
		}
	}
	return outcome, id.record(f, content, e)
}

func (id *identifier) readWholeOf(ctx context.Context, f *seenFile) (err error) {
	if f.whole == "" {
		if f.whole, err = readWhole(ctx, f.path); err != nil {
			return fmt.Errorf("read: %w", err)
		}
	}
	return nil
}

// record writes the content number, how the file looked, and the hash and
// size the Hash step has always stored.
func (id *identifier) record(f *seenFile, content int64, was entryRow) error {
	var fileID any
	if f.fileID != "" {
		fileID = f.fileID
	}
	if _, err := id.db.Exec(`UPDATE media SET content_id = ?, seen_size = ?, seen_mtime = ?, seen_file = ?, hash = ?, size = ? WHERE path = ?`,
		content, f.size, f.mtimeMs, fileID, f.head, f.size, f.path); err != nil {
		return err
	}
	if was.hash == "" {
		notifyProgress(ProgressHash, 1)
	}
	if was.size <= 0 {
		notifyProgress(ProgressSize, 1)
	}
	return nil
}

// contentFor finds the content with the bytes of f, or makes it.
func (id *identifier) contentFor(ctx context.Context, f *seenFile, older bool) (content int64, isNew bool, err error) {
	if older {
		// An entry from before content numbers whose stored hash and size are
		// this file's is probably a copy: it gets its number first, so that
		// the two are known as copies now and not after some later run.
		paths, err := id.unnumbered(f)
		if err != nil {
			return 0, false, err
		}
		// For the log: of the names of one file, one is the file and the
		// others are its names, whichever came first here.
		nameIsNew := false
		for _, path := range paths {
			o, err := seeFile(path)
			if err != nil {
				continue
			}
			name := o.fileID != "" && o.fileID == f.fileID && o.size == f.size
			if name {
				// Another name of this very file: it is read already.
				o.head, o.whole = f.head, f.whole
			} else if err := id.prepare(ctx, o, false); err != nil {
				if ctx.Err() != nil {
					return 0, false, ctx.Err()
				}
				continue
			}
			outcome, err := id.settleOne(ctx, o, false, stalePolicy{}, false)
			if err != nil {
				return 0, false, err
			}
			if name && outcome == identFresh {
				nameIsNew = true
			} else if name && outcome == identCopy {
				outcome = identLinked
			}
			id.mu.Lock()
			id.older[outcome]++
			if id.keepCopies && outcome == identCopy {
				id.copies = append(id.copies, o)
			}
			id.mu.Unlock()
		}
		// One of them may be another name of this file, which then is known
		// without reading it to the end.
		if len(paths) > 0 {
			if same, found, err := id.sameFile(f); err != nil {
				return 0, false, err
			} else if found {
				var head string
				if err := id.db.QueryRow(`SELECT head FROM content WHERE id = ?`, same).Scan(&head); err != nil {
					return 0, false, err
				}
				if head == f.head {
					f.secondName = nameIsNew
					return same, false, nil
				}
			}
		}
	}

	others, err := id.contents(f.size, f.head)
	if err != nil {
		return 0, false, err
	}
	if f.size <= media.ContentHeadBytes {
		// The head is the whole file.
		if len(others) > 0 {
			return others[0].id, false, nil
		}
		content, err = id.insert(f.size, f.head, "")
		return content, true, err
	}
	if len(others) == 0 {
		content, err = id.insert(f.size, f.head, "")
		return content, true, err
	}
	if err := id.readWholeOf(ctx, f); err != nil {
		return 0, false, err
	}
	var unread []int64
	for _, c := range others {
		if c.whole != "" {
			continue
		}
		whole, ok, err := id.wholeOf(ctx, c.id, f.path)
		if err != nil {
			return 0, false, err
		}
		if !ok {
			unread = append(unread, c.id)
			continue
		}
		if err := id.setWhole(c.id, f.size, f.head, whole); err != nil {
			return 0, false, err
		}
	}
	err = id.db.QueryRow(`SELECT id FROM content WHERE size = ? AND head = ? AND whole = ?`, f.size, f.head, f.whole).Scan(&content)
	if !errors.Is(err, sql.ErrNoRows) {
		return content, false, err
	}
	// None of a content's files can be read. A file that was moved keeps its
	// date, so a missing entry with this file's date is taken to be this
	// file; anything else stays apart.
	for _, c := range unread {
		if moved, err := id.goneWithDate(c, f); err != nil {
			return 0, false, err
		} else if moved {
			return c, false, nil
		}
	}
	content, err = id.insert(f.size, f.head, f.whole)
	return content, true, err
}

func (id *identifier) unnumbered(f *seenFile) ([]string, error) {
	rows, err := id.db.Query(`SELECT path FROM media WHERE content_id IS NULL AND hash IS NOT NULL AND hash = ? AND size = ? AND path <> ?`,
		f.head, f.size, f.path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		if identifiable(p) {
			paths = append(paths, p)
		}
	}
	return paths, rows.Err()
}

func (id *identifier) insert(size int64, head, whole string) (int64, error) {
	res, err := id.db.Exec(`INSERT INTO content (size, head, whole) VALUES (?, ?, ?)`, size, head, whole)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// setWhole stores a content's whole-file hash. If that turns out to be
// another content's, the two were one all along (they were told apart while
// one of them couldn't be read) and become one.
func (id *identifier) setWhole(content, size int64, head, whole string) error {
	var same int64
	err := id.db.QueryRow(`SELECT id FROM content WHERE size = ? AND head = ? AND whole = ? AND id <> ?`, size, head, whole, content).Scan(&same)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = id.db.Exec(`UPDATE content SET whole = ? WHERE id = ?`, whole, content)
		return err
	}
	if err != nil {
		return err
	}
	if _, err := id.db.Exec(`UPDATE media SET content_id = ? WHERE content_id = ?`, same, content); err != nil {
		return err
	}
	_, err = id.db.Exec(`DELETE FROM content WHERE id = ?`, content)
	return err
}

func (id *identifier) goneWithDate(content int64, f *seenFile) (bool, error) {
	rows, err := id.db.Query(`SELECT path FROM media WHERE content_id = ? AND content_id IS NOT NULL AND seen_mtime = ? AND path <> ?`, content, f.mtimeMs, f.path)
	if err != nil {
		return false, err
	}
	var paths []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			rows.Close()
			return false, err
		}
		paths = append(paths, p)
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	for _, p := range paths {
		if media.PathGone(p) {
			return true, nil
		}
	}
	return false, nil
}

// moveGoneEntry is for a file Ingest has just added and identified. If
// another entry holds the same content and its file is gone, the file was
// moved or renamed: that entry takes the new path, with everything on it, and
// the row Ingest made is dropped. A row that already holds something of its
// own is never dropped.
func (id *identifier) moveGoneEntry(ctx context.Context, f *seenFile) (bool, error) {
	e, err := id.entry(f.path)
	if err != nil || e.content == 0 {
		return false, err
	}
	rows, err := id.db.Query(`SELECT path, COALESCE(seen_mtime, -1), COALESCE(seen_file, '') FROM media
		WHERE content_id = ? AND content_id IS NOT NULL AND path <> ? ORDER BY path`, e.content, f.path)
	if err != nil {
		return false, err
	}
	type other struct {
		path   string
		mtime  int64
		fileID string
	}
	var others []other
	for rows.Next() {
		var o other
		if err := rows.Scan(&o.path, &o.mtime, &o.fileID); err != nil {
			rows.Close()
			return false, err
		}
		others = append(others, o)
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	// Of several missing ones, the one the drive says is this file, then one
	// with its date.
	from, best := "", -1
	for _, o := range others {
		rank := 0
		switch {
		case f.fileID != "" && o.fileID == f.fileID:
			rank = 2
		case o.mtime == f.mtimeMs:
			rank = 1
		}
		if rank > best && media.PathGone(o.path) {
			from, best = o.path, rank
		}
	}
	if from == "" {
		return false, nil
	}
	if bare, err := media.IsBareEntry(id.db, f.path); err != nil || !bare {
		return false, err
	}
	// MovePath refuses a path that is taken.
	if _, err := id.db.Exec(`DELETE FROM media WHERE path = ?`, f.path); err != nil {
		return false, err
	}
	res, err := media.MovePath(ctx, id.db, from, f.path, media.MoveOptions{})
	if err != nil || res.Items == 0 {
		if _, perr := id.db.Exec(MediaUpsertSQL, f.path, f.size, f.mtimeMs); perr != nil {
			return false, errors.Join(err, perr)
		}
		f.head = e.head
		return false, errors.Join(err, id.record(f, e.content, entryRow{hash: e.head, size: f.size}))
	}
	IndexRenamePath(id.db, from, f.path)
	FaceIndexRenamePath(from, f.path)
	var fileID any
	if f.fileID != "" {
		fileID = f.fileID
	}
	_, err = id.db.Exec(`UPDATE media SET seen_size = ?, seen_mtime = ?, seen_file = ? WHERE path = ?`, f.size, f.mtimeMs, fileID, f.path)
	return true, err
}

// otherFile is a file of a content that others are held against.
type otherFile struct{ path, key string }

// otherFiles lists the files of a content other than the file of f that are
// still as their entries saw them, by path. A file with several names is
// there once for each, under one key. isName is whether one of those entries
// names the very file of f: the file is the content's then, as far as that
// entry knows.
//
// As it was seen is by size and date. The id may be another file's: the link
// job makes a path a name of the file it keeps, and where that path had the
// date the kept file is given, its entry looks as before and has the id of
// the file that was there. That file is listed, under the id it has now.
func (id *identifier) otherFiles(f *seenFile, content int64) (files []otherFile, isName bool, err error) {
	rows, err := id.db.Query(`SELECT path, seen_mtime, COALESCE(seen_file, '') FROM media
		WHERE content_id = ? AND content_id IS NOT NULL AND path <> ? AND seen_size = ? AND seen_mtime IS NOT NULL ORDER BY path`,
		content, f.path, f.size)
	if err != nil {
		return nil, false, err
	}
	type entry struct {
		path, fileID string
		mtimeMs      int64
	}
	var entries []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.path, &e.mtimeMs, &e.fileID); err != nil {
			rows.Close()
			return nil, false, err
		}
		entries = append(entries, e)
	}
	if err := rows.Close(); err != nil {
		return nil, false, err
	}
	for _, e := range entries {
		st, err := os.Stat(e.path)
		if err != nil || !st.Mode().IsRegular() || st.Size() != f.size || st.ModTime().UnixMilli() != e.mtimeMs {
			continue
		}
		key := "path " + e.path
		if e.fileID != "" {
			info, err := fileid.Of(e.path)
			if err != nil {
				continue
			}
			now := fileIDString(info.ID)
			if now == f.fileID {
				// The entry knows this file only if it has its id.
				isName = isName || now == e.fileID
				continue
			}
			key = wholeKey(now, f.size, e.mtimeMs)
		}
		files = append(files, otherFile{e.path, key})
	}
	return files, isName, nil
}

// heldAgainstOthers tells whether a large file that starts as its content
// does also ends as it does, for a content that has no whole-file hash to
// hold it against. Such a content is one file, whatever number of names it
// has, unless a file written again was taken for one of it by how it starts.
// So f is read through together with the content's other files:
//   - it is the content's when it equals one of them. A content can hold a
//     file that ends otherwise, so differing from one of them says nothing;
//   - it is not when they could be read and it equals none;
//   - where there is no other file, or one of the entries names this very
//     file, nothing is read and it stays the content's: the library has
//     nothing that says how the file ended.
//
// compared is whether it was found equal to another file by reading both.
func (id *identifier) heldAgainstOthers(ctx context.Context, f *seenFile, content int64) (same, compared bool, err error) {
	files, isName, err := id.otherFiles(f, content)
	if err != nil || isName || len(files) == 0 {
		return true, false, err
	}
	if err := id.readWholeOf(ctx, f); err != nil {
		return false, false, err
	}
	read := 0
	for _, o := range files {
		whole, ok := id.wholeAt(ctx, o.path, o.key, content)
		if err := ctx.Err(); err != nil {
			return false, false, err
		}
		if !ok {
			continue
		}
		if read++; whole == f.whole {
			return true, true, nil
		}
	}
	return read == 0, false, nil
}

// wholeAt is the whole-file hash of a file of a content that others are held
// against. It is read once in a run, also when two workers ask at once; key
// is its wholeKey. ok is false for a file that can't be read.
func (id *identifier) wholeAt(ctx context.Context, path, key string, content int64) (whole string, ok bool) {
	id.mu.Lock()
	r := id.compared[key]
	if r == nil {
		r = &comparedRead{}
		id.compared[key] = r
	}
	// prepare may have read it, for a content without a whole-file hash.
	read, found := id.wholes[content]
	id.mu.Unlock()
	r.once.Do(func() {
		if found && read.path == path {
			r.whole, r.ok = read.whole, true
			return
		}
		whole, err := readWhole(ctx, path)
		r.whole, r.ok = whole, err == nil
	})
	return r.whole, r.ok
}

// linkToCopy makes the file of f, which was just identified, another name
// of a file on its drive that holds the same content, so the bytes are stored
// once. The file the library already knew is the one that stays. Nothing is
// linked on trust:
//   - both files must still be as they were when they were identified;
//   - a large file is read through together with the very file it would
//     become a name of, and the two must be equal;
//   - a read-only file is left, as its other names would become read-only.
//
// The content number is not enough for a large file. A content can hold a
// file that ends otherwise: one that was written again and taken for
// unchanged by how it starts, by a build that held it against nothing or
// while the content's other files could not be read (heldAgainstOthers). The
// whole-file hash of the content says what f holds, and nothing about the
// file f would be linked to.
//
// The file takes the older date of the two, as with the link job: a new
// download of something old must not make the old one look new.
//
// f is a copy Ingest or the Hash step has just found, or an entry the library
// had already whose file Ingest found changed and holding what it held:
// another program wrote the file again at one name of a linked file, which
// left a copy there.
func (id *identifier) linkToCopy(ctx context.Context, f *seenFile) (linked bool, freed int64, err error) {
	if f.fileID == "" {
		return false, 0, nil
	}
	volume, _, _ := strings.Cut(f.fileID, ":")
	e, err := id.entry(f.path)
	if err != nil || e.content == 0 {
		return false, 0, err
	}
	large := f.size > media.ContentHeadBytes
	// fileAt is the file at a path that has the size and date it was seen with.
	fileAt := func(path string, size, mtimeMs int64) (info fileid.Info, id string, ok bool) {
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0o200 == 0 || st.Size() != size || st.ModTime().UnixMilli() != mtimeMs {
			return fileid.Info{}, "", false
		}
		if info, err = fileid.Of(path); err != nil {
			return fileid.Info{}, "", false
		}
		return info, fileIDString(info.ID), true
	}
	own, now, ok := fileAt(f.path, f.size, f.mtimeMs)
	if !ok || now != f.fileID {
		return false, 0, nil
	}
	rows, err := id.db.Query(`SELECT path, seen_mtime, seen_file FROM media
		WHERE content_id = ? AND content_id IS NOT NULL AND path <> ? AND seen_size = ? AND seen_mtime IS NOT NULL AND seen_file IS NOT NULL ORDER BY path`,
		e.content, f.path, f.size)
	if err != nil {
		return false, 0, err
	}
	type other struct {
		path, fileID string
		mtimeMs      int64
	}
	var others []other
	for rows.Next() {
		var o other
		if err := rows.Scan(&o.path, &o.mtimeMs, &o.fileID); err != nil {
			rows.Close()
			return false, 0, err
		}
		others = append(others, o)
	}
	if err := rows.Close(); err != nil {
		return false, 0, err
	}
	for _, o := range others {
		// The file that is there now, which is not the one the entry saw
		// where the link job made the path a name of the file it kept (see
		// otherFiles). What it holds is read before anything is linked to it.
		_, now, ok := fileAt(o.path, f.size, o.mtimeMs)
		if !ok {
			continue
		}
		if now == f.fileID {
			return false, 0, nil // a name of this file already
		}
		if v, _, _ := strings.Cut(now, ":"); v != volume {
			continue
		}
		other := now != o.fileID
		o.fileID = now
		if large {
			if same, err := id.sameToTheEnd(ctx, f, o.path, wholeKey(o.fileID, f.size, o.mtimeMs), e.content); err != nil || !same {
				if err != nil {
					return false, 0, err
				}
				continue
			}
		} else if other {
			if head, err := readHead(o.path); err != nil || head != e.head {
				continue
			}
		}
		if large || other {
			// Reading took a while.
			if _, now, ok := fileAt(f.path, f.size, f.mtimeMs); !ok || now != f.fileID {
				return false, 0, nil
			}
			if _, now, ok := fileAt(o.path, f.size, o.mtimeMs); !ok || now != o.fileID {
				continue
			}
		}
		if err := linkOver(o.path, f.path); err != nil {
			if fileid.IsTooMany(err) {
				continue
			}
			return false, 0, nil // in use, or not allowed: it stays a copy
		}
		if other {
			if _, err := id.db.Exec(`UPDATE media SET seen_file = ? WHERE path = ?`, o.fileID, o.path); err != nil {
				return true, 0, err
			}
		}
		mtimeMs := o.mtimeMs
		if f.mtimeMs < o.mtimeMs && os.Chtimes(o.path, time.Time{}, time.UnixMilli(f.mtimeMs)) == nil {
			mtimeMs = f.mtimeMs
			id.mu.Lock()
			if whole, ok := id.compared[wholeKey(o.fileID, f.size, o.mtimeMs)]; ok {
				id.compared[wholeKey(o.fileID, f.size, mtimeMs)] = whole
			}
			id.mu.Unlock()
			// Every entry that names the file sees the new date.
			if _, err := id.db.Exec(`UPDATE media SET seen_mtime = ? WHERE seen_file = ? AND seen_file IS NOT NULL AND content_id = ? AND seen_size = ? AND seen_mtime = ?`,
				mtimeMs, o.fileID, e.content, f.size, o.mtimeMs); err != nil {
				return true, 0, err
			}
		}
		if _, err := id.db.Exec(`UPDATE media SET seen_mtime = ?, seen_file = ? WHERE path = ?`, mtimeMs, o.fileID, f.path); err != nil {
			return true, 0, err
		}
		// Names outside the library still hold the old file.
		if own.Links == 1 {
			freed = f.size
		}
		f.fileID, f.mtimeMs = o.fileID, mtimeMs
		return true, freed, nil
	}
	return false, 0, nil
}

// wholeKey names a file as it was seen, for identifier.compared.
func wholeKey(fileID string, size, mtimeMs int64) string {
	return fmt.Sprintf("%s %d %d", fileID, size, mtimeMs)
}

// sameToTheEnd reads f and the file at other, of the same content, through,
// and tells whether they hold the same bytes. The file is the very one f
// would be linked to: another file of the content says nothing about it. key
// is its wholeKey. A file that can't be read is not the same.
func (id *identifier) sameToTheEnd(ctx context.Context, f *seenFile, other, key string, content int64) (bool, error) {
	if err := id.readWholeOf(ctx, f); err != nil {
		return false, ctx.Err()
	}
	whole, ok := id.wholeAt(ctx, other, key, content)
	return ok && whole == f.whole, ctx.Err()
}

// identifyIngested gives the files Ingest added their content numbers, and
// looks again at the ones whose size or date is not what was last seen. It
// returns the entries whose results were cleared, for the next step to work
// out again.
func identifyIngested(ctx context.Context, db *sql.DB, id *identifier, added, changed []string, redo, link bool, say func(format string, a ...any)) (redone []string, err error) {
	type item struct {
		path  string
		added bool
		f     *seenFile
		err   error
	}
	total := len(added) + len(changed)
	work := make(chan item)
	seen := make(chan item, 16)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer close(work)
		for i, p := range append(append(make([]string, 0, total), added...), changed...) {
			select {
			case work <- item{path: p, added: i < len(added)}:
			case <-ctx.Done():
				return
			}
		}
	}()
	var readers sync.WaitGroup
	for range min(4, total) {
		readers.Go(func() {
			for it := range work {
				if it.f, it.err = seeFile(it.path); it.err == nil {
					it.err = id.prepare(ctx, it.f, false)
				}
				seen <- it
			}
		})
	}
	go func() { readers.Wait(); close(seen) }()

	kinds := allSharedResults(ActiveEmbedModel().ID)
	var fresh, copies, linked, moved, cleared, left, unread, done int
	var nowLinked int
	var freed int64
	next := time.Now().Add(scanHeartbeatInterval)
	for it := range seen {
		if err != nil {
			continue // drain
		}
		if done++; time.Now().After(next) {
			next = time.Now().Add(scanHeartbeatInterval)
			say("Identifying: %d of %d", done, total)
		}
		if it.err != nil {
			if ctx.Err() != nil {
				err = ctx.Err()
				cancel()
				continue
			}
			if unread++; unread <= maxWalkWarnings {
				say("Warning: %s was not identified: %v", it.path, it.err)
			}
			continue
		}
		// What happened is counted once the write went through: it is run
		// again from the start if the database was locked.
		var outcome identifyOutcome
		var wasMoved bool
		err = retryLocked(ctx, func() error {
			var err error
			if outcome, err = id.settle(ctx, it.f, false, stalePolicy{redo: redo && !it.added}); err != nil {
				return err
			}
			if !it.added {
				// A file that was written again at a name of a linked file
				// holds what it held, and is a copy now.
				if link && outcome == identUnchanged {
					done, bytes, err := id.linkToCopy(ctx, it.f)
					if done {
						nowLinked++
						freed += bytes
					}
					return err
				}
				return nil
			}
			if outcome != identCopy && outcome != identLinked {
				return nil
			}
			if wasMoved, err = id.moveGoneEntry(ctx, it.f); err != nil || wasMoved {
				return err
			}
			if err := attachResults(db, it.path, kinds); err != nil {
				return err
			}
			if link && outcome == identCopy {
				done, bytes, err := id.linkToCopy(ctx, it.f)
				if done {
					nowLinked++
					freed += bytes
				}
				return err
			}
			return nil
		})
		switch {
		case err != nil:
		case wasMoved:
			moved++
		case outcome == identFresh:
			fresh++
		case outcome == identCopy && it.added:
			copies++
		case outcome == identLinked && it.added:
			linked++
		case outcome == identChanged:
			cleared++
			redone = append(redone, it.path)
		case outcome == identStale:
			left++
		}
		if err != nil {
			cancel()
		}
	}
	if err != nil {
		return redone, err
	}
	if unread > maxWalkWarnings {
		say("...and %d more that were not identified", unread-maxWalkWarnings)
	}
	say("Contents: %d new, %d a copy of another entry, %d another name of a linked file, %d moved from a path that is gone", fresh, copies, linked, moved)
	if n := id.olderGiven(identFresh) + id.olderGiven(identCopy) + id.olderGiven(identLinked); n > 0 {
		say("%d entries from before content numbers got theirs too, because a file here has the same hash and size", n)
	}
	if nowLinked > 0 {
		say("Linked %d file(s) to the copy the library already had, freeing %s", nowLinked, media.FormatBytes(freed))
	}
	if cleared > 0 {
		say("%d changed since they were processed: their tags, faces and fingerprint were cleared for the next step to work out again", cleared)
	}
	if left > 0 {
		say("%d have other bytes than the ones their tags, faces and fingerprint were made from. They were left as they are. "+
			"To work them out again, run Ingest with \"Redo results for files that changed\" ticked and Process after it.", left)
	}
	if swept, serr := media.SweepContent(db); serr == nil && swept > 0 {
		say("Removed %d content number(s) no entry has any more", swept)
	}
	return redone, nil
}

// clearDerived removes what was worked out from a file's bytes: Suggested
// tags, the fingerprint, the dimensions, and the faces with the mark that
// they were looked for. What a person wrote stays, and so do the faces of an
// entry where somebody named one: a new scan would replace them all.
func clearDerived(db *sql.DB, path string) error {
	if err := removeSuggestedTagsForFile(db, path); err != nil {
		return err
	}
	if _, err := db.Exec(`DELETE FROM media_embedding WHERE media_path = ?`, path); err != nil {
		return err
	}
	IndexDelete(path)
	if _, err := db.Exec(`UPDATE media SET width = NULL, height = NULL WHERE path = ?`, path); err != nil {
		return err
	}
	var byHand int
	if err := db.QueryRow(`SELECT COUNT(*) FROM face WHERE media_path = ? AND assigned_by = 'user'`, path).Scan(&byHand); err != nil {
		return err
	}
	if byHand > 0 {
		return nil
	}
	// The People tags that say who the faces are go with them.
	if _, err := db.Exec(`DELETE FROM media_tag_by_category WHERE media_path = ?1 AND category_label = ?2
		AND tag_label IN (SELECT p.name FROM face f JOIN person p ON p.id = f.person_id WHERE f.media_path = ?1)`, path, media.PeopleCategory); err != nil {
		return err
	}
	if err := media.DeleteFacesForMedia(db, path); err != nil {
		return err
	}
	FaceIndexDeletePath(path)
	return nil
}
