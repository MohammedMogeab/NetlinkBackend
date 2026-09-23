# Verified against real RouterOS

**Router:** CHR, VMware, RouterOS **7.24.1 (stable)**
**Date:** 22 September 2026
**Scripts:** `syntax-check.rsc`, `peer-check.rsc`

Every command the provisioning tool writes has been run on a real router.
Nothing in `internal/provision/builder.go` is guessed from documentation any
more.

This file exists so nobody has to wonder later which parts were tested.

---

## What was proven, and how

"No error appeared" is not proof — a mangled line also produces no error. So
every result below is either a value read back from the router or an object
count that changed.

| Setting | Proof |
|---|---|
| `radius timeout=3s` | reads back `00:00:03` |
| `radius domain="nl"` | reads back `nl` |
| `login-by=http-pap` | reads back `http-pap` |
| `radius-interim-update=1m` | reads back `1m` |
| WireGuard interface | created; public key readable |
| **WireGuard peer** | peer count 1 → 2; every argument read back |
| ↳ `allowed-address` | `10.99.99.1/32` |
| ↳ `endpoint-address` | `198.51.100.1` |
| ↳ `endpoint-port` | `51820` |
| ↳ `persistent-keepalive` | `00:00:25` |
| ↳ `preshared-key` | stored, 44 characters |
| Tunnel `/32` address | created, removed cleanly |
| Firewall accept-then-drop | created, removed cleanly |
| Walled garden by host | count 0 → 1 |
| Walled garden by address | created, removed cleanly |
| Temporary hotspot profile | created, settings applied, removed |

Cleanup returned every count to its starting value, so the scripts leave
nothing behind.

---

## The one that mattered most

The WireGuard peer line. If it were wrong the tunnel would never come up, the
router could not reach RADIUS, and **nobody at that site could connect at
all** — on every router we ever enrol.

It could not be proven in the first run: the line is long, the terminal
mangled the echo, and no error appeared. `peer-check.rsc` was written to
answer with a count instead of with silence.

```
=== peers before ===        1
=== peers now ===           2
```

It works.

---

## Things learned that changed the design

**`domain=` is an argument on the RADIUS entry, not a separate path.**

The architecture report §5 noted there is no `/radius/domain` on this
version. The builder assumed it had to be an argument instead. Now proven
rather than assumed.

**CoA was already enabled on this router.**

```
/radius/incoming accept = true, port = 3799
```

I had claimed this would be off, as evidence that no customer could be
disconnected today. On this router that claim was wrong. The tool must still
set it, because a fresh router will not have it — but this router was not
evidence of the problem.

**The walled garden was empty.** `0` entries. A customer with no data could
reach nothing, so could buy nothing. That part was as expected.

**Peers are auto-named `peer4`, `peer5`, …** so they cannot be found by
name. Finding them by `comment="NetLink"`, which the builder already does,
is the right approach and not merely a preference.

**`preshared-key` can be read back off the router** by anyone with admin
access. That is normal for WireGuard, but it means the pre-shared key is
only as protected as the router's own admin password — worth remembering
when an operator's router is in a shop we do not control.

---

## What is still not proven

These need a running server, not just a router:

- That the tunnel actually establishes against our WireGuard
- That RADIUS authentication succeeds end to end
- That a CoA we send is accepted and ends a session
- That the walled garden lets a real unauthenticated device reach the API

Those come when the server is deployed. What is settled is that **RouterOS
accepts every command we write**, which was the open question.

---

## Re-running this

```
Winbox → New Terminal → paste deploy/test/syntax-check.rsc
Winbox → New Terminal → paste deploy/test/peer-check.rsc
```

Both clean up after themselves. `cleanup.rsc` is there if one stops halfway.

Worth repeating whenever a new RouterOS version appears on a partner router,
because this is exactly the kind of thing a version bump breaks quietly.
