package media_test

import (
	"database/sql"
	"fmt"
	"math"
	"testing"

	"github.com/stevecastle/shrike/embedvec"
	"github.com/stevecastle/shrike/media"
	"github.com/stevecastle/shrike/media/mediatest"
)

// A compact library stores the vectors at half precision, an ordinary one as
// before, and both formats can be read on either.
func TestEmbeddingsOnBothLayouts(t *testing.T) {
	vec := make([]float32, 64)
	for i := range vec {
		vec[i] = float32(i) - 31.3
	}
	vec = embedvec.Normalize(vec)
	same := func(got []float32) bool {
		return len(got) == len(vec) && math.Abs(float64(embedvec.Cosine(got, vec))-1) < 0.00005
	}
	mediatest.BothLayouts(t, func(t *testing.T, db *sql.DB) {
		compact, err := media.IsCompact(db)
		if err != nil {
			t.Fatal(err)
		}
		if err := media.UpsertEmbedding(db, "/a.jpg", "m", vec, 1); err != nil {
			t.Fatal(err)
		}
		for i, blob := range [][]byte{embedvec.Encode(vec), embedvec.EncodeHalf(vec)} {
			if _, err := db.Exec(`INSERT INTO media_embedding (media_path, model, dim, vector, created_at) VALUES (?, 'm', 64, ?, 1)`, fmt.Sprint("/", i, ".jpg"), blob); err != nil {
				t.Fatal(err)
			}
		}
		var size int
		if err := db.QueryRow(`SELECT length(vector) FROM media_embedding WHERE media_path = '/a.jpg'`).Scan(&size); err != nil {
			t.Fatal(err)
		}
		if want := map[bool]int{false: 256, true: 128}[compact]; size != want {
			t.Errorf("64 numbers take %d bytes, want %d", size, want)
		}
		paths := []string{"/a.jpg", "/0.jpg", "/1.jpg"}
		all, err := media.LoadAllEmbeddings(db, "m")
		if err != nil || len(all) != 3 {
			t.Fatal(len(all), err)
		}
		for _, e := range all {
			if !same(e.Vec) {
				t.Errorf("%s differs when all are read", e.Path)
			}
		}
		some, err := media.GetEmbeddingsForPaths(db, "m", paths)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range paths {
			one, _, err := media.GetEmbedding(db, p, "m")
			if err != nil || !same(one) || !same(some[p]) {
				t.Errorf("%s differs: %v", p, err)
			}
		}
	})
}
