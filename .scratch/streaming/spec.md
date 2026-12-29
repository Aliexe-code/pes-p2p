# Spec: Rust open-source streaming stack

Ali rejected Parsec (closed source). Target: low-latency Rust
open-source applications for join-a-match co-op across cities.

## Decision
- Primary: Rubylight (Rust, GPL-3.0, Windows host) + Nightjar
  (Rust, GPL-3.0, guest client) + Tailscale (same tailnet, no
  port forwarding across cities).
- Fallback: Sunshine + Moonlight over the same tailnet.
- Rejected: Parsec (closed), Fernsicht (Linux host only),
  Wolf (server/Docker overkill).

## Acceptance
- Doctor detects rubylight/nightjar/tailscale (+ sunshine/moonlight
  fallback) via PATH and known Windows install paths incl.
  per-user LOCALAPPDATA installs, friendly problem+fix guidance.
- GUI match card + session checklist teach the stack in plain
  language; no Parsec recommendation anywhere user-facing.
- README architecture/install steps match.
