# Repo push checklist (waiting on Ali)

State: pushed to Aliexe-code/pes-p2p main via connector snapshot
(workflows excluded from snapshots; Ali added ci.yml/release.yml
once via web UI — never overwrite/delete them in a snapshot).
CI/release run on GitHub; local make ci + windows vet/build +
staticcheck are the pre-push gates.

## Ali does (once, ~2 minutes)
1. Create GitHub repo `Aliexe-code/pes-p2p` (private fine). [done]
2. Tell Muse it exists.
3. If the push is blocked on `.github/workflows/` (app lacks
   workflow permission): add `ci.yml` + `release.yml` once via
   GitHub web UI, copy-paste from this repo. Nothing else.
4. Repo Settings: Actions on (default). No secrets needed.
   No tag-protection blocking github-actions[bot].

## Muse then does (no Ali commands)
1. Push main, open PR if branch flow wanted, report head sha.
2. First push to main auto-tags VERSION and GoReleaser
   publishes Windows exe zip + checksums.txt.
3. Verify release assets + CI green, report links.

## Waiting on real-world test (Ali + friend)
- Direct P2P determinism
  match: latency verdict decides match co-op feel.
- Real FL*.bin sample: verify inspect header + funds-scan
  candidates against known club funds.
- GUI visual check on Windows (screenshot waiver here).
