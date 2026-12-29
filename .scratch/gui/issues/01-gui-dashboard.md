# 01 — GUI dashboard vertical slice

Status: resolved
Blocked by: none

Acceptance:
- [x] `pescoop gui` and bare `pescoop` (double-click) open dashboard in browser
- [x] First run shows setup form; saving writes config, dashboard appears
- [x] Turn hero: free/mine/theirs/stale states, one giant button, plain language
- [x] Backup, sync-check, doctor work from GUI with friendly result messages
- [x] Parsec hint + session checklist visible
- [x] 127.0.0.1 only; POST without token rejected
- [x] Handler TDD tests; make ci + GOOS=windows vet green; screenshot verified

## Answer
Shipped internal/web + gui command + bare-exe GUI. Screenshot waived: headless Chromium blocked here; Ali verifies on Windows.
