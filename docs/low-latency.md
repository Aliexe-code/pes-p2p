# Lowest-latency netplay — how pescoop connects, and how to help it

pescoop's match connection is direct PC-to-PC UDP. There is no
server in the middle, so the floor is set by physics and by your
two home networks. This page explains what the app already does,
and the setup choices that matter more than any code.

## What pescoop does automatically

- **STUN public-endpoint discovery.** When you create a room,
  pescoop asks a public STUN server (default: Google/Cloudflare,
  configurable — see below) "what address do you see me from?",
  using the *same UDP socket* the room listens on. The room code
  therefore carries your public IP:port, and the NAT mapping that
  STUN request opened is the one your friend's packets arrive on.
  STUN carries no game traffic; it only answers that one question.
  If STUN does not answer within ~1.5s, the code falls back to
  your local address and the app says so (same LAN/VPN, or forward
  the port — below).
- **Simultaneous hole punching.** The joiner retransmits its hello
  every 250ms until connected; the creator replies to every hello.
  Both sides sending at once is what opens NAT filtering on both
  routers. After connecting, a 24-byte ping every 250ms keeps the
  NAT mapping warm and samples RTT/jitter 4×/second.
- **Small UDP packets only.** One input packet per frame, ~124–224
  bytes. No TCP, so no Nagle delay, no retransmission stalls, no
  head-of-line blocking. A lost packet is covered by redundancy
  (each packet repeats the last 4–8 frames), not by resending.
- **Adaptive redundancy.** 8 repeated frames while the path is
  unknown or lossy; 4 once RTT ≤ 40ms, jitter ≤ 5ms, and no
  repeats have been observed. Smaller packets queue less.
- **Jitter-aware lockstep delay.** Delay frames are sized from
  RTT/2 **plus measured jitter** (RFC 3550 style), clamped to
  2–12 frames. A spiky 20ms path gets more headroom than a steady
  60ms path, because spikes are what stall lockstep.
- **DSCP EF marking** (Expedited Forwarding, voice class) on every
  packet, best-effort: routers/switches with QoS or SQM will queue
  these packets first. Many ISPs strip DSCP, and Windows may
  ignore it without a QoS policy — it helps where honoured, and
  never blocks sending where it is not.
- **Small socket buffers** (64K read/write, down from 256K). At
  60fps the stream is ~13KB/s; big kernel queues only add
  bufferbloat delay if they ever fill.

## What you should do (biggest wins first)

1. **Wired Ethernet, both PCs.** Wi-Fi adds jitter spikes
   (retransmissions, roaming, neighbour interference) that no
   netcode can hide; jitter is what forces extra delay frames.
   Powerline adapters are usually worse than Wi-Fi. If Wi-Fi is
   unavoidable: 5GHz, same room as the router, nobody streaming.
2. **Fix bufferbloat with SQM.** If ping explodes while someone
   uploads/downloads (cloud backup, game update), your router's
   queues are bloated. Enable SQM (CAKE or fq_codel) on the router
   if it supports it (OpenWrt, many gaming routers), set limits to
   ~90% of your real up/down speed, and test at
   waveform.com/tools/bufferbloat. This is often a 50–200ms win
   under load — bigger than anything in this app.
3. **Pause bulk traffic during matches.** Backups, torrents,
   updates on either network compete with 13KB/s of inputs that
   cannot wait. SQM makes this survivable; pausing makes it moot.
4. **Allow pescoop in Windows Firewall** (both PCs) when prompted.
5. **Port forwarding is the fallback, not the default.** With STUN
   + hole punching most home routers need nothing. If connecting
   fails (see symmetric NAT below), forward **UDP 27513** on the
   *creator's* router to the creator PC, then create the room
   again. Only the creator needs the forward.
6. **Same ISP region / closer is better.** See the distance floor.

## The distance floor (nobody can beat this)

Light in fibre travels ~200,000 km/s: roughly **1ms of RTT per
100km** of straight-line distance, and real routing is 1.5–2×
that. Indicative floors between the two players:

| Distance between PCs | Best possible ping | Lockstep delay feel |
| --- | --- | --- |
| Same city (~20km) | 2–8ms | 2 frames, invisible |
| ~300km | 6–15ms | 2 frames |
| ~1,000km | 15–35ms | 2–3 frames |
| ~3,000km | 40–80ms | 3–5 frames, noticeable |
| Intercontinental | 90ms+ | 5+ frames, co-op only |

There is no server region to choose: the connection is direct, so
only the distance between your two PCs matters. If ping is far
above the floor for your distance, the excess is routing, Wi-Fi,
or bufferbloat — fixable with the steps above.

## NAT types: when hole punching cannot work

- **Full/restricted cone NAT** (most home routers): STUN +
  simultaneous hello works. No setup.
- **Symmetric NAT / CGNAT** (some ISPs, mobile hotspots, strict
  corporate networks): the public port depends on the destination,
  so the STUN-discovered endpoint is wrong for your friend and the
  punch misses. Fixes today: forward UDP 27513 (creator side),
  use a LAN/VPN, or ask the ISP for a public IPv4. A relay
  (TURN-style) for this case is future work — deliberately not v1,
  because a relay adds its own detour latency for everyone.
- The app tells you which case you are in: if the room message
  says the code carries your *public* address, STUN worked; if it
  says *local* address, follow its port-forward hint.

## Configuring STUN

Defaults are tried in order: `stun.l.google.com:19302`,
`stun1.l.google.com:19302`, `stun.cloudflare.com:3478`, with a
1.5s total budget. Override when creating a room:

```powershell
pescoop netplay create --stun stun.example.com:3478   # your server(s), comma list
pescoop netplay create --stun off                    # local code only (LAN/VPN/forward)
$env:PESCOOP_STUN_SERVERS = "off"                    # same, for GUI + CLI
```

Your own STUN server (e.g. coturn in STUN-only mode) on a cheap
VPS near you answers faster than a public one, but discovery
speed only affects room creation, not match latency.
