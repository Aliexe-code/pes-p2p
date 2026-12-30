// Package app is the pescoop command-line surface.
package app

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	pescoop "pescoop"
	"pescoop/internal/controller"
	"pescoop/internal/coop"
	"pescoop/internal/dllinstall"
	"pescoop/internal/memscan"
	"pescoop/internal/netplay"
	"pescoop/internal/version"
	"pescoop/internal/web"
)

const usage = `pescoop - PES 2013 co-op Master League companion

Usage: pescoop [--config path] <command> [flags]

Commands:
  gui     [--port N] [--no-open]   open the dashboard (default with no command)
  init    --save-dir DIR --player NAME [--sync-dir DIR]
  setup   [edit --save-dir DIR --player NAME --sync-dir DIR | reset --yes]
          show, fix, or reset your setup (old setup is backed up)
  start   [--force]        Start session: backup, pull shared career, take turn
  finish  [--force]        Finish session: backup, push career, release turn
  lock    [--force]        take the turn (only one player plays the career)
  unlock  [--force]        release the turn after saving + syncing
  status                   who holds the turn, save files and hashes
  backup  [--label NAME]   dated copy of ML*.bin/FL*.bin/OPTION.bin/EDIT.bin with manifest
  sync-check --against DIR compare save hashes with another folder
  doctor                   check save dir, ViGEmBus, XInput, PES 2013
  netplay create [--port N] [--stun off|host:port,...] [--no-controller]
                                           create a direct P2P room, print code
  netplay join CODE [--seconds N] [--no-controller]
                                           join your friend's room (prints punch code)
  relay [--port N] [--seconds N]          run UDP relay for NAT-blocked rooms
                                           (on a reachable PC/VPS)
  controller status [--pad-index N]        check local pad + virtual pad (ViGEmBus)
  controller test [--seconds N]            mirror your pad onto the virtual pad
  inspect                  career files: size, age, hash, header (read-only)
  diff-saves A B           byte ranges that changed between two saves
  funds-scan FILE [MIN MAX] EXPERIMENTAL candidate money values (read-only)
  memscan snapshot OUT [--process pes2013.exe]  READ-ONLY PES memory snapshot
  memscan find FILE i32|f32 VALUE               candidate offsets in snapshot
  memscan narrow BEFORE AFTER i32|f32 OLD NEW   offsets that changed OLD->NEW
  dll install --game-dir DIR   install dinput8 proxy DLL into game folder
  dll restore --game-dir DIR   remove proxy, put original DLL back
  dll status --game-dir DIR    check DLL install state

Matches together: pescoop itself connects both games directly
(peer-to-peer UDP, room code, no streaming, no third-party app).
Same team: creator player 1, joiner player 2, inputs synced per
frame. Career between matches: this tool's lock + backups + your
synced folder.
`

// Run executes one command. It returns errors instead of exiting so
// it stays testable; main maps them to an exit code.
func Run(args []string, out io.Writer) error {
	configPath, rest, err := extractConfigFlag(args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		// Double-clicked the exe: friend never sees a terminal.
		return cmdGUI(configPath, nil, out)
	}
	cmd, cmdArgs := rest[0], rest[1:]
	switch cmd {
	case "version", "-version", "--version":
		fmt.Fprintf(out, "pescoop %s\n", version.Current())
		return nil
	case "gui":
		return cmdGUI(configPath, cmdArgs, out)
	case "init":
		return cmdInit(configPath, cmdArgs, out)
	case "setup":
		return cmdSetup(configPath, cmdArgs, out)
	case "netplay":
		return cmdNetplay(configPath, cmdArgs, out)
	case "relay":
		return cmdRelay(cmdArgs, out)
	case "controller":
		return cmdController(cmdArgs, out)
	case "diff-saves":
		return cmdDiffSaves(cmdArgs, out)
	case "funds-scan":
		return cmdFundsScan(cmdArgs, out)
	case "memscan":
		return cmdMemscan(cmdArgs, out)
	case "dll":
		return cmdDLL(cmdArgs, out)
	case "start", "finish", "lock", "unlock", "status", "backup", "sync-check", "doctor", "inspect":
		cfg, err := coop.LoadConfig(configPath)
		if err != nil {
			return err
		}
		switch cmd {
		case "start":
			return cmdSession(cfg, cmdArgs, out, true)
		case "finish":
			return cmdSession(cfg, cmdArgs, out, false)
		case "lock":
			return cmdLock(cfg, cmdArgs, out, true)
		case "unlock":
			return cmdLock(cfg, cmdArgs, out, false)
		case "status":
			return cmdStatus(cfg, out)
		case "backup":
			return cmdBackup(cfg, cmdArgs, out)
		case "sync-check":
			return cmdSyncCheck(cfg, cmdArgs, out)
		case "doctor":
			return cmdDoctor(cfg, out)
		case "inspect":
			return cmdInspect(cfg, out)
		}
	case "help", "-h", "--help":
		fmt.Fprint(out, usage)
		return nil
	}
	return fmt.Errorf("unknown command %q. Fix: run `pescoop help`, or double-click pescoop for the dashboard\n\n%s", cmd, usage)
}

func extractConfigFlag(args []string) (string, []string, error) {
	path, err := coop.DefaultConfigPath()
	if err != nil {
		return "", nil, err
	}
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--config" {
			if i+1 >= len(args) {
				return "", nil, fmt.Errorf("--config needs a path")
			}
			path = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i:]...)
		break
	}
	return path, rest, nil
}

func cmdInit(configPath string, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	saveDir := fs.String("save-dir", "", "PES 2013 save folder")
	player := fs.String("player", "", "your name (shown in the turn lock)")
	syncDir := fs.String("sync-dir", "", "shared folder both players see (default: save dir)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *saveDir == "" || *player == "" {
		return fmt.Errorf("setup needs your name and the save folder. Fix: pescoop init --player YourName --save-dir <PES save folder>, or just double-click pescoop for the setup form")
	}
	cfg := coop.Config{Player: *player, SaveDir: *saveDir, SyncDir: *syncDir}
	warnings, err := coop.ValidateSetup(cfg)
	if err != nil {
		return err
	}
	backup, err := coop.UpdateConfig(configPath, cfg, time.Now())
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "initialized for %s\n  save dir: %s\n  sync dir: %s\n  config:   %s\n",
		cfg.Player, cfg.SaveDir, firstNonEmpty(cfg.SyncDir, cfg.SaveDir), configPath)
	if backup != "" {
		fmt.Fprintf(out, "  old setup backup: %s\n", backup)
	}
	for _, w := range warnings {
		fmt.Fprintf(out, "Warning: %s\n", w)
	}
	return nil
}

// cmdSetup shows, edits, or resets the setup. Edit keeps fields you
// do not pass; reset needs --yes. Both back up the old config.
func cmdSetup(configPath string, args []string, out io.Writer) error {
	if len(args) == 0 {
		cfg, err := coop.LoadConfig(configPath)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "player: %s\nsave dir: %s\nsync dir: %s\nconfig: %s\nFix a wrong path: pescoop setup edit --save-dir <PES save folder>\nStart over: pescoop setup reset --yes\n",
			cfg.Player, cfg.SaveDir, cfg.SyncDir, configPath)
		if warnings, _ := coop.ValidateSetup(cfg); len(warnings) > 0 {
			for _, w := range warnings {
				fmt.Fprintf(out, "Warning: %s\n", w)
			}
		}
		return nil
	}
	switch args[0] {
	case "edit":
		cfg, err := coop.LoadConfig(configPath)
		if err != nil {
			return err
		}
		fs := flag.NewFlagSet("setup edit", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		saveDir := fs.String("save-dir", cfg.SaveDir, "PES 2013 save folder")
		player := fs.String("player", cfg.Player, "your name")
		syncDir := fs.String("sync-dir", cfg.SyncDir, "shared folder")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg.Player, cfg.SaveDir, cfg.SyncDir = *player, *saveDir, *syncDir
		warnings, err := coop.ValidateSetup(cfg)
		if err != nil {
			return fmt.Errorf("%w Nothing was changed.", err)
		}
		backup, err := coop.UpdateConfig(configPath, cfg, time.Now())
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "setup updated\n  save dir: %s\n  sync dir: %s\n  old setup backup: %s\n",
			cfg.SaveDir, cfg.SyncDir, backup)
		for _, w := range warnings {
			fmt.Fprintf(out, "Warning: %s\n", w)
		}
		return nil
	case "reset":
		fs := flag.NewFlagSet("setup reset", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		yes := fs.Bool("yes", false, "confirm reset")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if !*yes {
			return fmt.Errorf("reset was not confirmed, nothing was changed. Fix: pescoop setup reset --yes (your saves are not touched, the old setup is backed up)")
		}
		backup, err := coop.ResetConfig(configPath, time.Now())
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "setup reset. Run pescoop init or open the dashboard to set up again.\n  old setup backup: %s\n", backup)
		return nil
	}
	return fmt.Errorf("unknown setup command %q. Fix: pescoop setup, pescoop setup edit --save-dir <folder>, or pescoop setup reset --yes", args[0])
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func cmdLock(cfg coop.Config, args []string, out io.Writer, acquire bool) error {
	fs := flag.NewFlagSet("lock", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	force := fs.Bool("force", false, "override the other player's lock (only if they agreed)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if acquire {
		lk, err := coop.AcquireLockAs(cfg.SyncDir, cfg.Player, cfg.LockID(), time.Now(), *force)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "locked by %s at %s - the career is yours. Save in-game, wait for sync, then `pescoop unlock`.\n",
			lk.Owner, lk.AcquiredAt.Format(time.RFC3339))
		return nil
	}
	if err := coop.ReleaseLockAs(cfg.SyncDir, cfg.Player, cfg.LockID(), *force); err != nil {
		return err
	}
	fmt.Fprintln(out, "unlocked - your friend can take the turn now.")
	return nil
}

func cmdStatus(cfg coop.Config, out io.Writer) error {
	fmt.Fprintf(out, "player: %s\nsave dir: %s\nsync dir: %s\n", cfg.Player, cfg.SaveDir, cfg.SyncDir)
	lk, ok, err := coop.ReadLock(cfg.SyncDir)
	if err != nil {
		return err
	}
	switch {
	case !ok:
		fmt.Fprintln(out, "turn: unlocked")
	case lk.Stale(time.Now()):
		fmt.Fprintf(out, "turn: locked by %s since %s (STALE, takeover allowed)\n", lk.Owner, lk.AcquiredAt.Format(time.RFC3339))
	default:
		fmt.Fprintf(out, "turn: locked by %s since %s\n", lk.Owner, lk.AcquiredAt.Format(time.RFC3339))
	}
	manifest, err := coop.ManifestFor(cfg.SaveDir, time.Now())
	if err != nil {
		return err
	}
	if len(manifest.Files) == 0 {
		fmt.Fprintln(out, "save files: none (no ML*.bin/FL*.bin/OPTION.bin/EDIT.bin yet - create the Master League first)")
		return nil
	}
	for _, name := range sortedKeys(manifest.Files) {
		fmt.Fprintf(out, "  %s  sha256:%s\n", name, manifest.Files[name][:12])
	}
	return nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

func cmdBackup(cfg coop.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	label := fs.String("label", "", "optional label, e.g. before-derby")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dest, manifest, err := coop.Backup(cfg.SaveDir, filepath.Join(cfg.SyncDir, "backups"), *label, time.Now())
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "backup: %s (%d files)\n", dest, len(manifest.Files))
	return nil
}

func cmdSyncCheck(cfg coop.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("sync-check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	against := fs.String("against", "", "folder to compare save hashes against")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *against == "" {
		return fmt.Errorf("sync-check needs the folder to compare with. Fix: pescoop sync-check --against <shared folder>, or use Sync check in the dashboard")
	}
	diffs, err := coop.CompareDirs(cfg.SaveDir, *against)
	if err != nil {
		return err
	}
	if len(diffs) == 0 {
		fmt.Fprintln(out, "in sync: save files are identical")
		return nil
	}
	for _, d := range diffs {
		fmt.Fprintf(out, "  %s: %s\n", d.Name, d.Reason)
	}
	return fmt.Errorf("%d save file(s) differ from your friend. Fix: do not play yet - wait for Syncthing/Drive to finish syncing, then check again", len(diffs))
}

func cmdDoctor(cfg coop.Config, out io.Writer) error {
	failed := 0
	for _, c := range coop.Doctor(cfg) {
		mark := "ok  "
		if !c.OK {
			mark = "MISS"
			failed++
		}
		fmt.Fprintf(out, "[%s] %-20s %s\n", mark, c.Name, c.Detail)
	}
	if failed > 0 {
		fmt.Fprintf(out, "%d check(s) need attention. Direct netplay needs: PES 2013 (same patch both PCs), ViGEmBus driver (install 1.22.0 separately; not in the pescoop zip), XInput. No streaming apps.\n", failed)
	}
	return nil
}

// guiStarter is injectable for tests.
var guiStarter = func(configPath string, port int, open bool, out io.Writer) error {
	srv := web.New(configPath)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	return srv.ListenAndServe(addr, func(url string) {
		fmt.Fprintf(out, "pescoop dashboard: %s\nKeep this window open while you play. Ctrl+C to stop.\n", url)
		if open {
			openBrowser(url)
		}
	})
}

func cmdGUI(configPath string, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("gui", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	port := fs.Int("port", 0, "port (0 = free port)")
	noOpen := fs.Bool("no-open", false, "do not open the browser")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return guiStarter(configPath, *port, !*noOpen, out)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func cmdInspect(cfg coop.Config, out io.Writer) error {
	sum, err := coop.CareerSummaryFor(cfg, time.Now())
	if err != nil {
		return err
	}
	if len(sum.Saves) == 0 {
		fmt.Fprintln(out, "no career save yet. Fix: create the Master League in PES 2013 and save once.")
		return nil
	}
	for _, sv := range sum.Saves {
		fmt.Fprintf(out, "%s (%s) %s, saved %s, sha256:%s\n  header: %s\n",
			sv.Name, sv.Kind, coop.HumanSize(sv.Size), coop.HumanAge(sv.Age), sv.Hash[:12], sv.HeaderText)
		for _, w := range sv.Warnings {
			fmt.Fprintf(out, "  warning: %s\n", w)
		}
	}
	if sum.LastBackup != nil {
		fmt.Fprintf(out, "last backup: %s (%s)\n", sum.LastBackup.Name, coop.HumanAge(sum.LastBackup.Age))
	} else {
		fmt.Fprintln(out, "last backup: none yet. Fix: run `pescoop backup` before the next big match.")
	}
	fmt.Fprintf(out, "sync: %s - %s\n", sum.SyncState, sum.SyncMessage)
	return nil
}

func cmdDiffSaves(args []string, out io.Writer) error {
	if len(args) != 2 {
		return fmt.Errorf("diff-saves needs two save files. Fix: pescoop diff-saves before.bin after.bin (copies, never the live save)")
	}
	d, err := coop.DiffSaves(args[0], args[1])
	if err != nil {
		return err
	}
	if d.Same {
		fmt.Fprintln(out, "identical: no bytes changed")
		return nil
	}
	fmt.Fprintf(out, "%d byte(s) changed in %d range(s) (sizes %d -> %d)\n",
		d.ChangedBytes, len(d.Ranges), d.LeftSize, d.RightSize)
	for _, r := range d.Ranges {
		fmt.Fprintf(out, "  offset %d..%d (%d bytes)\n", r.Start, r.End, r.Length())
	}
	if d.Truncated {
		fmt.Fprintln(out, "  ... more ranges not shown (saves differ a lot; compare closer snapshots)")
	}
	return nil
}

func cmdFundsScan(args []string, out io.Writer) error {
	if len(args) < 1 || len(args) > 3 {
		return fmt.Errorf("funds-scan needs a save file. Fix: pescoop funds-scan ML01.bin [min max], e.g. pescoop funds-scan ML01.bin 1000000 500000000")
	}
	minV, maxV := uint32(1_000_000), uint32(500_000_000)
	if len(args) == 3 {
		lo, err1 := strconv.ParseUint(args[1], 10, 32)
		hi, err2 := strconv.ParseUint(args[2], 10, 32)
		if err1 != nil || err2 != nil {
			return fmt.Errorf("funds amounts must be plain numbers. Fix: pescoop funds-scan ML01.bin 1000000 500000000")
		}
		minV, maxV = uint32(lo), uint32(hi)
	}
	cands, err := coop.ScanFundsCandidates(args[0], minV, maxV, 50)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "EXPERIMENTAL: candidate money values only. Most are coincidence; a value is proven only when diff-saves before/after a known funds change isolates the same offset. Nothing was modified.")
	for _, c := range cands {
		fmt.Fprintf(out, "  offset %d: %d (%s-endian)\n", c.Offset, c.Value, c.Endian)
	}
	if len(cands) == 0 {
		fmt.Fprintln(out, "  none in that range. Fix: widen the range or check this is the Master League ML*.bin/FL*.bin file.")
	}
	return nil
}

func cmdSession(cfg coop.Config, args []string, out io.Writer, start bool) error {
	fs := flag.NewFlagSet("session", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	force := fs.Bool("force", false, "override a sync conflict (only if you both agreed)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var sum coop.SessionSummary
	var err error
	if start {
		sum, err = coop.StartSession(context.Background(), cfg, time.Now(), *force)
	} else {
		sum, err = coop.FinishSession(context.Background(), cfg, time.Now(), *force)
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(out, sum.Message)
	if sum.Backup != "" {
		fmt.Fprintf(out, "  backup: %s\n", sum.Backup)
	}
	for _, step := range sum.Checklist {
		fmt.Fprintf(out, "  %s\n", step)
	}
	return nil
}

// cmdNetplay is the CLI form of the GUI connect screen: create a
// room and print the code, or join with a code. By default the
// controller bridge runs too: your XInput pad is sent at 60Hz and
// your friend's frames feed the virtual Xbox 360 pad. Either half
// missing degrades to a plain-language status, not a failure.
// --no-controller sends neutral heartbeats instead (connection
// test only).
func cmdNetplay(configPath string, args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("netplay needs create or join. Fix: pescoop netplay create, or pescoop netplay join PES-CODE")
	}
	name := "Player"
	if cfg, err := coop.LoadConfig(configPath); err == nil && cfg.Player != "" {
		name = cfg.Player
	}
	ctx := context.Background()
	rest := args[1:]
	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("netplay create", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		port := fs.Int("port", netplay.DefaultPort, "UDP port")
		bind := fs.String("bind", "", "bind address IP (default all; use 127.0.0.1 for local test)")
		seconds := fs.Int("seconds", 0, "stop after N seconds (0 = until Ctrl+C)")
		stun := fs.String("stun", "", "STUN servers for public-address discovery: off, or comma-separated host:port list (default public servers; env PESCOOP_STUN_SERVERS)")
		relay := fs.String("relay", "", "relay host:port (pescoop relay) for NAT-blocked rooms")
		punch := fs.String("punch", "", "friend punch code (simultaneous open)")
		noController := fs.Bool("no-controller", false, "connection test only: no pad reading or virtual pad")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		opts := netplay.STUNOptions(*stun)
		opts.RelayAddr = *relay
		peer, err := netplay.CreateWithOptions(ctx, fmt.Sprintf("%s:%d", *bind, *port), name, opts)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Room created. Send your friend this code:\n%s\n%s\n", peer.RoomCode(), peer.Stats().Message)
		if *punch != "" {
			if err := peer.PunchTo(*punch); err != nil {
				peer.Close()
				return err
			}
			fmt.Fprintln(out, "Punching toward your friend (simultaneous open).")
		}
		return netplaySession(peer, *seconds, *noController, out)
	case "join":
		if len(rest) == 0 {
			return fmt.Errorf("join needs the room code. Fix: pescoop netplay join PES-CODE")
		}
		code := rest[0]
		fs := flag.NewFlagSet("netplay join", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		seconds := fs.Int("seconds", 0, "stop after N seconds (0 = until Ctrl+C)")
		noController := fs.Bool("no-controller", false, "connection test only: no pad reading or virtual pad")
		if err := fs.Parse(rest[1:]); err != nil {
			return err
		}
		peer, err := netplay.Join(ctx, code, name)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, "Joining room…")
		if pc := peer.PunchCode(); pc != "" {
			fmt.Fprintf(out, "Your punch code (send to creator if packets stay 0):\n%s\n", pc)
		}
		return netplaySession(peer, *seconds, *noController, out)
	}
	return fmt.Errorf("unknown netplay command %q. Fix: pescoop netplay create, or pescoop netplay join PES-CODE", args[0])
}

// netplaySession runs the controller bridge (unless opted out)
// beside the peer until the deadline, printing status changes.
// Shutdown order: bridge first (virtual pad neutral + unplug),
// then the peer.
func netplaySession(peer *netplay.Peer, seconds int, noController bool, out io.Writer) error {
	// Ctrl+C must run the neutral+unplug shutdown, not kill us.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	var engine *controller.Engine
	if !noController {
		engine = controller.StartBridge(ctx, peer)
		fmt.Fprintln(out, engine.Status().Message)
	}
	err := netplayLoop(ctx, peer, engine, seconds, out)
	cancel()
	if engine != nil {
		engine.Close()
	}
	peer.Close()
	return err
}

func netplayLoop(ctx context.Context, peer *netplay.Peer, engine *controller.Engine, seconds int, out io.Writer) error {
	deadline := time.Time{}
	if seconds > 0 {
		deadline = time.Now().Add(time.Duration(seconds) * time.Second)
	}
	var seq uint32
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	lastMsg, lastCtrlMsg := "", ""
	for {
		select {
		case <-ctx.Done():
			fmt.Fprintln(out, "Stopping: virtual pad neutral and unplugged.")
			return nil
		case <-tick.C:
		}
		if engine == nil {
			seq++
			_ = peer.SendFrame(netplay.Frame{Seq: seq, At: time.Now()})
		}
		st := peer.Stats()
		if st.Message != lastMsg {
			fmt.Fprintln(out, st.Message)
			lastMsg = st.Message
		}
		if engine != nil {
			if msg := engine.Status().Message; msg != lastCtrlMsg {
				fmt.Fprintln(out, msg)
				lastCtrlMsg = msg
			}
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			fmt.Fprintf(out, "Done. ping %.1f ms, jitter %.1f ms, delay %d frames, redundancy %d, inputs in %d out %d.\n",
				st.PingMS, st.JitterMS, st.DelayFrames, st.Redundancy, st.FramesIn, st.FramesOut)
			if engine != nil {
				cs := engine.Status()
				fmt.Fprintf(out, "Controller: local pad connected=%v (slot %d), virtual pad ready=%v, frames sent %d received %d. %s\n",
					cs.LocalConnected, cs.LocalIndex, cs.VirtualReady, cs.FramesSent, cs.FramesReceived, cs.Message)
			}
			return nil
		}
	}
}

// cmdRelay runs the UDP relay fallback on a reachable host.
func cmdRelay(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("relay", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	port := fs.Int("port", netplay.DefaultRelayPort, "UDP port")
	seconds := fs.Int("seconds", 0, "stop after N seconds (0 = until Ctrl+C)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	relay, err := netplay.StartRelay(ctx, fmt.Sprintf(":%d", *port))
	if err != nil {
		return err
	}
	defer relay.Close()
	fmt.Fprintln(out, relay.Stats().Message)
	fmt.Fprintf(out, "Creator enters this relay address (this PC's public IP:%d) in pescoop, then sends the PESR- code to the friend. Allow UDP %d in the firewall / forward it on this router.\n", *port, *port)
	deadline := time.Time{}
	if *seconds > 0 {
		deadline = time.Now().Add(time.Duration(*seconds) * time.Second)
	}
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			fmt.Fprintln(out, "Relay stopped.")
			return nil
		case <-tick.C:
			fmt.Fprintln(out, relay.Stats().Message)
			if !deadline.IsZero() && time.Now().After(deadline) {
				return nil
			}
		}
	}
}

// cmdController is the pad check: status probes both halves, test
// mirrors your real pad onto the virtual pad so injection can be
// verified in joy.cpl / PES controller settings without a friend.
func cmdController(args []string, out io.Writer) error {
	sub := "status"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("controller", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	padIndex := fs.Int("pad-index", -1, "XInput slot 0-3 (default: first connected pad)")
	seconds := fs.Int("seconds", 15, "test duration in seconds")
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch sub {
	case "status":
		return controllerStatus(*padIndex, out)
	case "test":
		return controllerTest(*padIndex, *seconds, out)
	}
	return fmt.Errorf("unknown controller command %q. Fix: pescoop controller status, or pescoop controller test", sub)
}

func controllerStatus(padIndex int, out io.Writer) error {
	var firstErr error
	// Local first, before the virtual pad exists, so the scan
	// cannot mistake our own virtual pad for the real one.
	src, err := controller.OpenLocal(padIndex)
	if err != nil {
		fmt.Fprintf(out, "[MISS] local pad    %s\n", err)
		firstErr = err
	} else {
		_, connected, _ := src.Poll()
		fmt.Fprintf(out, "[ok  ] local pad    XInput slot %d, connected=%v\n", src.Index(), connected)
		src.Close()
	}
	sink, err := controller.OpenVirtual()
	if err != nil {
		fmt.Fprintf(out, "[MISS] virtual pad  %s\n", err)
		if firstErr == nil {
			firstErr = err
		}
	} else {
		fmt.Fprintln(out, "[ok  ] virtual pad  Xbox 360 pad created via ViGEmBus and removed again (neutral). PES should see it during a room; check joy.cpl with `pescoop controller test`.")
		sink.Close()
	}
	return firstErr
}

func controllerTest(padIndex, seconds int, out io.Writer) error {
	if seconds <= 0 {
		seconds = 15
	}
	src, err := controller.OpenLocal(padIndex)
	if err != nil {
		return err
	}
	defer src.Close()
	sink, err := controller.OpenVirtual()
	if err != nil {
		return err
	}
	defer sink.Close() // neutral + unplug, never a stuck stick
	fmt.Fprintf(out, "Mirroring your pad (XInput slot %d) onto the virtual Xbox 360 pad for %ds.\n", src.Index(), seconds)
	fmt.Fprintln(out, "Open joy.cpl (or PES 2013 controller settings): the virtual pad should move exactly with your real pad. Ctrl+C stops early.")
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	tick := time.NewTicker(controller.FrameInterval)
	defer tick.Stop()
	wasConnected := true
	for now := range tick.C {
		pad, connected, err := src.Poll()
		if err != nil {
			return err
		}
		if connected != wasConnected {
			if connected {
				fmt.Fprintln(out, "Pad reconnected.")
			} else {
				fmt.Fprintln(out, "Pad disconnected: virtual pad set to neutral. Fix: plug it back in.")
			}
			wasConnected = connected
		}
		if !connected {
			pad = controller.Neutral
		}
		if err := sink.Submit(pad); err != nil {
			return err
		}
		if now.After(deadline) {
			fmt.Fprintln(out, "Done. Virtual pad removed (neutral). If it mirrored your pad, injection works on this PC.")
			return nil
		}
	}
	return nil
}

// cmdMemscan: read-only PES memory research (ADR-0002). Never writes
// to the game; snapshots are files the player can send for analysis.
func cmdMemscan(args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("memscan needs a step. Fix: pescoop memscan snapshot before.bin (in match), change one thing (goal/minute), pescoop memscan snapshot after.bin, then pescoop memscan narrow before.bin after.bin i32 0 1")
	}
	switch args[0] {
	case "snapshot":
		if len(args) < 2 {
			return fmt.Errorf("memscan snapshot needs an output file. Fix: pescoop memscan snapshot before.bin")
		}
		proc := "pes2013.exe"
		for i := 2; i+1 < len(args); i++ {
			if args[i] == "--process" {
				proc = args[i+1]
			}
		}
		base, data, err := memscan.SnapshotProcess(proc)
		if err != nil {
			return err
		}
		if err := os.WriteFile(args[1], data, 0o600); err != nil {
			return fmt.Errorf("cannot write snapshot %s (%v). Fix: pick a folder you can write", args[1], err)
		}
		fmt.Fprintf(out, "snapshot %s: %d bytes, module base 0x%x, read-only (game untouched). Change ONE thing in game, snapshot again, then narrow.\n", args[1], len(data), base)
		return nil
	case "find":
		if len(args) != 4 {
			return fmt.Errorf("memscan find needs FILE TYPE VALUE. Fix: pescoop memscan find before.bin i32 0")
		}
		kind, err := memscan.ParseKind(args[2])
		if err != nil {
			return err
		}
		v, err := strconv.ParseFloat(args[3], 64)
		if err != nil {
			return fmt.Errorf("value must be a number. Fix: pescoop memscan find before.bin i32 0")
		}
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		offs := memscan.Find(data, kind, v)
		fmt.Fprintf(out, "%d candidate offset(s) for %s %v (most are coincidence; narrow with a changed snapshot):\n", len(offs), kind, v)
		for i, o := range offs {
			if i >= 50 {
				fmt.Fprintf(out, "  ... and %d more\n", len(offs)-50)
				break
			}
			fmt.Fprintf(out, "  offset %d (0x%x)\n", o, o)
		}
		return nil
	case "narrow":
		if len(args) != 6 {
			return fmt.Errorf("memscan narrow needs BEFORE AFTER TYPE OLD NEW. Fix: pescoop memscan narrow before.bin after.bin i32 0 1")
		}
		kind, err := memscan.ParseKind(args[3])
		if err != nil {
			return err
		}
		oldV, e1 := strconv.ParseFloat(args[4], 64)
		newV, e2 := strconv.ParseFloat(args[5], 64)
		if e1 != nil || e2 != nil {
			return fmt.Errorf("old/new must be numbers. Fix: pescoop memscan narrow before.bin after.bin i32 0 1")
		}
		before, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		after, err := os.ReadFile(args[2])
		if err != nil {
			return err
		}
		got := memscan.Narrow(before, after, memscan.Find(before, kind, oldV), kind, oldV, newV)
		fmt.Fprintf(out, "%d offset(s) changed %v -> %v (%d cells changed total):\n", len(got), oldV, newV, memscan.ChangedCount(before, after))
		for _, o := range got {
			fmt.Fprintf(out, "  offset %d (0x%x)  <-- candidate live-state address (module base + offset)\n", o, o)
		}
		if len(got) == 0 {
			fmt.Fprintln(out, "  none. Fix: snapshots must be same match, only the target value changed; try clock i32 seconds or score again after a goal.")
		}
		return nil
	}
	return fmt.Errorf("unknown memscan step %q. Fix: snapshot, find, or narrow", args[0])
}

func cmdDLL(args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("dll needs a step. Fix: pescoop dll install --game-dir <folder with pes2013.exe>")
	}
	fs := flag.NewFlagSet("dll", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	gameDir := fs.String("game-dir", "", "")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *gameDir == "" {
		return fmt.Errorf("dll %s needs --game-dir. Fix: pescoop dll %s --game-dir <folder with pes2013.exe>", args[0], args[0])
	}
	switch args[0] {
	case "install":
		if err := dllinstall.Install(*gameDir, pescoop.ProxyDLL); err != nil {
			return err
		}
		fmt.Fprintf(out, "DLL installed in %s. Start PES 2013; dashboard DLL card should show Connected with frame counting. Log: pescoop_dll.log in game folder.\n", *gameDir)
	case "restore":
		if err := dllinstall.Restore(*gameDir); err != nil {
			return err
		}
		fmt.Fprintf(out, "DLL removed from %s, original files restored.\n", *gameDir)
	case "status":
		fmt.Fprintln(out, dllinstall.Check(*gameDir).Message)
	default:
		return fmt.Errorf("unknown dll step %q. Fix: install, restore, or status", args[0])
	}
	return nil
}
