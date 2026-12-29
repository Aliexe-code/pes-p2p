package controller

import (
	"errors"
	"testing"
	"time"

	"pescoop/internal/netplay"
)

func TestEngineAcceptsSequenceResetAfterSilence(t *testing.T) {
	remote := make(chan netplay.Frame, 4)
	sink := &fakeSink{}
	e := NewEngine(nil, sink, nil, remote, Options{Player: 1})
	now := time.Now()
	remote <- netplay.Frame{Seq: 500, Pad: netplay.PadState{Buttons: netplay.ButtonA}}
	e.Step(now)
	// Friend reconnects: sequence restarts at 1 after silence.
	remote <- netplay.Frame{Seq: 1, Pad: netplay.PadState{Buttons: netplay.ButtonB}}
	e.Step(now.Add(2 * time.Second))
	got := sink.snapshot()
	if len(got) == 0 || got[len(got)-1].Buttons != netplay.ButtonB {
		t.Fatalf("reconnected friend ignored, submitted=%v", got)
	}
}

func TestEngineRetriesNeutralWhenSubmitFails(t *testing.T) {
	remote := make(chan netplay.Frame, 4)
	sink := &flakySink{failNext: 0}
	e := NewEngine(nil, sink, nil, remote, Options{Player: 1})
	now := time.Now()
	remote <- netplay.Frame{Seq: 1, Pad: netplay.PadState{Buttons: netplay.ButtonA}}
	e.Step(now)
	sink.failNext = 1 // neutral submit will fail once
	e.Step(now.Add(time.Second))
	e.Step(now.Add(2 * time.Second))
	if sink.last != Neutral {
		t.Fatalf("neutral not retried, last=%v", sink.last)
	}
}

var errFake = errors.New("driver hiccup")

type flakySink struct {
	last     PadState
	failNext int
}

func (f *flakySink) Submit(p PadState) error {
	if f.failNext > 0 {
		f.failNext--
		return errFake
	}
	f.last = p
	return nil
}
func (f *flakySink) Close() error { return nil }
