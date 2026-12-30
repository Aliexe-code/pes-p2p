package controller

import (
	"context"
	"strings"
	"sync"
	"time"

	"pescoop/internal/netplay"
)

// Source is the local pad. Poll returns the normalized state and
// whether the pad is currently connected; a disconnected pad is
// not an error (the engine sends neutral instead). Implementations
// must be safe to Poll at 60Hz and cheap when disconnected.
type Source interface {
	Poll() (pad PadState, connected bool, err error)
	Index() int // XInput slot, -1 when unknown
	Close() error
}

// Sink is the virtual pad the friend's inputs are fed to.
type Sink interface {
	Submit(PadState) error
	Close() error
}

// SendFunc ships one local frame to the friend (netplay.Peer.SendFrame).
type SendFunc func(netplay.Frame) error

// maxDrainPerStep bounds remote-frame work per tick so a burst
// (or a misbehaving peer) can never stall the 60Hz loop; the
// newest frame in the drain wins, older ones are dropped.
const maxDrainPerStep = 64

// DefaultRemoteTimeout is how long the friend may go silent before
// their virtual pad is forced neutral (docs/virtual-controller.md).
const DefaultRemoteTimeout = 500 * time.Millisecond

// Options configures an Engine. SourceError/SinkError carry the
// friendly problem+fix text from a failed OpenLocal/OpenVirtual so
// Status can explain a missing half instead of failing the room:
// each half degrades independently (no local pad still injects the
// friend; no virtual pad still sends your inputs).
type Options struct {
	Player        uint8         // 1 creator, 2 joiner
	Interval      time.Duration // poll cadence; default FrameInterval
	RemoteTimeout time.Duration // default DefaultRemoteTimeout
	SourceError   string
	SinkError     string
	DelayFrames   int
	DelayFunc     func() int
}

// Status is the plain-language controller state for GUI/CLI.
type Status struct {
	LocalConnected bool   `json:"local_connected"`
	LocalIndex     int    `json:"local_index"`
	VirtualReady   bool   `json:"virtual_ready"`
	Stale          bool   `json:"stale"` // friend silent, pad neutralized
	FramesSent     uint64 `json:"frames_sent"`
	FramesReceived uint64 `json:"frames_received"`
	SendErrors     uint64 `json:"send_errors"`
	DelayApplied   int    `json:"delay_applied"`
	FramesApplied  uint64 `json:"frames_applied"`
	AlignRepeats   uint64 `json:"align_repeats"`
	Message        string `json:"message"`
}

// Engine is the 60Hz bridge state machine: poll local -> send
// frame; drain remote frames -> submit newest to the virtual pad;
// watchdog -> neutral on silence. Step is one tick and is driven
// directly in tests; Run ticks it on a bounded goroutine (the
// caller's) until context cancel or Close. Either half may be nil
// (see Options). All methods are safe for concurrent use; Step and
// Close serialize so neutral-on-close can never interleave with a
// submit.
type Engine struct {
	src    Source
	sink   Sink
	send   SendFunc
	remote <-chan netplay.Frame
	opts   Options

	mu               sync.Mutex
	closed           bool
	done             chan struct{}
	seq              uint32
	localConnected   bool
	localErr         string
	submitErr        string
	seenRemote       bool
	lastRemoteSeq    uint32
	lastRemoteAt     time.Time
	lastSubmitted    PadState
	submittedOnce    bool
	stale            bool
	ticksSinceSubmit int
	framesSent       uint64
	framesReceived   uint64
	sendErrors       uint64
	tick             uint64
	queue            []queuedPad
	framesApplied    uint64
	alignRepeats     uint64
}

type queuedPad struct {
	release uint64
	pad     PadState
}

func NewEngine(src Source, sink Sink, send SendFunc, remote <-chan netplay.Frame, opts Options) *Engine {
	if opts.Interval <= 0 {
		opts.Interval = FrameInterval
	}
	if opts.RemoteTimeout <= 0 {
		opts.RemoteTimeout = DefaultRemoteTimeout
	}
	if opts.Player == 0 {
		opts.Player = 1
	}
	return &Engine{src: src, sink: sink, send: send, remote: remote,
		opts: opts, done: make(chan struct{})}
}

// Step runs one tick at time now.
func (e *Engine) Step(now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.tick++
	e.pollAndSend(now)
	e.drainRemote(now)
	e.releaseDue()
	if e.sink != nil && e.seenRemote && !e.stale &&
		now.Sub(e.lastRemoteAt) > e.opts.RemoteTimeout {
		// Friend went silent with (maybe) a stick held: force
		// neutral once, then stay quiet until frames resume.
		if e.submit(Neutral) {
			e.stale = true
		} // else retry next tick: never leave a stuck stick
	}
}

func (e *Engine) pollAndSend(now time.Time) {
	pad := Neutral
	e.localConnected = false
	if e.src != nil {
		p, connected, err := e.src.Poll()
		switch {
		case err != nil:
			e.localErr = err.Error()
		case connected:
			pad, e.localConnected, e.localErr = Normalize(p), true, ""
		default:
			e.localErr = ""
		}
	}
	e.seq++
	if e.send == nil {
		return
	}
	// A disconnected/absent local pad still sends neutral frames:
	// the friend's virtual pad must never stick because ours died.
	if err := e.send(ToFrame(pad, e.seq, e.opts.Player, now)); err != nil {
		e.sendErrors++ // e.g. friend has not joined yet; peer stats explain
		return
	}
	e.framesSent++
}

func (e *Engine) drainRemote(now time.Time) {
	var newest PadState
	accepted := false
	for i := 0; i < maxDrainPerStep; i++ {
		select {
		case f, ok := <-e.remote:
			if !ok {
				e.remote = nil
				goto drained
			}
			if e.seenRemote && f.Seq <= e.lastRemoteSeq {
				// Friend reconnected (sequence restarted) after
				// silence: accept the new session instead of
				// ignoring them until seq catches up.
				if now.Sub(e.lastRemoteAt) <= e.opts.RemoteTimeout {
					continue // duplicate (redundancy) or out of order
				}
				e.seenRemote = false
			}
			e.seenRemote, e.lastRemoteSeq, e.lastRemoteAt = true, f.Seq, now
			e.framesReceived++
			newest, accepted = Normalize(FromFrame(f)), true
		default:
			goto drained
		}
	}
drained:
	if !accepted {
		return
	}
	e.stale = false
	if e.sink == nil {
		return
	}
	// Lockstep alignment (ADR-0002): hold friend frame DelayFrames
	// ticks so it lands on same game frame both PCs. Injecting on
	// arrival guarantees different-frame application = two matches.
	e.queue = append(e.queue, queuedPad{release: e.tick + uint64(e.delayFrames()), pad: newest})
	if len(e.queue) > 64 {
		e.queue = e.queue[len(e.queue)-64:]
	}
}

func (e *Engine) delayFrames() int {
	d := e.opts.DelayFrames
	if e.opts.DelayFunc != nil {
		d = e.opts.DelayFunc()
	}
	if d < 0 {
		d = 0
	}
	if d > 12 {
		d = 12
	}
	return d
}

func (e *Engine) releaseDue() {
	if e.sink == nil {
		return
	}
	var due *PadState
	keep := e.queue[:0]
	for _, q := range e.queue {
		if q.release <= e.tick {
			pad := q.pad
			due = &pad
		} else {
			keep = append(keep, q)
		}
	}
	e.queue = keep
	if due == nil {
		if e.seenRemote && !e.stale && e.submittedOnce {
			e.alignRepeats++
		}
		return
	}
	e.ticksSinceSubmit++
	if e.submittedOnce && *due == e.lastSubmitted && e.ticksSinceSubmit < 30 {
		e.framesApplied++
		return
	}
	if e.submit(*due) {
		e.ticksSinceSubmit = 0
		e.framesApplied++
	}
}

// Align resets numbering at authoritative sync epoch (countdown zero).
func (e *Engine) Align() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seq, e.tick = 0, 0
	e.queue = nil
	e.seenRemote, e.stale = false, false
	e.lastRemoteSeq = 0
}

// submit feeds the virtual pad and records the outcome for Status.
// Errors are status, not fatal: a transient driver hiccup should
// not kill the room, and the next changed frame retries.
func (e *Engine) submit(p PadState) bool {
	if e.sink == nil {
		return true
	}
	if err := e.sink.Submit(p); err != nil {
		e.submitErr = err.Error()
		return false
	}
	e.submitErr = ""
	e.lastSubmitted, e.submittedOnce = p, true
	return true
}

// Run ticks Step every Interval until ctx is cancelled or the
// engine is closed, then neutralizes and closes both halves.
// One goroutine, bounded by the caller's context.
func (e *Engine) Run(ctx context.Context) {
	ticker := time.NewTicker(e.opts.Interval)
	defer ticker.Stop()
	defer e.Close()
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.done:
			return
		case now := <-ticker.C:
			e.Step(now)
		}
	}
}

// Close submits neutral first (never leave a stuck stick), then
// closes the virtual pad and the local source. Idempotent.
func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	close(e.done)
	if e.sink != nil {
		_ = e.sink.Submit(Neutral)
		_ = e.sink.Close()
	}
	if e.src != nil {
		_ = e.src.Close()
	}
	e.mu.Unlock()
}

// Status snapshots the plain-language controller state.
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := Status{
		LocalConnected: e.localConnected,
		LocalIndex:     -1,
		VirtualReady:   e.sink != nil,
		Stale:          e.stale,
		FramesSent:     e.framesSent,
		FramesReceived: e.framesReceived,
		SendErrors:     e.sendErrors,
		DelayApplied:   e.delayFrames(),
		FramesApplied:  e.framesApplied,
		AlignRepeats:   e.alignRepeats,
	}
	if e.src != nil {
		st.LocalIndex = e.src.Index()
	}
	var parts []string
	switch {
	case e.src == nil && e.opts.SourceError != "":
		parts = append(parts, e.opts.SourceError)
	case e.src == nil:
		parts = append(parts, "No local controller. Fix: plug in an Xbox/XInput pad before creating or joining the room.")
	case e.localErr != "":
		parts = append(parts, e.localErr)
	case !e.localConnected:
		parts = append(parts, "Your controller is not connected, so neutral inputs are being sent. Fix: plug it in (wired if possible); it is picked up automatically.")
	}
	switch {
	case e.sink == nil && e.opts.SinkError != "":
		parts = append(parts, e.opts.SinkError)
	case e.sink == nil:
		parts = append(parts, "Virtual pad unavailable, so your friend's inputs cannot reach PES yet. Fix: install ViGEmBus 1.22.0 separately (not included in the pescoop download), then reconnect the room.")
	case e.submitErr != "":
		parts = append(parts, e.submitErr)
	}
	if e.stale {
		parts = append(parts, "Your friend's inputs stopped, so their virtual pad was set to neutral (no stuck stick). Fix: check the connection; it resumes by itself when frames return.")
	}
	if len(parts) == 0 {
		parts = append(parts, "Controller ready: your pad plays locally and your friend's inputs feed the virtual Xbox 360 pad in PES.")
	}
	st.Message = strings.Join(parts, " ")
	return st
}
