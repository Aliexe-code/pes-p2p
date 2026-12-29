# Session automation spec

One click instead of lock/backup/sync/unlock choreography.

- Start session: check turn lock free (or mine/stale) -> hash local
  + shared in parallel -> conflict guard against last-synced
  baseline manifest (pescoop.session.json in shared folder) ->
  backup local first -> pull shared save to local (atomic,
  parallel, hash-verified) -> take lock -> checklist state.
- Finish session: must hold lock -> backup local -> conflict guard
  (shared changed since baseline?) -> push local to shared
  (atomic, parallel, verified) -> record new baseline -> release
  lock -> summary (duration, files, backup, hashes).
- Conflict = both sides changed since baseline, or local unsynced
  progress would be overwritten by pull. Refuse with problem+fix;
  --force only after agreeing (local is backed up first either way).
- Same save/shared folder: pull/push are no-ops, rest still runs.
- GUI: hero button Start/Finish session; CLI: start/finish.
- Never deletes save files; extra local files stay (reported).
