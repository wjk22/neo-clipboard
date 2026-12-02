// Package bip39 writes a 256-bit key as 24 words from the standard English
// BIP39 list, and reads it back. The last word carries an 8-bit checksum, so
// a mistyped word is noticed.
package bip39

import (
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"strings"
)

//go:embed english.txt
var list string

var (
	words = strings.Fields(list)
	index = func() map[string]int {
		m := make(map[string]int, len(words))
		for i, w := range words {
			m[w] = i
		}
		return m
	}()
)

// KeySize is the only key length nclip uses: 32 bytes, 24 words.
const KeySize = 32

// ErrChecksum means all 24 words are on the list but don't belong together.
var ErrChecksum = errors.New("the words don't fit together: one of them is wrong or out of place")

// Encode returns the 24 words for a 32-byte key.
func Encode(key []byte) ([]string, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("a key has %d bytes, not %d", KeySize, len(key))
	}
	sum := sha256.Sum256(key)
	bits := append(append([]byte{}, key...), sum[0]) // 256 bits + 8 bits = 24 × 11
	out := make([]string, 24)
	for i := range out {
		out[i] = words[take11(bits, i*11)]
	}
	return out, nil
}

// Decode returns the key for 24 words. Case and surrounding space don't matter.
func Decode(in []string) ([]byte, error) {
	if len(in) != 24 {
		return nil, fmt.Errorf("that's %d words; there are 24", len(in))
	}
	bits := make([]byte, 33)
	for i, w := range in {
		n, ok := index[strings.ToLower(strings.TrimSpace(w))]
		if !ok {
			return nil, fmt.Errorf("word %d (%q) is not on the list", i+1, w)
		}
		for b := 0; b < 11; b++ {
			if n&(1<<(10-b)) != 0 {
				pos := i*11 + b
				bits[pos/8] |= 1 << (7 - pos%8)
			}
		}
	}
	key := bits[:KeySize]
	if sum := sha256.Sum256(key); sum[0] != bits[KeySize] {
		return nil, ErrChecksum
	}
	return key, nil
}

func take11(bits []byte, pos int) int {
	n := 0
	for b := 0; b < 11; b++ {
		n <<= 1
		if bits[(pos+b)/8]&(1<<(7-(pos+b)%8)) != 0 {
			n |= 1
		}
	}
	return n
}
