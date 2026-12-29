# Two-PC test — me and my friend

The first real test. Goal: prove the two games connect directly,
both controllers work on the same team, and the match stays in
sync. About 30 minutes. Do it in order; stop at the first step
that fails and note the exact message pescoop shows.

## Before we start (both PCs)

- [ ] Same PES 2013 version and same patch. Mismatched patches
      desync matches. This is rule number one.
- [ ] ViGEmBus 1.22.0 installed (virtual controller driver).
- [ ] Controller plugged in, wired if possible.
- [ ] Wired internet if possible. Wi-Fi adds delay.
- [ ] Latest pescoop.exe from the GitHub release, same version both.
- [ ] Windows Firewall: allow pescoop when it asks (UDP 27513).
- [ ] Shared folder syncing between us (Syncthing), and it says
      "up to date" before we start.

## Step 1 — controller test (each PC alone, 2 minutes)

1. Run `pescoop controller test`.
2. Move sticks, press buttons: every input should show.
3. Open `joy.cpl` in Windows: a virtual Xbox 360 pad should appear
   while pescoop runs, and disappear when it stops.

If this fails, fix it before anything else. No pad, no co-op.

## Step 2 — connect (5 minutes)

1. I open pescoop, press **Create room**. It shows a code like
   `PES-XXXX...`. I send it to my friend (WhatsApp is fine).
2. Friend opens pescoop, pastes the code, presses **Join**.
3. Both dashboards should say **Connected**, with ping in ms.

Good ping: under 40 ms great, 40–80 playable, over 120 will feel
heavy. If it never connects: check the code is complete, firewall
allowed pescoop on both PCs, and if one of us is behind CGNAT,
forward UDP 27513 on the creator's router and create a new room.

## Step 3 — friendly match, same team (10 minutes)

1. Both load the **same** Master League save (Start session pulled
   it; do not load an old local copy).
2. Start a friendly. Player 1 = me, Player 2 = friend, **same team**.
3. Play. Check: both controllers move players, no stuck stick,
   inputs feel responsive, score/clock identical on both screens.

Write down: ping, delay frames shown in pescoop, any moment the
two screens disagreed (different score, ball position, minute).

## Step 4 — desync check (the honest part)

PES 2013 was never built for this. If the match drifts apart,
pescoop's checkpoint check should complain. If it does:

1. Note the minute and what differed.
2. Restart the match from the same save. That is the v1 fix.
3. Tell Muse the ping + when it desynced. That data decides the
   next engineering step.

## Step 5 — career handover (5 minutes)

1. I save in-game, close PES, press **Finish session**.
2. Wait for sync to finish. Friend presses **Start session**.
3. Friend loads the career: same week, same squad, same money.
4. Friend plays a week solo, Finish, I Start. Career came back.

## What to report back

- Connected? Ping ms? Delay frames?
- Both controllers worked in the match?
- Desync: yes/no, at what minute, what differed?
- Career handover clean both ways?
- Any error message, copied exactly.

That report is the whole point of the test. Everything after it
depends on these five answers.
