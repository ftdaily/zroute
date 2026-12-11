package executor

import (
	"encoding/binary"
	"math/bits"
)

// xxhash64 implements the published XXH64 algorithm; these primes are algorithm
// constants, not client identity/signing pins. The signing seed comes from JSON.
func xxhash64(data []byte, seed uint64) uint64 {
	const p1 uint64 = 11400714785074694791
	const p2 uint64 = 14029467366897019727
	const p3 uint64 = 1609587929392839161
	const p4 uint64 = 9650029242287828579
	const p5 uint64 = 2870177450012600261
	round := func(a, b uint64) uint64 { return bits.RotateLeft64(a+b*p2, 31) * p1 }
	var h uint64
	input := data
	if len(input) >= 32 {
		a, b, c, d := seed+p1+p2, seed+p2, seed, seed-p1
		for len(input) >= 32 {
			a = round(a, binary.LittleEndian.Uint64(input))
			b = round(b, binary.LittleEndian.Uint64(input[8:]))
			c = round(c, binary.LittleEndian.Uint64(input[16:]))
			d = round(d, binary.LittleEndian.Uint64(input[24:]))
			input = input[32:]
		}
		h = bits.RotateLeft64(a, 1) + bits.RotateLeft64(b, 7) + bits.RotateLeft64(c, 12) + bits.RotateLeft64(d, 18)
		for _, v := range []uint64{a, b, c, d} {
			h = (h^round(0, v))*p1 + p4
		}
	} else {
		h = seed + p5
	}
	h += uint64(len(data))
	for len(input) >= 8 {
		h = bits.RotateLeft64(h^round(0, binary.LittleEndian.Uint64(input)), 27)*p1 + p4
		input = input[8:]
	}
	if len(input) >= 4 {
		h = bits.RotateLeft64(h^uint64(binary.LittleEndian.Uint32(input))*p1, 23)*p2 + p3
		input = input[4:]
	}
	for _, v := range input {
		h = bits.RotateLeft64(h^uint64(v)*p5, 11) * p1
	}
	h ^= h >> 33
	h *= p2
	h ^= h >> 29
	h *= p3
	h ^= h >> 32
	return h
}
