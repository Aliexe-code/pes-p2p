# ADR-0003 DLL in the game folder for reliable sync

Status: accepted 2026-12-30 (Ali: external method unreliable,
syncing is bad; DLL files in the game folder).

## Why external sync failed
ViGEm virtual pad + wall-clock sync start cannot prove which game
frame an input landed on, Master League may never assign P2, and
nothing inside the game reports frame/state. Two simulations drift
invisibly. Reliable sync needs a component inside the game process
that sees input polling and frame timing at the source.

## Decision
Ship a 32-bit `dinput8.dll` proxy in the game folder (pes2013.exe
is 32-bit and imports `DirectInput8Create` from dinput8.dll;
Kitserver-era patches already use game-folder DLLs, and some
patches ship their own dinput8.dll).

- Proxy forwards every export to the real library: an existing
  patch dinput8.dll is renamed `dinput8_chain.dll` and loaded
  first (chain), else `%WINDIR%\SysWOW64\dinput8.dll` by absolute
  path. Never System32 (64-bit), never recursion into itself.
- `DirectInput8Create` result is wrapped: `CreateDevice` returns
  wrapped devices; `GetDeviceState`/`Poll` are counted (frame
  counter = input polls), state bytes hashed, capture reported.
  All other COM methods forward untouched.
- DLL talks to pescoop.exe over loopback UDP 127.0.0.1:27515
  (binary protocol, internal/dllbridge; same layout in C++).
  Loopback only, no listening socket exposed, no game memory
  writes, no code patching in this slice.
- Creator stays authoritative (ADR-0002): creator DLL frame
  counter + state hash are the reference; joiner compares.
  Future slices: DLL applies delayed inputs at poll time (true
  frame lockstep inside the game), reads proven state addresses
  (memscan), only then writes joiner state.
- Installer (pescoop dll install/restore): validates
  pes2013.exe present, backs up any existing dinput8.dll,
  writes proxy + `pescoop_dll.ini`, restore reverses exactly.
  Refuses while PES is running if detectable via lock failure.

## Honest limits
- Proxy DLL = classic AV false-positive shape; unsigned DLL may
  be quarantined. No anti-cheat in PES 2013 offline/ML, but
  community online patches (own servers) may reject modified
  folders - do not use there. Crash risk if a patch's chained
  DLL expects to be named dinput8.dll; restore is one command.
- Input poll count is not proof of render frame; D3D9 Present
  hook (d3d9 proxy) is a later ticket if poll cadence lies.
- This slice observes; it does not yet force one match. Forcing
  needs proven state addresses/structures (memscan) - writing
  unproven memory corrupts the game, so it stays banned.
