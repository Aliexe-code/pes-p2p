package controller

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"pescoop/internal/netplay"
)

type fakeSource struct {
	pad       PadState
	connected bool
	err       error
	index     int
	closed    int
}

func (f *fakeSource) Poll() (PadState, bool, error) { return f.pad, f.connected, f.err }
func (f *fakeSource) Index() int                    { return f.index }
func (f *fakeSource) Close() error                  { f.closed++; return nil }

type fakeSink struct {
	mu        sync.Mutex
	submitted []PadState
	err       error
	closed    int
}

func (f *fakeSink) Submit(p PadState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.submitted = append(f.submitted, p)
	return nil
}
func (f *fakeSink) Close() error { f.mu.Lock(); defer f.mu.Unlock(); f.closed++; return nil }
func (f *fakeSink) snapshot() []PadState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]PadState(nil), f.submitted...)
}
func (f *fakeSink) closeCount() int { f.mu.Lock(); defer f.mu.Unlock(); return f.closed }

func TestEngineSendsLocalFramesAndInjectsRemote(t *testing.T) {
	src := &fakeSource{pad: PadState{Buttons: netplay.ButtonA, LX: 20000}, connected: true, index: 0}
	sink := &fakeSink{}
	remote := make(chan netplay.Frame, 8)
	var sent []netplay.Frame
	e := NewEngine(src, sink, func(f netplay.Frame) error { sent = append(sent, f); return nil },
		remote, Options{Player: 1})
	now := time.Unix(1000, 0)

	remote <- netplay.Frame{Seq: 10, Player: 2, Pad: PadState{Buttons: netplay.ButtonB}}
	remote <- netplay.Frame{Seq: 10, Player: 2, Pad: PadState{Buttons: netplay.ButtonX}} // duplicate
	remote <- netplay.Frame{Seq: 9, Player: 2, Pad: PadState{Buttons: netplay.ButtonY}}  // old
	e.Step(now)
	if len(sent) != 1 || sent[0].Seq != 1 || sent[0].Player != 1 || sent[0].Pad != src.pad {
		t.Fatalf("sent %+v", sent)
	}
	if len(sink.submitted) != 1 || sink.submitted[0].Buttons != netplay.ButtonB {
		t.Fatalf("submitted %+v, want only the newest remote pad", sink.submitted)
	}
	st := e.Status()
	if !st.LocalConnected || !st.VirtualReady || st.FramesSent != 1 || st.FramesReceived != 1 {
		t.Fatalf("status %+v", st)
	}

	// Same remote state again: no redundant submit, seq keeps rising.
	remote <- netplay.Frame{Seq: 11, Player: 2, Pad: PadState{Buttons: netplay.ButtonB}}
	e.Step(now.Add(FrameInterval))
	if len(sink.submitted) != 1 {
		t.Fatalf("redundant submit: %+v", sink.submitted)
	}
	if len(sent) != 2 || sent[1].Seq != 2 {
		t.Fatalf("sent %+v", sent)
	}
}

func TestEngineDisconnectedLocalSendsNeutral(t *testing.T) {
	src := &fakeSource{pad: PadState{LX: 30000}, connected: false}
	var sent []netplay.Frame
	e := NewEngine(src, &fakeSink{}, func(f netplay.Frame) error { sent = append(sent, f); return nil },
		nil, Options{Player: 2})
	e.Step(time.Unix(1000, 0))
	if len(sent) != 1 || !IsNeutral(sent[0].Pad) {
		t.Fatalf("disconnected pad must send neutral, sent %+v", sent)
	}
	st := e.Status()
	if st.LocalConnected || !strings.Contains(st.Message, "Fix:") {
		t.Fatalf("status %+v", st)
	}
}

func TestEngineWatchdogNeutralizesStuckPadOnceAndResumes(t *testing.T) {
	sink := &fakeSink{}
	remote := make(chan netplay.Frame, 4)
	e := NewEngine(nil, sink, nil, remote, Options{Player: 1, RemoteTimeout: 500 * time.Millisecond})
	now := time.Unix(1000, 0)
	remote <- netplay.Frame{Seq: 1, Pad: PadState{LX: 30000}} // stick held
	e.Step(now)
	e.Step(now.Add(400 * time.Millisecond)) // inside timeout: untouched
	if len(sink.submitted) != 1 {
		t.Fatalf("submitted %+v", sink.submitted)
	}
	e.Step(now.Add(600 * time.Millisecond)) // friend went silent
	if len(sink.submitted) != 2 || !IsNeutral(sink.submitted[1]) {
		t.Fatalf("watchdog must neutralize, submitted %+v", sink.submitted)
	}
	if !e.Status().Stale {
		t.Fatal("status should report stale")
	}
	e.Step(now.Add(2 * time.Second)) // still silent: no spam
	if len(sink.submitted) != 2 {
		t.Fatalf("watchdog spammed submits: %+v", sink.submitted)
	}
	remote <- netplay.Frame{Seq: 2, Pad: PadState{Buttons: netplay.ButtonA}}
	e.Step(now.Add(2*time.Second + FrameInterval))
	if e.Status().Stale || len(sink.submitted) != 3 || sink.submitted[2].Buttons != netplay.ButtonA {
		t.Fatalf("resume failed: %+v status %+v", sink.submitted, e.Status())
	}
}

func TestEngineCloseNeutralizesAndClosesOnce(t *testing.T) {
	src := &fakeSource{connected: true}
	sink := &fakeSink{}
	remote := make(chan netplay.Frame, 1)
	e := NewEngine(src, sink, nil, remote, Options{Player: 1})
	remote <- netplay.Frame{Seq: 1, Pad: PadState{RY: -30000}}
	e.Step(time.Unix(1000, 0))
	e.Close()
	e.Close() // idempotent
	if len(sink.submitted) != 2 || !IsNeutral(sink.submitted[1]) {
		t.Fatalf("close must submit neutral last: %+v", sink.submitted)
	}
	if sink.closed != 1 || src.closed != 1 {
		t.Fatalf("closed sink=%d src=%d, want 1/1", sink.closed, src.closed)
	}
	e.Step(time.Unix(1001, 0)) // no-op after close
	if len(sink.submitted) != 2 {
		t.Fatalf("step after close submitted: %+v", sink.submitted)
	}
}

func TestEngineRunStopsOnContextCancelAndNeutralizes(t *testing.T) {
	sink := &fakeSink{}
	remote := make(chan netplay.Frame, 1)
	remote <- netplay.Frame{Seq: 1, Pad: PadState{LX: 30000}}
	e := NewEngine(&fakeSource{connected: true}, sink, nil, remote,
		Options{Player: 1, Interval: time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.Run(ctx); close(done) }()
	deadline := time.Now().Add(2 * time.Second)
	for len(sink.snapshot()) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop on context cancel")
	}
	sub := sink.snapshot()
	if n := len(sub); n == 0 || !IsNeutral(sub[n-1]) {
		t.Fatalf("last submit must be neutral: %+v", sub)
	}
	if sink.closeCount() != 1 {
		t.Fatalf("sink closed %d times", sink.closeCount())
	}
}

func TestEngineMissingHalvesDegradeWithFriendlyStatus(t *testing.T) {
	// No local pad and no virtual pad: still sends neutral frames so
	// the friend's side never sticks, and explains both fixes.
	var sent []netplay.Frame
	e := NewEngine(nil, nil, func(f netplay.Frame) error { sent = append(sent, f); return nil },
		nil, Options{Player: 2,
			SourceError: "No controller found. Fix: plug in your pad before joining.",
			SinkError:   "ViGEmBus driver missing. Fix: install ViGEmBus 1.22.0."})
	e.Step(time.Unix(1000, 0))
	if len(sent) != 1 || !IsNeutral(sent[0].Pad) {
		t.Fatalf("sent %+v", sent)
	}
	st := e.Status()
	if st.LocalConnected || st.VirtualReady ||
		!strings.Contains(st.Message, "plug in your pad") ||
		!strings.Contains(st.Message, "ViGEmBus") {
		t.Fatalf("status %+v", st)
	}
}

func TestEngineSubmitAndSendErrorsAreStatusNotFatal(t *testing.T) {
	sink := &fakeSink{err: errors.New("virtual pad failed. Fix: reconnect")}
	remote := make(chan netplay.Frame, 1)
	remote <- netplay.Frame{Seq: 1, Pad: PadState{Buttons: netplay.ButtonA}}
	e := NewEngine(&fakeSource{connected: true}, sink,
		func(netplay.Frame) error { return errors.New("friend not joined yet") },
		remote, Options{Player: 1})
	e.Step(time.Unix(1000, 0)) // must not panic or wedge
	st := e.Status()
	if st.SendErrors != 1 || !strings.Contains(st.Message, "Fix: reconnect") {
		t.Fatalf("status %+v", st)
	}
}

func TestEngineDrainIsBoundedPerStep(t *testing.T) {
	remote := make(chan netplay.Frame, 256)
	for i := 1; i <= 200; i++ {
		remote <- netplay.Frame{Seq: uint32(i), Pad: PadState{LX: int16(i)}}
	}
	e := NewEngine(nil, &fakeSink{}, nil, remote, Options{Player: 1})
	e.Step(time.Unix(1000, 0))
	if got := e.Status().FramesReceived; got > maxDrainPerStep {
		t.Fatalf("one step drained %d frames, bound is %d", got, maxDrainPerStep)
	}
}

func TestEngineAppliesLockstepDelayBeforeInjection(t *testing.T) {
	sink := &fakeSink{}
	remote := make(chan netplay.Frame, 8)
	e := NewEngine(nil, sink, nil, remote, Options{Player: 1, DelayFrames: 3})
	now := time.Unix(2000, 0)
	remote <- netplay.Frame{Seq: 1, Player: 2, Pad: PadState{Buttons: netplay.ButtonA}}
	for i := 0; i < 3; i++ {
		e.Step(now.Add(time.Duration(i) * FrameInterval))
		if len(sink.snapshot()) != 0 {
			t.Fatalf("injected after %d ticks, want held for 3-frame delay", i+1)
		}
	}
	e.Step(now.Add(3 * FrameInterval))
	if got := sink.snapshot(); len(got) != 1 || got[0].Buttons != netplay.ButtonA {
		t.Fatalf("after delay submitted %+v", got)
	}
	if st := e.Status(); st.DelayApplied != 3 || st.FramesApplied != 1 {
		t.Fatalf("status %+v", st)
	}
	e.Align()
	if st := e.Status(); st.FramesApplied != 1 {
		t.Fatalf("align status %+v", st)
	}
}
