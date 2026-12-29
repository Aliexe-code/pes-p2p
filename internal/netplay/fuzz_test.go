package netplay

import "testing"

func FuzzDecodePacket(f *testing.F) {
	seed, _ := EncodePacket(Packet{Kind: KindInput, Token: 7, Frames: []Frame{{Seq: 1}}})
	f.Add(seed)
	f.Add([]byte("PCNP"))
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := DecodePacket(b)
		if err != nil {
			return
		}
		if len(p.Frames) > maxFrames || len(p.Name) > maxNameLen {
			t.Fatalf("decoded oversized packet: %+v", p)
		}
		if _, err := EncodePacket(p); err != nil {
			t.Fatalf("decoded packet does not re-encode: %v", err)
		}
	})
}

func FuzzDecodeRoomCode(f *testing.F) {
	f.Add("PES-AAAAAAAAAAAAAAAA")
	f.Fuzz(func(t *testing.T, s string) {
		r, err := DecodeRoomCode(s)
		if err != nil {
			return
		}
		if _, err := EncodeRoomCode(r); err != nil {
			t.Fatalf("decoded room does not re-encode: %+v %v", r, err)
		}
	})
}
