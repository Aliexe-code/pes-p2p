# 02 Read local pad + inject friend pad (Windows)
Status: implemented, awaiting real Windows/PES test
Blocked by: 01
- [x] Read local XInput pad at 60Hz (xinput1_3/1_4 via syscall)
- [x] Create virtual Xbox 360 pad via ViGEmBus client protocol
      (direct DeviceIoControl IOCTLs; no ViGEmClient.dll bundled)
- [x] Feed jitter-buffer frames to virtual pad on frame schedule
      (60Hz engine, newest-wins bounded drain, submit on change)
- [x] Neutralize pad on disconnect/timeout (no stuck stick)
      (local disconnect sends neutral; >500ms remote silence and
      close submit neutral before unplug)
- [ ] Installer bundles ViGEmBus 1.22.0 with consent screen
- [x] Doctor verifies driver + pad visible to PES
      (doctor checks driver/XInput files; `controller status`
      probes live pad + virtual pad, `controller test` mirrors)
Design: docs/virtual-controller.md
## Answer
Implemented in internal/controller (mapping/protocol/engine TDD
on Linux, Windows device code build-tagged stdlib syscall,
windows vet+build+staticcheck green). GUI/CLI wired. Honest
limit: untested on real Windows/PES — Ali runs
`pescoop controller test`, checks joy.cpl/PES sees the virtual
pad mirroring, then the two-PC determinism spike (ticket 03).
Installer bundling remains open.
