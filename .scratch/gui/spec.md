# GUI spec — simple dashboard for non-technical friend

Grill decisions (staff + senior UX):
- Friend must never see a terminal. Double-click `pescoop.exe` = GUI opens.
- Single Go binary, embedded local web UI (stdlib net/http + embed,
  zero deps, cross-compiles Windows). No Electron (150MB), no Fyne/Wails
  (deps + cgo cross-compile pain). Browser is already on every PC.
- Bind 127.0.0.1 only. POSTs require a per-run token (CSRF guard).
- One screen, no navigation. Plain language, huge touch targets,
  dark football theme. The turn state is the hero: one giant button.
- First run (no config): setup form in GUI, no CLI init needed.
- CLI stays for Ali/power users; GUI is a second surface over same core.

Screens (single page, states):
1. Setup (first run): name, save folder, shared folder, Save button.
2. Dashboard: career status card (save files + hashes), giant turn
   button (Take the turn / Finish my turn / "X is playing" disabled),
   Backup button, Sync check, Doctor checklist, Parsec hint card,
   session checklist (before/during/after).

Out of scope: editing saves, launching PES, account system, remote access.
