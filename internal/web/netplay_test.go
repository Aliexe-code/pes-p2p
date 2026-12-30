package web

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestNetplayCreateJoinStopViaGUI(t *testing.T) {
	host, _ := setup(t)
	guest, _ := setup(t)
	// Port 0 in tests; room code carries the real port. Creator IP
	// will be a LAN address, so join via code may not loop back in
	// CI sandboxes: assert create + code + status, and join error
	// is friendly if unreachable. Full UDP exchange is covered in
	// internal/netplay loopback tests.
	// Create is async (STUN/driver setup must not hang the fetch):
	// 202 at once, room code arrives via /api/status.
	rec := post(t, host, "/api/netplay/create", `{"port":0,"stun":"off"}`, true)
	if rec.Code != 202 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Message string `json:"message"`
		Netplay struct {
			RoomCode string `json:"room_code"`
			Role     string `json:"role"`
		} `json:"netplay"`
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		var st Status
		json.Unmarshal(get(t, host, "/api/status").Body.Bytes(), &st)
		if st.Netplay != nil && !st.NetplayPending {
			created.Netplay.RoomCode = st.Netplay.RoomCode
			created.Netplay.Role = st.Netplay.Role
			break
		}
		if st.NetplayError != "" || time.Now().After(deadline) {
			t.Fatalf("room never created: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.HasPrefix(created.Netplay.RoomCode, "PES-") || created.Netplay.Role != "creator" {
		t.Fatalf("created %+v", created)
	}
	rec = get(t, host, "/api/status")
	if !strings.Contains(rec.Body.String(), created.Netplay.RoomCode) {
		t.Fatalf("status missing room code: %s", rec.Body.String())
	}
	// Controller bridge runs beside the room and reports plainly,
	// even where pads/ViGEmBus are unavailable (CI).
	if !strings.Contains(rec.Body.String(), `"controller"`) ||
		!strings.Contains(rec.Body.String(), "virtual_ready") {
		t.Fatalf("status missing controller state: %s", rec.Body.String())
	}
	// Bad code: friendly error, no crash.
	rec = post(t, guest, "/api/netplay/join", `{"code":"hello"}`, true)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "Fix:") {
		t.Fatalf("bad join: %d %s", rec.Code, rec.Body.String())
	}
	rec = post(t, host, "/api/netplay/stop", `{}`, true)
	if rec.Code != 200 {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body.String())
	}
	rec = get(t, host, "/api/status")
	if strings.Contains(rec.Body.String(), `"controller"`) ||
		strings.Contains(rec.Body.String(), created.Netplay.RoomCode) {
		t.Fatalf("status should clear room+controller after stop: %s", rec.Body.String())
	}
}
