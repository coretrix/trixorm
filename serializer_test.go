package trixorm

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestSerializerStringEncodingCompatibility(t *testing.T) {
	for _, value := range []string{"", "hello", "Здравей 🌍", "a\x00b", string([]byte{0xff, 0xfe})} {
		t.Run(value, func(t *testing.T) {
			s := newSerializer(nil)
			s.SerializeString(value)
			var prefix [binary.MaxVarintLen64]byte
			n := binary.PutUvarint(prefix[:], uint64(len(value)))
			want := append(prefix[:n:n], []byte(value)...)
			if !bytes.Equal(s.buffer.Bytes(), want) {
				t.Fatalf("encoded bytes = %x, want %x", s.buffer.Bytes(), want)
			}
			if got := s.DeserializeString(); got != value {
				t.Fatalf("decoded string = %q, want %q", got, value)
			}
		})
	}
}
