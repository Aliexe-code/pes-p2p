package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pescoop/internal/netplay"
)

// Join must answer immediately even when opening the room /
// virtual pad blocks (Windows ViGEmBus IOCTL waits have no
// timeout): the dashboard fetch must never hang on NAT/driver.
func TestNetplayJoinIsAsyncAndNonBlocking(t *testing.T) {
	s, _ := setup(t)
	release := make(chan struct{})
	s.joinRoom = func(code, name string) (*netplay.Peer, error) {
		<-release
		return netplay.CreateWithOptions(context.Background(), "127.0.0.1:0", name, netplay.STUNOptions("off"))
	}
	code, _ := netplay.EncodeRoomCode(netplay.Room{IP: "203.0.113.7", Port: 27513, Token: 42})
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- post(t, s, "/api/netplay/join", `{"code":"`+code+`"}`, true) }()
	select {
	case rec := <-done:
		if rec.Code != 202 || !strings.Contains(rec.Body.String(), "Joining") {
			t.Fatalf("join should return 202 Joining at once: %d %s", rec.Code, rec.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("join handler blocked on room setup; dashboard fetch would hang")
	}
	// Status stays alive and reports pending while setup blocks.
	var st Status
	json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
	if !st.NetplayPending {
		t.Fatalf("status should report netplay_pending: %+v", st)
	}
	close(release)
	deadline := time.Now().Add(3 * time.Second)
	for {
		st = Status{}
		json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
		if st.Netplay != nil && !st.NetplayPending {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("peer never installed: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if rec := post(t, s, "/api/netplay/stop", `{}`, true); rec.Code != 200 {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body.String())
	}
}

// A panic while joining must not kill the dashboard server: the
// error is logged, shown friendly in status, page keeps serving.
func TestNetplayJoinPanicKeepsServerAlive(t *testing.T) {
	s, _ := setup(t)
	s.joinRoom = func(code, name string) (*netplay.Peer, error) {
		panic("driver exploded")
	}
	code, _ := netplay.EncodeRoomCode(netplay.Room{IP: "203.0.113.7", Port: 27513, Token: 42})
	rec := post(t, s, "/api/netplay/join", `{"code":"`+code+`"}`, true)
	if rec.Code != 202 {
		t.Fatalf("join: %d %s", rec.Code, rec.Body.String())
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		var st Status
		json.Unmarshal(get(t, s, "/api/status").Body.Bytes(), &st)
		if strings.Contains(st.NetplayError, "Error [JOIN_SETUP_FAILED]") &&
			strings.Contains(st.NetplayError, "step=") &&
			strings.Contains(st.NetplayError, "target=") &&
			strings.Contains(st.NetplayError, "packets received=0") &&
			strings.Contains(st.NetplayError, "hellos sent=0") &&
			strings.Contains(st.NetplayError, "Likely cause:") &&
			strings.Contains(st.NetplayError, "Exact fix:") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("panic not surfaced as friendly status error: %+v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if rec := get(t, s, "/"); rec.Code != 200 {
		t.Fatalf("dashboard dead after join panic: %d", rec.Code)
	}
}

// Frontend fetch must time out and explain, never show the raw
// browser "NetworkError when attempting to fetch resource."
func TestFrontendFetchTimeoutFriendlyError(t *testing.T) {
	for _, want := range []string{"AbortController", "did not answer", "still open",
		"DASHBOARD_UNREACHABLE", "DASHBOARD_TIMEOUT", "Likely cause:", "Exact fix:"} {
		if !strings.Contains(indexHTML, want) {
			t.Fatalf("frontend missing %q (timeout/friendly fetch error)", want)
		}
	}
}
