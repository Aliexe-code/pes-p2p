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
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	pescoop "pescoop"
	"pescoop/internal/controller"
	"pescoop/internal/coop"
	"pescoop/internal/dllbridge"
	"pescoop/internal/dllinstall"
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
	netPending   bool   // room setup running in background
	netError     string // last room setup failure, plain language
	netGen       uint64 // bumped on start/stop; stale installs drop
	// Seams for tests: room setup can block on STUN/NAT/driver
	// IOCTLs, so handlers run these in a background goroutine.
	joinRoom    func(code, name string) (*netplay.Peer, error)
	createRoom  func(port int, stun, relay, name string) (*netplay.Peer, error)
	startBridge func(ctx context.Context, peer *netplay.Peer) *controller.Engine
	dllMu       sync.Mutex
	dll         *dllbridge.Listener
	dllErr      string
	gameDir     string
}

func New(configPath string) *Server {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// Never serve a known token: fail closed.
		panic("pescoop: cannot generate dashboard token: " + err.Error())
	}
	return &Server{configPath: configPath, token: hex.EncodeToString(b), now: time.Now,
		joinRoom: func(code, name string) (*netplay.Peer, error) {
			return netplay.Join(context.Background(), code, name)
		},
		createRoom: func(port int, stun, relay, name string) (*netplay.Peer, error) {
			opts := netplay.STUNOptions(stun)
			opts.RelayAddr = relay
			return netplay.CreateWithOptions(context.Background(), fmt.Sprintf(":%d", port), name, opts)
		},
		startBridge: controller.StartBridge,
	}
}

// Status is the dashboard state in plain language.
type Status struct {
	Configured     bool               `json:"configured"`
	Version        string             `json:"version"`
	Player         string             `json:"player,omitempty"`
	SaveDir        string             `json:"save_dir,omitempty"`
	SyncDir        string             `json:"sync_dir,omitempty"`
	Turn           string             `json:"turn,omitempty"`    // free | mine | theirs | stale
	Session        string             `json:"session,omitempty"` // plain-language session state
	LockOwner      string             `json:"lock_owner,omitempty"`
	LockSince      string             `json:"lock_since,omitempty"`
	Files          []FileInfo         `json:"files,omitempty"`
	Career         *CareerCard        `json:"career,omitempty"`
	Doctor         []coop.Check       `json:"doctor,omitempty"`
	Warnings       []string           `json:"setup_warnings,omitempty"`
	Netplay        *netplay.Stats     `json:"netplay,omitempty"`
	NetplayPending bool               `json:"netplay_pending,omitempty"`
	NetplayError   string             `json:"netplay_error,omitempty"`
	Controller     *controller.Status `json:"controller,omitempty"`
	DLL            *dllbridge.Status  `json:"dll,omitempty"`
	DLLInstall     string             `json:"dll_install,omitempty"`
	GameDir        string             `json:"game_dir,omitempty"`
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
	mux.HandleFunc("POST /api/netplay/create", s.guardNet(s.netplayCreate))
	mux.HandleFunc("POST /api/netplay/join", s.guardNet(s.netplayJoin))
	mux.HandleFunc("POST /api/netplay/stop", s.guardNet(s.netplayStop))
	mux.HandleFunc("POST /api/netplay/punch", s.guardNet(s.netplayPunch))
	mux.HandleFunc("POST /api/netplay/sync-start", s.guardNet(s.netplaySyncStart))
	mux.HandleFunc("POST /api/dll/install", s.guard(s.dllInstall(true)))
	mux.HandleFunc("POST /api/dll/restore", s.guard(s.dllInstall(false)))
	return s.recoverWrap(s.hostGuard(mux))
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
	log.Printf("pescoop dashboard serving on http://%s/ (keep the exe window open)", ln.Addr())
	srv := &http.Server{Handler: s.Handler(),
		ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second,
		ErrorLog: log.New(log.Writer(), "pescoop http: ", log.LstdFlags)}
	err = srv.Serve(ln)
	log.Printf("pescoop dashboard stopped: %v", err)
	return err
}

// guard serializes mutating handlers (session/lock/backup).
func (s *Server) guard(next http.HandlerFunc) http.HandlerFunc {
	return s.guardMode(next, true)
}

// guardNet is guard without the mutation lock: netplay setup runs
// async and must never wedge session/lock POSTs behind a slow
// NAT/driver call (that wedged fetch is the NetworkError bug).
func (s *Server) guardNet(next http.HandlerFunc) http.HandlerFunc {
	return s.guardMode(next, false)
}

func (s *Server) guardMode(next http.HandlerFunc, mutate bool) http.HandlerFunc {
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
		if mutate {
			s.mutateMu.Lock()
			defer s.mutateMu.Unlock()
		}
		next(w, r)
	}
}

// recoverWrap keeps the dashboard alive after a handler panic:
// log it, answer friendly JSON, keep serving. A dead server is
// what the browser reports as a raw NetworkError.
func (s *Server) recoverWrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("pescoop: recovered panic in %s %s: %v", r.Method, r.URL.Path, rec)
				writeJSON(w, 500, map[string]string{"error": "pescoop hit an internal problem but is still running. Fix: reload this page and try again; if it repeats, restart pescoop.exe and note what you clicked"})
			}
		}()
		next.ServeHTTP(w, r)
	})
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
	st.DLL = s.dllStatus()
	s.dllMu.Lock()
	st.GameDir = s.gameDir
	s.dllMu.Unlock()
	if st.GameDir != "" {
		st.DLLInstall = dllinstall.Check(st.GameDir).Message
	}
	st.Warnings, _ = coop.ValidateSetup(cfg)
	s.netMu.Lock()
	st.NetplayPending, st.NetplayError = s.netPending, s.netError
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
//
// Create/join are ASYNC: room setup can block for seconds (STUN)
// or indefinitely (ViGEmBus IOCTL wait on Windows), and a fetch
// hanging on that — then dying with the connection — is exactly
// the raw browser NetworkError Ali hit as guest. Handlers
// validate, start setup in the background, answer 202 at once;
// progress and friendly errors arrive via /api/status
// (netplay_pending / netplay_error), and panics are recovered
// and logged instead of killing the dashboard.
func (s *Server) netplayCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Port  int    `json:"port"`
		STUN  string `json:"stun"`  // "", "off", or host:port list
		Relay string `json:"relay"` // optional pescoop relay host:port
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
	log.Printf("pescoop: creating room (port %d) for %s", port, name)
	s.startRoomAsync("create", fmt.Sprintf("UDP port %d on this PC", port), func() (*netplay.Peer, error) {
		return s.createRoom(port, in.STUN, in.Relay, name)
	})
	writeJSON(w, 202, map[string]string{"message": "Creating room... this page updates by itself; the room code appears here in a few seconds."})
}

func (s *Server) netplayJoin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.Code) == "" {
		writeJSON(w, 400, map[string]string{"error": "Paste the room code your friend sent (it starts with PES-)."})
		return
	}
	if _, err := netplay.DecodeRoomCode(in.Code); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	name := "Player 2"
	if cfg, ok := s.config(); ok && cfg.Player != "" {
		name = cfg.Player
	}
	room, _ := netplay.DecodeRoomCode(in.Code)
	target := fmt.Sprintf("%s:%d (from room code)", room.IP, room.Port)
	log.Printf("pescoop: joining room as %s, target %s", name, target)
	s.startRoomAsync("join", target, func() (*netplay.Peer, error) {
		return s.joinRoom(in.Code, name)
	})
	writeJSON(w, 202, map[string]string{"message": "Joining... sending hello to your friend. This page updates by itself; keep your friend's room open."})
}

// startRoomAsync runs setup + bridge install in the background.
// A newer start/stop bumps netGen, so a slow stale setup is
// discarded and closed instead of replacing the current room.
func (s *Server) startRoomAsync(kind, target string, setup func() (*netplay.Peer, error)) {
	s.netMu.Lock()
	s.netGen++
	gen := s.netGen
	s.netPending, s.netError = true, ""
	s.netMu.Unlock()
	go func() {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("pescoop: recovered panic in netplay %s: %v", kind, rec)
				s.finishRoomAsync(gen, exactRoomError(kind, target, "room setup (internal)", fmt.Errorf("panic: %v", rec)))
			}
		}()
		peer, err := setup()
		if err != nil {
			log.Printf("pescoop: netplay %s failed target=%s: %v", kind, target, err)
			s.finishRoomAsync(gen, exactRoomError(kind, target, "room setup", err))
			return
		}
		if !s.installPeerGen(peer, gen) {
			log.Printf("pescoop: netplay %s finished late and was discarded (room changed meanwhile)", kind)
			return
		}
		log.Printf("pescoop: netplay %s ready: %s", kind, peer.Stats().Message)
		s.finishRoomAsync(gen, nil)
	}()
}

// exactRoomError formats every room failure with code, failed
// step, target, packet counts, likely cause and exact fix.
// Ali: errors must show exactly what the problem is; a generic
// browser NetworkError tells nobody anything.
func exactRoomError(kind, target, step string, err error) error {
	code := "JOIN_SETUP_FAILED"
	if kind == "create" {
		code = "CREATE_SETUP_FAILED"
	}
	cause := "the room could not be opened on this PC"
	fix := "restart pescoop.exe and try again; if the same code repeats, send Muse this whole message"
	msg := err.Error()
	switch {
	case strings.Contains(msg, "panic:"):
		cause = "pescoop crashed internally during setup (dashboard stayed alive)"
	case strings.Contains(msg, "could not open UDP"), strings.Contains(msg, "bind"):
		cause = "the UDP port is busy or blocked by Windows Firewall/antivirus"
		fix = "close other pescoop copies, allow pescoop.exe in Windows Firewall (UDP), then create/join again"
	case strings.Contains(msg, "could not reach"):
		cause = "your friend's PC did not accept the first hello (room closed, firewall, or NAT)"
		fix = "friend keeps the room open, both allow pescoop.exe in Windows Firewall, use the newest code; if packets stay 0, swap who creates the room or creator forwards UDP 27513"
	}
	detail := msg
	if i := strings.Index(detail, " Fix:"); i >= 0 {
		detail = detail[:i]
	}
	return fmt.Errorf("Error [%s] step=%s target=%s packets received=0 hellos sent=0 (setup failed before the connection started). Problem: %s. Likely cause: %s. Exact fix: %s.", code, step, target, detail, cause, fix)
}

func (s *Server) finishRoomAsync(gen uint64, err error) {
	s.netMu.Lock()
	defer s.netMu.Unlock()
	if gen != s.netGen {
		return
	}
	s.netPending = false
	if err != nil {
		s.netError = err.Error()
	}
}

// installPeer starts the controller bridge for a fresh peer and
// swaps it in, closing whatever room was running before. Bridge
// first (it opens the local pad before creating the virtual one),
// swap under lock, close the old room outside the lock.
func (s *Server) installPeerGen(peer *netplay.Peer, gen uint64) bool {
	// Stop the old room FIRST: starting the new bridge while the
	// old virtual pad exists lets the local-pad scan pick our own
	// virtual pad (feedback loop) and shifts PES player indices.
	s.netMu.Lock()
	oldPeer, oldEngine, oldCancel := s.peer, s.engine, s.engineCancel
	s.peer, s.engine, s.engineCancel = nil, nil, nil
	s.netMu.Unlock()
	stopRoom(oldPeer, oldEngine, oldCancel)
	ctx, cancel := context.WithCancel(context.Background())
	engine := s.startBridge(ctx, peer)
	s.netMu.Lock()
	if gen != s.netGen {
		s.netMu.Unlock()
		stopRoom(peer, engine, cancel)
		return false
	}
	s.peer, s.engine, s.engineCancel = peer, engine, cancel
	s.netMu.Unlock()
	return true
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

// netplayPunch: creator pastes joiner's punch code (simultaneous
// open) when hellos get 0 packets through NAT filtering.
func (s *Server) netplayPunch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.Code) == "" {
		writeJSON(w, 400, map[string]string{"error": "Paste the punch code from your friend's screen (it starts with PES-)."})
		return
	}
	s.netMu.Lock()
	peer := s.peer
	s.netMu.Unlock()
	if peer == nil {
		writeJSON(w, 409, map[string]string{"error": "Error [PUNCH_NO_ROOM] step=punch target=friend punch code. Problem: no room is open on this PC. Exact fix: create the room first, friend joins, then paste their punch code here."})
		return
	}
	if err := peer.PunchTo(in.Code); err != nil {
		writeJSON(w, 400, map[string]string{"error": "Error [PUNCH_BAD_CODE] step=punch target=friend punch code. Problem: " + err.Error()})
		return
	}
	log.Printf("pescoop: punching toward friend endpoint from punch code")
	writeJSON(w, 200, map[string]string{"message": "Punching toward your friend now (simultaneous open + predicted ports). Watch packets received; both keep rooms open."})
}

func (s *Server) netplayStop(w http.ResponseWriter, r *http.Request) {
	log.Printf("pescoop: disconnecting room")
	s.netMu.Lock()
	s.netGen++ // discard any room setup still running
	s.netPending, s.netError = false, ""
	peer, engine, cancel := s.peer, s.engine, s.engineCancel
	s.peer, s.engine, s.engineCancel = nil, nil, nil
	s.netMu.Unlock()
	stopRoom(peer, engine, cancel)
	writeJSON(w, 200, map[string]string{"message": "Disconnected. Virtual pad removed, your career save is untouched."})
}

// netplaySyncStart: creator-authoritative countdown (ADR-0002).
// Both dashboards count to the same epoch; both confirm kick-off
// at zero; engine frame numbering aligns at zero.
func (s *Server) netplaySyncStart(w http.ResponseWriter, r *http.Request) {
	s.netMu.Lock()
	peer, engine := s.peer, s.engine
	s.netMu.Unlock()
	if peer == nil {
		writeJSON(w, 409, map[string]string{"error": "Error [SYNC_NO_ROOM] step=sync-start. Problem: no room open. Exact fix: create room, friend joins and Connected shows, then Sync start."})
		return
	}
	epoch, start, err := peer.ScheduleSyncStart(3 * time.Second)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "Error [SYNC_START_FAILED] step=sync-start target=friend PC. Problem: " + err.Error()})
		return
	}
	if engine != nil {
		go func() {
			time.Sleep(time.Until(start))
			engine.Align()
		}()
	}
	log.Printf("pescoop: sync start epoch %d at %s", epoch, start.Format(time.RFC3339Nano))
	writeJSON(w, 200, map[string]string{"message": "Sync start sent. Both watch countdown, both confirm kick-off at GO. Same save, same team, side select done before countdown."})
}

// dllStatus lazily starts the loopback bridge listener once.
func (s *Server) dllStatus() *dllbridge.Status {
	s.dllMu.Lock()
	defer s.dllMu.Unlock()
	if s.dll == nil && s.dllErr == "" {
		l, err := dllbridge.Listen(dllbridge.DefaultAddr)
		if err != nil {
			s.dllErr = err.Error()
		} else {
			s.dll = l
			go l.Serve(context.Background())
		}
	}
	if s.dll == nil {
		return &dllbridge.Status{Message: "DLL bridge could not start: " + s.dllErr}
	}
	st := s.dll.Status()
	return &st
}

func (s *Server) dllInstall(install bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			GameDir string `json:"game_dir"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.GameDir == "" {
			writeJSON(w, 400, map[string]string{"error": "Game folder is empty. Fix: paste the folder containing pes2013.exe"})
			return
		}
		var err error
		if install {
			err = dllinstall.Install(in.GameDir, pescoop.ProxyDLL)
		} else {
			err = dllinstall.Restore(in.GameDir)
		}
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		s.dllMu.Lock()
		s.gameDir = in.GameDir
		s.dllMu.Unlock()
		msg := "DLL restored, original files back."
		if install {
			msg = "DLL installed. Close PES if open, start PES 2013, this card should show DLL connected with frame counting."
		}
		writeJSON(w, 200, map[string]string{"message": msg})
	}
}
