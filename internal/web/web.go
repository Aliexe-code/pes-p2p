// Package web is the pescoop GUI surface: an embedded single-page
// dashboard served on 127.0.0.1 only. Same core as the CLI; the
// friend never sees a terminal. POSTs need a per-run token so other
// local web pages cannot drive the tool (CSRF guard).
package web

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"pescoop/internal/controller"
	"pescoop/internal/coop"
	"pescoop/internal/netplay"
	"pescoop/internal/version"
)

//go:embed static/index.html
var indexHTML string

type Server struct {
	configPath   string
	token        string
	now          func() time.Time
	netMu        sync.Mutex
	mutateMu     sync.Mutex // serializes session/lock/backup/init
	peer         *netplay.Peer
	engine       *controller.Engine
	engineCancel context.CancelFunc
}

func New(configPath string) *Server {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// Never serve a known token: fail closed.
		panic("pescoop: cannot generate dashboard token: " + err.Error())
	}
	return &Server{configPath: configPath, token: hex.EncodeToString(b), now: time.Now}
}

// Status is the dashboard state in plain language.
type Status struct {
	Configured bool               `json:"configured"`
	Version    string             `json:"version"`
	Player     string             `json:"player,omitempty"`
	SaveDir    string             `json:"save_dir,omitempty"`
	SyncDir    string             `json:"sync_dir,omitempty"`
	Turn       string             `json:"turn,omitempty"`    // free | mine | theirs | stale
	Session    string             `json:"session,omitempty"` // plain-language session state
	LockOwner  string             `json:"lock_owner,omitempty"`
	LockSince  string             `json:"lock_since,omitempty"`
	Files      []FileInfo         `json:"files,omitempty"`
	Career     *CareerCard        `json:"career,omitempty"`
	Doctor     []coop.Check       `json:"doctor,omitempty"`
	Warnings   []string           `json:"setup_warnings,omitempty"`
	Netplay    *netplay.Stats     `json:"netplay,omitempty"`
	Controller *controller.Status `json:"controller,omitempty"`
}

// CareerCard is the save-intelligence card in plain language.
type CareerCard struct {
	Saves       []CareerFile `json:"saves"`
	LastBackup  string       `json:"last_backup"`
	SyncState   string       `json:"sync_state"`
	SyncMessage string       `json:"sync_message"`
}

type CareerFile struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Size     string   `json:"size"`
	Age      string   `json:"age"`
	Hash     string   `json:"hash"`
	Warnings []string `json:"warnings,omitempty"`
}

type FileInfo struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.dashboard)
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("POST /api/init", s.guard(s.init))
	mux.HandleFunc("POST /api/setup/update", s.guard(s.setupUpdate))
	mux.HandleFunc("POST /api/setup/reset", s.guard(s.setupReset))
	mux.HandleFunc("POST /api/session/start", s.guard(s.session(true)))
	mux.HandleFunc("POST /api/session/finish", s.guard(s.session(false)))
	mux.HandleFunc("POST /api/lock", s.guard(s.lock(true)))
	mux.HandleFunc("POST /api/unlock", s.guard(s.lock(false)))
	mux.HandleFunc("POST /api/backup", s.guard(s.backup))
	mux.HandleFunc("POST /api/sync-check", s.guard(s.syncCheck))
	mux.HandleFunc("POST /api/netplay/create", s.guard(s.netplayCreate))
	mux.HandleFunc("POST /api/netplay/join", s.guard(s.netplayJoin))
	mux.HandleFunc("POST /api/netplay/stop", s.guard(s.netplayStop))
	return s.hostGuard(mux)
}

// hostGuard stops DNS rebinding: the dashboard token is in the
// page, so only loopback Host names may ever read it. A rebound
// evil hostname arrives with its own Host and is refused.
func (s *Server) hostGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			writeJSON(w, 403, map[string]string{"error": "pescoop dashboard is local only. Fix: open it via the address pescoop printed (127.0.0.1)"})
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'")
		next.ServeHTTP(w, r)
	})
}

// ListenAndServe binds loopback only and serves until error.
// addr may be "127.0.0.1:0" for a free port; onReady gets the URL.
func (s *Server) ListenAndServe(addr string, onReady func(url string)) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || (host != "127.0.0.1" && host != "localhost" && host != "::1") {
		return fmt.Errorf("dashboard must bind loopback only, not %q. Fix: use 127.0.0.1", addr)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	if onReady != nil {
		onReady("http://" + ln.Addr().String() + "/")
	}
	srv := &http.Server{Handler: s.Handler(),
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	return srv.Serve(ln)
}

func (s *Server) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Pescoop-Token")), []byte(s.token)) != 1 {
			writeJSON(w, 403, map[string]string{"error": "bad token - reload the dashboard"})
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			h := u.Hostname()
			if err != nil || (h != "127.0.0.1" && h != "localhost" && h != "::1") {
				writeJSON(w, 403, map[string]string{"error": "foreign origin refused. Fix: use the dashboard pescoop opened"})
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		s.mutateMu.Lock()
		defer s.mutateMu.Unlock()
		next(w, r)
	}
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, strings.Replace(indexHTML, "__TOKEN__", s.token, 1))
}

func (s *Server) config() (coop.Config, bool) {
	cfg, err := coop.LoadConfig(s.configPath)
	return cfg, err == nil
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.config()
	if !ok {
		writeJSON(w, 200, Status{Configured: false, Version: version.Current()})
		return
	}
	st := Status{Configured: true, Version: version.Current(), Player: cfg.Player, SaveDir: cfg.SaveDir, SyncDir: cfg.SyncDir, Turn: "free"}
	lockErr := ""
	if lk, held, err := coop.ReadLock(cfg.SyncDir); err != nil {
		lockErr = err.Error()
		st.Turn = "error"
	} else if held {
		st.LockOwner = lk.Owner
		st.LockSince = lk.AcquiredAt.Format("15:04, 2 Jan")
		switch {
		case lk.Stale(s.now()):
			st.Turn = "stale"
		case lk.IsOwner(cfg.LockID()):
			st.Turn = "mine"
		default:
			st.Turn = "theirs"
		}
	}
	if m, err := coop.ManifestFor(cfg.SaveDir, s.now()); err == nil {
		names := make([]string, 0, len(m.Files))
		for n := range m.Files {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			st.Files = append(st.Files, FileInfo{n, m.Files[n][:12]})
		}
	}
	if sum, err := coop.CareerSummaryFor(cfg, s.now()); err == nil {
		card := &CareerCard{SyncState: sum.SyncState, SyncMessage: sum.SyncMessage,
			LastBackup: "none yet — back up before the next big match"}
		if sum.LastBackup != nil {
			card.LastBackup = sum.LastBackup.Name + " (" + coop.HumanAge(sum.LastBackup.Age) + ")"
		}
		for _, sv := range sum.Saves {
			card.Saves = append(card.Saves, CareerFile{sv.Name, sv.Kind,
				coop.HumanSize(sv.Size), coop.HumanAge(sv.Age), sv.Hash[:12], sv.Warnings})
		}
		st.Career = card
	}
	switch st.Turn {
	case "error":
		st.Session = "Turn lock problem: " + lockErr
	case "mine":
		st.Session = "Your session is running since " + st.LockSince + ". Save in-game, close PES, then Finish session."
	case "theirs":
		st.Session = st.LockOwner + " is in a session since " + st.LockSince + ". Wait for them to Finish session."
	case "stale":
		st.Session = st.LockOwner + " forgot to Finish session (since " + st.LockSince + "). You can start and take over."
	default:
		st.Session = "No session running. Press Start session and the latest career is pulled for you."
	}
	st.Doctor = coop.Doctor(cfg)
	st.Warnings, _ = coop.ValidateSetup(cfg)
	s.netMu.Lock()
	if s.peer != nil {
		stats := s.peer.Stats()
		st.Netplay = &stats
	}
	if s.engine != nil {
		cs := s.engine.Status()
		st.Controller = &cs
	}
	s.netMu.Unlock()
	writeJSON(w, 200, st)
}

type setupInput struct {
	Player  string `json:"player"`
	SaveDir string `json:"save_dir"`
	SyncDir string `json:"sync_dir"`
}

func (in setupInput) config() coop.Config {
	return coop.Config{Player: in.Player, SaveDir: in.SaveDir, SyncDir: in.SyncDir}
}

func (s *Server) init(w http.ResponseWriter, r *http.Request) {
	var in setupInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, 400, map[string]string{"error": "Your name and the save folder are both needed."})
		return
	}
	warnings, err := coop.ValidateSetup(in.config())
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	if err := coop.SaveConfig(s.configPath, in.config()); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	msg := "All set, " + in.Player + "."
	if len(warnings) > 0 {
		msg += " Warning: " + warnings[0]
	}
	writeJSON(w, 200, map[string]string{"message": msg})
}

// setupUpdate fixes a wrong name/path without starting over. The
// old setup is backed up and the install ID (lock identity) kept.
func (s *Server) setupUpdate(w http.ResponseWriter, r *http.Request) {
	var in setupInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, 400, map[string]string{"error": "Your name and the save folder are both needed."})
		return
	}
	warnings, err := coop.ValidateSetup(in.config())
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error() + " Nothing was changed."})
		return
	}
	backup, err := coop.UpdateConfig(s.configPath, in.config(), s.now())
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	msg := "Setup updated. Old setup backup: " + backup
	if len(warnings) > 0 {
		msg += " Warning: " + warnings[0]
	}
	writeJSON(w, 200, map[string]string{"message": msg})
}

// setupReset clears the setup so the form shows again. Needs an
// explicit confirm; saves and the shared folder are not touched.
func (s *Server) setupReset(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm bool `json:"confirm"`
	}
	json.NewDecoder(r.Body).Decode(&in)
	if !in.Confirm {
		writeJSON(w, 400, map[string]string{"error": "Reset was not confirmed, nothing was changed."})
		return
	}
	backup, err := coop.ResetConfig(s.configPath, s.now())
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]string{"message": "Setup reset. Fill the form again. Old setup backup: " + backup + ". Your saves were not touched."})
}

func (s *Server) lock(acquire bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, ok := s.config()
		if !ok {
			writeJSON(w, 400, map[string]string{"error": "Set up first."})
			return
		}
		if acquire {
			if _, err := coop.AcquireLockAs(cfg.SyncDir, cfg.Player, cfg.LockID(), s.now(), false); err != nil {
				writeJSON(w, 409, map[string]string{"error": "Your friend is playing right now. Wait for them to finish, or ask them to release the turn."})
				return
			}
			writeJSON(w, 200, map[string]string{"message": "The career is yours. Play, save in-game, wait for sync, then Finish my turn."})
			return
		}
		if err := coop.ReleaseLockAs(cfg.SyncDir, cfg.Player, cfg.LockID(), false); err != nil {
			writeJSON(w, 409, map[string]string{"error": "Only the player who took the turn can finish it."})
			return
		}
		writeJSON(w, 200, map[string]string{"message": "Turn finished. Your friend can play now."})
	}
}

func (s *Server) backup(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.config()
	if !ok {
		writeJSON(w, 400, map[string]string{"error": "Set up first."})
		return
	}
	var in struct {
		Label string `json:"label"`
	}
	json.NewDecoder(r.Body).Decode(&in)
	dest, m, err := coop.Backup(cfg.SaveDir, filepath.Join(cfg.SyncDir, "backups"), in.Label, s.now())
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "Backup failed: " + err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"message": fmt.Sprintf("Backup saved (%d files). You can relax.", len(m.Files)),
		"path":    dest,
	})
}

func (s *Server) syncCheck(w http.ResponseWriter, r *http.Request) {
	cfg, ok := s.config()
	if !ok {
		writeJSON(w, 400, map[string]string{"error": "Set up first."})
		return
	}
	var in struct {
		Against string `json:"against"`
	}
	json.NewDecoder(r.Body).Decode(&in)
	_ = in // caller-supplied paths are ignored: compare only the shared folder
	diffs, err := coop.CompareDirs(cfg.SaveDir, cfg.SyncDir)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "Could not compare: " + err.Error()})
		return
	}
	msg := "In sync. Your career matches the shared folder."
	if len(diffs) > 0 {
		msg = "Not in sync yet. Wait for syncing to finish before playing."
	}
	writeJSON(w, 200, map[string]any{"in_sync": len(diffs) == 0, "diffs": diffs, "message": msg})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) session(start bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, ok := s.config()
		if !ok {
			writeJSON(w, 400, map[string]string{"error": "Set up first, then Start session."})
			return
		}
		var in struct {
			Force bool `json:"force"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		var sum coop.SessionSummary
		var err error
		// Detach from the request: closing the browser mid-copy
		// must not tear a session half-way.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Minute)
		defer cancel()
		if start {
			sum, err = coop.StartSession(ctx, cfg, s.now(), in.Force)
		} else {
			sum, err = coop.FinishSession(ctx, cfg, s.now(), in.Force)
		}
		if err != nil {
			writeJSON(w, 409, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, sum)
	}
}

// Netplay handlers: direct P2P room between the two pescoop apps.
// No streaming, no third-party service.
func (s *Server) netplayCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Port int    `json:"port"`
		STUN string `json:"stun"` // "", "off", or host:port list
	}
	json.NewDecoder(r.Body).Decode(&in)
	port := in.Port
	if port == 0 {
		port = netplay.DefaultPort
	}
	name := "Player 1"
	if cfg, ok := s.config(); ok && cfg.Player != "" {
		name = cfg.Player
	}
	peer, err := netplay.CreateWithOptions(context.Background(), fmt.Sprintf(":%d", port), name, netplay.STUNOptions(in.STUN))
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	engine := s.installPeer(peer)
	stats := peer.Stats()
	writeJSON(w, 200, map[string]any{"message": stats.Message + " Code: " + stats.RoomCode + " " + engine.Status().Message, "netplay": stats})
}

func (s *Server) netplayJoin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.Code) == "" {
		writeJSON(w, 400, map[string]string{"error": "Paste the room code your friend sent (it starts with PES-)."})
		return
	}
	name := "Player 2"
	if cfg, ok := s.config(); ok && cfg.Player != "" {
		name = cfg.Player
	}
	peer, err := netplay.Join(context.Background(), in.Code, name)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	engine := s.installPeer(peer)
	stats := peer.Stats()
	writeJSON(w, 200, map[string]any{"message": stats.Message + " " + engine.Status().Message, "netplay": stats})
}

// installPeer starts the controller bridge for a fresh peer and
// swaps it in, closing whatever room was running before. Bridge
// first (it opens the local pad before creating the virtual one),
// swap under lock, close the old room outside the lock.
func (s *Server) installPeer(peer *netplay.Peer) *controller.Engine {
	// Stop the old room FIRST: starting the new bridge while the
	// old virtual pad exists lets the local-pad scan pick our own
	// virtual pad (feedback loop) and shifts PES player indices.
	s.netMu.Lock()
	oldPeer, oldEngine, oldCancel := s.peer, s.engine, s.engineCancel
	s.peer, s.engine, s.engineCancel = nil, nil, nil
	s.netMu.Unlock()
	stopRoom(oldPeer, oldEngine, oldCancel)
	ctx, cancel := context.WithCancel(context.Background())
	engine := controller.StartBridge(ctx, peer)
	s.netMu.Lock()
	s.peer, s.engine, s.engineCancel = peer, engine, cancel
	s.netMu.Unlock()
	return engine
}

// stopRoom shuts a room down in safe order: bridge first (virtual
// pad neutral + unplug), then the peer.
func stopRoom(peer *netplay.Peer, engine *controller.Engine, cancel context.CancelFunc) {
	if cancel != nil {
		cancel()
	}
	if engine != nil {
		engine.Close()
	}
	if peer != nil {
		peer.Close()
	}
}

func (s *Server) netplayStop(w http.ResponseWriter, r *http.Request) {
	s.netMu.Lock()
	peer, engine, cancel := s.peer, s.engine, s.engineCancel
	s.peer, s.engine, s.engineCancel = nil, nil, nil
	s.netMu.Unlock()
	stopRoom(peer, engine, cancel)
	writeJSON(w, 200, map[string]string{"message": "Disconnected. Virtual pad removed, your career save is untouched."})
}
