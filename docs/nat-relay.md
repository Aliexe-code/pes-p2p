# When packets stay 0: NAT, punch codes, UPnP, relay

Real failure (2026-12-30): creator listened on UDP 27513, STUN
reported public endpoint `156.211.116.84:54637`, friend joined
`139.x:27513` in the other direction, **0 packets both ways**.

## Exact diagnosis

- Listening port != public port (27513 vs 54637) proves the NAT
  **remaps** the port. It does not by itself prove symmetric NAT:
  that needs two STUN answers from the same socket toward
  different destinations. pescoop now asks two STUN servers and
  logs the exact class: endpoint-independent, symmetric
  sequential (delta shown), or symmetric random.
- The old design had two fatal flaws for this NAT:
  1. The creator waited passively. Its NAT filter only allows
     replies from addresses it sent to first (the STUN server),
     so the friend's hellos were dropped before reaching pescoop.
  2. The joiner used a *connected* UDP socket, which silently
     drops replies whose source port differs from the room code —
     exactly what a remapping/symmetric creator produces.

## What pescoop does now (no router work first)

1. **Automatic router mapping**: creator tries UPnP IGD and
   NAT-PMP concurrently. Success forwards external UDP to the PC
   and the code carries that endpoint. If router WAN IP differs
   from the STUN public IP, pescoop says CGNAT/double NAT and
   mapping alone will not work.
2. **Simultaneous open**: joiner screen shows a **punch code**.
   Friend sends it to the creator; creator pastes it (GUI) or
   `netplay create --punch CODE`. Both sides send first, opening
   both NAT filters. Hellos also spray predicted ports around the
   known public port for sequential symmetric allocation.
3. **Any source port accepted** from the friend's IP with the
   room token (unconnected socket).
4. **Exact logs**: NAT class, STUN endpoints, mapping result,
   hellos sent / packets received, sprayed count, firewall command.

## Relay fallback (CGNAT / symmetric both sides)

Someone reachable runs:

```
pescoop relay --port 27514
```

on a cheap VPS or a PC with UDP 27514 forwarded/allowed. Creator
enters `that-host:27514` in the Relay address field (or
`netplay create --relay host:27514`), sends the `PESR-` code.
Both players connect *out* to the relay, which NAT cannot block.
Cost: one extra hop of ping; pick a relay near both players.
There is no public pescoop relay provided — run your own.

## Firewall (both PCs, admin CMD)

```
netsh advfirewall firewall add rule name="pescoop UDP 27513" dir=in action=allow protocol=UDP localport=27513
```

## Order to try

Create room (UPnP automatic) -> join -> if packets stay 0 after
30s, punch code -> if still 0, relay room. Manual router forward
of UDP 27513 on the creator remains an option, not a requirement.
