# 01 P2P input-sync core + GUI connect screen
Status: resolved
Blocked by: none
- [x] UDP packet codec, redundant frames, token validation
- [x] Jitter buffer order/dedupe/repeat-missing, lockstep delay calc
- [x] Room code create/join, ping/RTT, peer stats, ctx cancel
- [x] Recorder/replay + checkpoint hash chain, mismatch error
- [x] GUI create/join/stop, peer status + ping; CLI netplay
- [x] Doctor: ViGEmBus/XInput/PES, streaming checks removed
- [x] TDD + benchmarks; make ci + windows vet green
## Answer
Prototype slice landed. Honest limit: no controller reading or
virtual-pad injection yet (ticket 02), determinism unproven
(ticket 03). Connection + input transport verified on loopback.
