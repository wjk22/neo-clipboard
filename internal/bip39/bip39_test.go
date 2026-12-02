package bip39

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

// The list is the standard one: its SHA-256 is the published value.
func TestListIsTheStandardOne(t *testing.T) {
	if len(words) != 2048 {
		t.Fatalf("%d words, want 2048", len(words))
	}
	sum := sha256.Sum256([]byte(list))
	if got := hex.EncodeToString(sum[:]); got != "2f5eed53a4727b4bf8880d8f3f199efc90e58503646d9ff8eff3a2ed3b24dbda" {
		t.Fatalf("english.txt has SHA-256 %s", got)
	}
}

// Vectors from the BIP39 specification (256-bit entropy).
func TestSpecVectors(t *testing.T) {
	for _, c := range []struct {
		b     byte
		words string
	}{
		{0x00, strings.Repeat("abandon ", 23) + "art"},
		{0x7f, "legal winner thank year wave sausage worth useful legal winner thank year wave sausage worth useful legal winner thank year wave sausage worth title"},
		{0x80, "letter advice cage absurd amount doctor acoustic avoid letter advice cage absurd amount doctor acoustic avoid letter advice cage absurd amount doctor acoustic bless"},
		{0xff, strings.Repeat("zoo ", 23) + "vote"},
	} {
		key := bytes.Repeat([]byte{c.b}, KeySize)
		got, err := Encode(key)
		if err != nil || strings.Join(got, " ") != c.words {
			t.Errorf("Encode(%#x…) = %v, %v", c.b, got, err)
		}
		back, err := Decode(strings.Fields(c.words))
		if err != nil || !bytes.Equal(back, key) {
			t.Errorf("Decode(%#x…) = %x, %v", c.b, back, err)
		}
	}
}

func TestRoundTripAndMistakes(t *testing.T) {
	fixed := sha256.Sum256([]byte("nclip")) // a fixed key, so the checksum case below is the same every run
	key := fixed[:]
	w, err := Encode(key)
	if err != nil {
		t.Fatal(err)
	}
	upper := make([]string, len(w))
	for i := range w {
		upper[i] = " " + strings.ToUpper(w[i]) + " "
	}
	if back, err := Decode(upper); err != nil || !bytes.Equal(back, key) {
		t.Fatalf("round trip: %x, %v", back, err)
	}
	if _, err := Decode(w[:23]); err == nil {
		t.Error("23 words were accepted")
	}
	bad := append([]string{}, w...)
	bad[3] = "nclip"
	if _, err := Decode(bad); err == nil || !strings.Contains(err.Error(), "word 4") {
		t.Errorf("an unknown word: %v", err)
	}
	// Two words swapped: all on the list, checksum wrong (unless they are equal).
	swapped := append([]string{}, w...)
	for i := 1; i < len(swapped); i++ {
		if swapped[i] != swapped[0] {
			swapped[0], swapped[i] = swapped[i], swapped[0]
			break
		}
	}
	if _, err := Decode(swapped); !errors.Is(err, ErrChecksum) {
		t.Errorf("swapped words: %v", err)
	}
	if _, err := Encode(key[:16]); err == nil {
		t.Error("a 16-byte key was accepted")
	}
}
