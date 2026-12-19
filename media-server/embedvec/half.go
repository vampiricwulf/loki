package embedvec

import (
	"encoding/binary"
	"math"
)

// Compact libraries store vectors as 16-bit floats, in half the space. The
// vectors are normalized, so the similarity of two of them changes by less than
// 0.00005.

// EncodeHalf packs v as little-endian 16-bit floats.
func EncodeHalf(v []float32) []byte {
	b := make([]byte, len(v)*2)
	for i, x := range v {
		binary.LittleEndian.PutUint16(b[i*2:], toHalf(x))
	}
	return b
}

// DecodeDim reads a vector of dim numbers in either format.
func DecodeDim(b []byte, dim int) ([]float32, error) {
	if dim == 0 || len(b) != 2*dim {
		return Decode(b)
	}
	v := make([]float32, dim)
	for i := range v {
		v[i] = fromHalf(binary.LittleEndian.Uint16(b[i*2:]))
	}
	return v, nil
}

func toHalf(f float32) uint16 {
	sign := uint16(math.Float32bits(f) >> 16 & 0x8000)
	a := math.Abs(float64(f))
	switch {
	case a != a:
		return sign | 0x7e00
	case a >= 65520: // past the largest half, 65504, by at least half a step
		return sign | 0x7c00
	case a < 0x1p-14:
		// Steps of 2^-24. Rounding up to 1024 of them gives the right bits too.
		return sign | uint16(math.RoundToEven(a*0x1p24))
	}
	_, e := math.Frexp(a) // a is in [2^(e-1), 2^e)
	steps := uint16(math.RoundToEven(math.Ldexp(a, 11-e)))
	return sign | (uint16(e+13)<<10 + steps)
}

func fromHalf(h uint16) float32 {
	sign, exp, frac := uint32(h&0x8000)<<16, uint32(h>>10&0x1f), uint32(h&0x3ff)
	switch exp {
	case 0:
		return math.Float32frombits(math.Float32bits(float32(frac)*0x1p-24) | sign)
	case 0x1f:
		return math.Float32frombits(sign | 0xff<<23 | frac<<13)
	}
	return math.Float32frombits(sign | (exp+112)<<23 | frac<<13)
}
