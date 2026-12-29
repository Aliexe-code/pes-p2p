# 02 Read local pad + inject friend pad (Windows)
Status: ready-for-agent
Blocked by: 01
- [ ] Read local XInput pad at 60Hz (xinput1_3/1_4 via syscall)
- [ ] Create virtual Xbox 360 pad via ViGEmBus client protocol
- [ ] Feed jitter-buffer frames to virtual pad on frame schedule
- [ ] Neutralize pad on disconnect/timeout (no stuck stick)
- [ ] Installer bundles ViGEmBus 1.22.0 with consent screen
- [ ] Doctor verifies driver + pad visible to PES
Design: docs/virtual-controller.md
