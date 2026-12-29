# 01 Rust streaming stack

Status: resolved

- [x] Doctor probes Rubylight/Nightjar/Tailscale primary,
      Sunshine/Moonlight fallback, parallel bounded
- [x] GUI guidance + checklist updated, friendly fix steps
- [x] README/AGENTS/CHANGELOG updated, Parsec removed
- [x] TDD: TestDoctorStreamingStack red -> green
- [x] make ci + GOOS=windows go vet green

## Answer
Stack swapped per Ali's decision. No VERSION bump: unreleased
change on top of v0.2.0, ships with next bump. Waiver: real
Rubylight/Nightjar install paths and cross-city latency verify
on Ali + friend Windows PCs (friendly-match test).
