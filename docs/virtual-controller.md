# Virtual controller injection design (Windows)

Goal: PES 2013 on each PC sees two pads — your real pad (P1 or P2)
and a virtual pad carrying your friend's synced inputs.

## How PES reads pads
PES 2013 (PC) reads controllers through XInput/DirectInput. XInput
only recognises XUSB (Xbox) devices. A virtual Xbox 360 pad
therefore appears to PES exactly like real hardware.

## ViGEmBus (chosen)
- Kernel driver presenting a virtual Xbox 360 (or DS4) USB device;
  games read it through XInput as genuine hardware.
- Upstream retired Nov 2023; final release 1.22.0 remains signed
  and loads on current Windows 10/11. No successor shipped.
  Accepted risk (ADR-0001): bundle 1.22.0 in our installer with a
  clear consent screen; doctor checks
  `C:\Windows\System32\drivers\ViGEmBus.sys`.
- Client side: talk to the bus device via IOCTLs (ViGEmClient
  protocol) from Go with `golang.org/x/sys/windows` or raw
  syscall — no cgo, keeps single static binary. Submit the 12-byte
  XUSB report (buttons, triggers, sticks) per frame; our PadState
  is already exactly that layout.
- Safety: on disconnect, timeout (>500ms no frames), or app exit,
  submit a neutral report first, then remove the virtual pad.
  A stuck deflected stick is the classic failure; never leave one.

## Reading the local pad
XInputGetState via xinput1_3.dll/xinput1_4.dll (syscall, 60Hz
ticker goroutine, context cancel). Deadzone + trigger threshold
applied once, identically on both PCs, before framing.

## Alternatives considered
- HIDMaestro / user-mode HID: newer, less proven with PES-era
  XInput expectations; keep as fallback if ViGEmBus breaks.
- DirectInput virtual devices: PES XInput path would not see P2
  reliably. Rejected.
- DLL injection into PES / hooking XInputGetState: fragile,
  anti-virus bait, version-specific. Rejected for v1.

## Open questions for ticket 02 spike
- Does PES 2013 enumerate a pad plugged in after launch, or must
  the virtual pad exist before starting the game? (Test both.)
- P1/P2 assignment order when real + virtual pads both present.
- Settings file (settings.exe) controller mapping for P2.
