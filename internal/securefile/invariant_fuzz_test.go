package securefile

import (
	"bytes"
	"path/filepath"
	"testing"
)

func FuzzInvariantSealOpenRoundTripAndTamperFails(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3}, byte(0), uint16(0))
	f.Add([]byte{}, byte(1), uint16(4096))
	f.Fuzz(func(t *testing.T, plaintext []byte, flip byte, position uint16) {
		if len(plaintext) > 4096 {
			plaintext = plaintext[:4096]
		}
		crypter := NewCrypter(filepath.Join(t.TempDir(), "k.secret"))
		blob, err := crypter.Seal(plaintext)
		if err != nil {
			t.Fatalf("Seal: %v", err)
		}
		opened, err := crypter.Open(blob)
		if err != nil {
			t.Fatalf("Open sealed blob: %v", err)
		}
		if !bytes.Equal(opened, plaintext) {
			t.Fatalf("round trip mismatch: got %d bytes want %d", len(opened), len(plaintext))
		}
		mutated := append([]byte{}, blob...)
		mutated[int(position)%len(mutated)] ^= 1 << (flip % 8)
		if opened, err := crypter.Open(mutated); err == nil {
			t.Fatalf("tampered blob decrypted successfully to %d bytes", len(opened))
		}
	})
}
