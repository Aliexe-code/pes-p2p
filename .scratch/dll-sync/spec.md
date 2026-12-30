# Spec: DLL in game folder (reliable sync)

Ali 2026-12-30: external method unreliable, sync bad, need DLL
files in game folder. ADR-0003.

## Goal
Component inside pes2013.exe sees input polling + frame timing,
reports to pescoop over loopback UDP; creator authoritative.
Later: apply delayed inputs at poll, read/write proven state.

## Slice 1 (this build)
- dll/dinput8_proxy.cpp: 32-bit proxy, chain/system forwarding,
  COM wrap CreateDevice/GetDeviceState/Poll, frame counter,
  input capture hash, log file pescoop_dll.log, UDP heartbeat.
- internal/dllbridge: wire protocol codec + loopback listener,
  status (connected, frame, polls, last seen, version).
- internal/dllinstall: install/restore/status game folder with
  backup/chain rename, exact errors.
- CLI pescoop dll install|restore|status --game-dir DIR
- GUI plain-text DLL card (status + game folder + install/restore).
- Embedded prebuilt DLL (mingw i686) + dll/build.sh; source in repo.

## Out of scope slice 1
Memory writes, D3D9 Present hook, input substitution, state sync
forcing. Each needs proof from slice 1 logs + memscan.

## Acceptance
Game launches with proxy (Ali PC), log shows DirectInput8Create +
device polls, dashboard DLL card Connected with frame counting,
restore returns folder byte-identical, existing patch DLL chained.
