package netplay

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestJoinDiagnostics(t *testing.T) {
	code, err := EncodeRoomCode(Room{IP: "203.0.113.10", Port: DefaultPort, Token: 42})
	if err != nil {
		t.Fatal(err)
	}
	p, err := Join(context.Background(), code, "Ali")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	time.Sleep(600 * time.Millisecond)
	st := p.Stats()
	if st.HellosSent < 3 {
		t.Fatalf("hellos sent %d, want retransmits", st.HellosSent)
	}
	if st.PacketsIn != 0 {
		t.Fatalf("packets in %d, want 0 (no peer)", st.PacketsIn)
	}
	if !strings.Contains(st.Message, "203.0.113.10") || !strings.Contains(st.Message, "Windows Firewall") || !strings.Contains(st.Message, "swap") {
		t.Fatalf("join message lacks diagnostics: %s", st.Message)
	}
	if st.WaitingSeconds < 0 {
		t.Fatalf("waiting %d", st.WaitingSeconds)
	}
}
