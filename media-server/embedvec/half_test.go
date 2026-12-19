package embedvec

import (
	"math"
	"math/rand"
	"testing"
)

func TestHalfPrecision(t *testing.T) {
	// Every half is stored as itself.
	for h := 0; h < 1<<16; h++ {
		f := fromHalf(uint16(h))
		if f != f {
			continue
		}
		if got := toHalf(f); got != uint16(h) {
			t.Fatalf("%#04x is %v and comes back as %#04x", h, f, got)
		}
	}
	for f, want := range map[float32]uint16{1: 0x3c00, -2: 0xc000, 0.333251953125: 0x3555, 65504: 0x7bff, 1e9: 0x7c00, 6e-8: 1, 1e-9: 0} {
		if got := toHalf(f); got != want {
			t.Errorf("%v is stored as %#04x, want %#04x", f, got, want)
		}
	}
	// Anything in between goes to the nearer one.
	rn := rand.New(rand.NewSource(1))
	for i := 0; i < 100000; i++ {
		f := float32(rn.NormFloat64() * math.Pow(10, -float64(rn.Intn(8))))
		h := toHalf(f)
		d := math.Abs(float64(fromHalf(h) - f))
		for _, n := range []uint16{h - 1, h + 1} {
			if math.Abs(float64(fromHalf(n)-f)) < d {
				t.Fatalf("%v is stored as %v, but %v is nearer", f, fromHalf(h), fromHalf(n))
			}
		}
	}
}

func TestHalfVectorsCompareTheSame(t *testing.T) {
	rn := rand.New(rand.NewSource(2))
	for i := 0; i < 200; i++ {
		a, b := make([]float32, 768), make([]float32, 768)
		for j := range a {
			a[j] = float32(rn.NormFloat64())
			b[j] = a[j] + float32(rn.NormFloat64()*0.3)
		}
		a, b = Normalize(a), Normalize(b)
		ha, err := DecodeDim(EncodeHalf(a), len(a))
		if err != nil || len(EncodeHalf(a)) != 2*len(a) {
			t.Fatal(err)
		}
		hb, _ := DecodeDim(EncodeHalf(b), len(b))
		if d := math.Abs(float64(Cosine(a, b) - Cosine(ha, hb))); d > 0.00005 {
			t.Fatalf("the similarity changed by %v", d)
		}
	}
}

// The number of bytes alone doesn't tell the two apart.
func TestDecodeDimTellsTheFormatsApart(t *testing.T) {
	half := make([]float32, 8)
	full := []float32{1, 2, 3, 4}
	half[7] = 0.5
	if v, err := DecodeDim(EncodeHalf(half), 8); err != nil || len(v) != 8 || v[7] != 0.5 {
		t.Error(v, err)
	}
	if v, err := DecodeDim(Encode(full), 4); err != nil || len(v) != 4 || v[3] != 4 {
		t.Error(v, err)
	}
}
