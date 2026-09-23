# netlink-provision — The Router Tool

**The tool that manages every MikroTik, WireGuard peer and FreeRADIUS client from one place.**

We build this. It does not exist. It is part of NetLink.

---

## Contents

1. [Why we need it](#1-why-we-need-it)
2. [The one rule](#2-the-one-rule)
3. [What it manages](#3-what-it-manages)
4. [Adding a router — the one line](#4-adding-a-router--the-one-line)
5. [What it writes on the server](#5-what-it-writes-on-the-server)
6. [What it writes on the MikroTik](#6-what-it-writes-on-the-mikrotik)
7. [The walled garden](#7-the-walled-garden)
8. [Apply, check, go back](#8-apply-check-go-back)
9. [Changing a secret](#9-changing-a-secret)
10. [Watching the routers](#10-watching-the-routers)
11. [The website](#11-the-website)
12. [The command line](#12-the-command-line)
13. [How it talks to MikroTik](#13-how-it-talks-to-mikrotik)
14. [Safety rules](#14-safety-rules)
15. [How we build it](#15-how-we-build-it)

---

## 1. Why we need it

### Today

To add one router, a person must:

1. Open the server with SSH
2. Edit `clients.conf` by hand
3. Run `wg set` commands
4. Open the MikroTik and type many settings
5. Not make any mistake

With 3 routers this works. With 500 it is impossible.

### And it already went wrong

Look at your file `Secript-Server-FR-clients.txt`:

| The file says | Value |
|---|---|
| Comment | `# Router 3 via WireGuard` |
| Client name | `mikrotik_client_4` |
| Short name | `client-4` |
| IP address | `10.77.0.6` |
| Backup file name | `backup-before-router3` |

But your report says **Router 3 is `10.77.0.5`**.

Five different names for one router. **Nobody knows what is really on that server now.**

This is not carelessness. This is what always happens when people edit config by hand.

### With 500 routers

| Job | By hand | With the tool |
|---|---|---|
| Add a router | 30 minutes, by an engineer | 5 minutes, by anyone |
| Change a secret on all routers | 2 weeks | 10 minutes |
| Add a second RADIUS server | 2 weeks | 10 minutes |
| Know which router has wrong settings | Impossible | A screen |
| Check the walled garden works | Impossible | Every day, automatic |

---

## 2. The one rule

> **Router settings are rows in a database, not files.**

Nobody opens a router by hand.
Nobody edits `clients.conf`.
Nobody runs `wg set`.

The tool holds the settings. The tool writes them. The tool checks them.

```
   ┌─────────────────────────────────┐
   │      netlink-provision          │
   │                                 │
   │   PostgreSQL:                   │
   │     routers                     │
   │     wg_peers                    │
   │     radius_clients              │
   │     config_revisions            │
   └────────────┬────────────────────┘
                │
    ┌───────────┼────────────┐
    ▼           ▼            ▼
 WireGuard  FreeRADIUS   500 MikroTik
 on server  on server    routers
```

---

## 3. What it manages

### Four levels

```
  Operator     (the company or person who owns routers)
     │
     └── Site        (a shop, a café, a building)
            │
            └── Router     (one MikroTik)
                   │
                   ├── WireGuard peer
                   └── RADIUS client
```

### The tables

Already in `PLAN.md` §6:

| Table | Holds |
|---|---|
| `operators` | The router owner, and his share of the money |
| `sites` | Place, city, district, GPS |
| `routers` | The MikroTik, its name, its version, its status |
| `wg_peers` | Public key, tunnel address, pre-shared key |
| `radius_clients` | Which secret, when it was changed |
| `config_revisions` | Every change ever sent to a router |

### Address management

The tool keeps the list of tunnel addresses, `10.77.0.0/24`.

| Rule | Why |
|---|---|
| One address per router, `/32` only | A router can never pretend to be another |
| The tool chooses the address, never a person | No two routers get the same one |
| A removed address waits 30 days before reuse | Your report §7 warns about an old peer keeping an address |

This alone removes the problem in your current setup.

---

## 4. Adding a router — the one line

### The steps

```
STEP 1 — You, in the website
   Add the site and the router.
   The tool gives you ONE line of text and a code that works for 1 hour.

STEP 2 — The operator, in his MikroTik terminal
   He pastes the line. That is all he does.

STEP 3 — The router does the work by itself
   • makes its own WireGuard key
     → the private key NEVER leaves the router
   • sends only the public key to our server
   • receives all its settings
   • applies them

STEP 4 — Our tool checks
   • Is the tunnel up?
   • Does RADIUS answer?
   • Does the walled garden work?
   If any check fails → the router is NOT made live.
```

**Time: about 5 minutes.** The operator does not need to be an engineer.

### The one line

```
/tool/fetch url="https://provision.netlinks.dev/e/K7M2PQ" dst-path=nl.rsc; /import nl.rsc
```

### What is inside that file

```
# 1. Make our own WireGuard key. RouterOS makes the private key itself.
/interface/wireguard/add name=wg-netlink listen-port=13231

# 2. Read our public key
:local pub [/interface/wireguard/get wg-netlink public-key]
:local ver [/system/resource/get version]
:local board [/system/routerboard/get model]

# 3. Send the public key to NetLink, get the settings back
/tool/fetch \
  url="https://provision.netlinks.dev/e/K7M2PQ/key" \
  http-method=post \
  http-data="pub=$pub&ver=$ver&board=$board" \
  dst-path=nl-config.rsc

# 4. Apply the settings
/import nl-config.rsc

# 5. Tell NetLink it worked
/tool/fetch url="https://provision.netlinks.dev/e/K7M2PQ/done" http-method=post
```

**The important part is step 1 and 2.** The router makes its own private key and never sends it. We only ever see the public key.

### Safety on the enrolment code

| Rule | Value |
|---|---|
| Works for | 1 hour |
| Can be used | 1 time only |
| Over | HTTPS only |
| If it fails | The code dies, you make a new one |

---

## 5. What it writes on the server

### WireGuard

The tool talks to the Linux kernel directly, using the Go library `wgctrl`.

**Not** `wg set` on the command line. **Not** `wg-quick save`.

Why this matters: `wg-quick save` writes a file from what is running. If two changes happen at the same time, one is lost — and then the file and the running system are different. With `wgctrl` this cannot happen.

For each router it sets:

| Setting | Value |
|---|---|
| Public key | From the router |
| Pre-shared key | Made by us — a second layer of protection |
| Allowed address | `10.77.0.x/32` — one address only |
| Keepalive | 25 seconds |

### FreeRADIUS clients

The file `clients.conf` is **generated**. Never edited by a person.

```
# GENERATED BY netlink-provision — DO NOT EDIT
# Written: 2026-09-22 14:30:11

client R1 {
    ipaddr = 10.77.0.3
    secret = @SOPS:radius/R1
    shortname = R1
    require_message_authenticator = yes
    nas_type = mikrotik
}

client R2 {
    ipaddr = 10.77.0.4
    secret = @SOPS:radius/R2
    shortname = R2
    require_message_authenticator = yes
    nas_type = mikrotik
}
```

| Rule | Why |
|---|---|
| Every router has a **different** secret | One stolen router does not give access to the others |
| 32 bytes, random | Cannot be guessed |
| The real secret is in SOPS, not in this file | A copied file gives nothing |
| `require_message_authenticator = yes` | Protection against fake packets |

After writing, the tool reloads FreeRADIUS and tests that it still answers. If not, it goes back.

**This also ends a bug in your report §38.** No backup files are ever left in `sites-enabled`, so FreeRADIUS can never read one by mistake and say `Duplicate virtual server`.

---

## 6. What it writes on the MikroTik

The tool builds the full settings for each router. Here is what it writes.

### WireGuard

```
/interface/wireguard/peers/add \
    interface=wg-netlink \
    public-key="<netlink server public key>" \
    preshared-key="<the pre-shared key>" \
    endpoint-address=<server public IP> \
    endpoint-port=51820 \
    allowed-address=10.77.0.1/32 \
    persistent-keepalive=25s \
    comment="NetLink AAA"

/ip/address/add address=10.77.0.5/32 interface=wg-netlink
```

Note `allowed-address=10.77.0.1/32`. The router can send only to our server. Not to other routers.

### RADIUS

```
/radius/add \
    service=hotspot \
    address=10.77.0.1 \
    secret="<the secret for this router>" \
    src-address=10.77.0.5 \
    timeout=3s \
    comment="NetLink AAA"

/radius/incoming/set accept=yes port=3799
```

**`timeout=3s` is mandatory.** Our server is in Germany, about 150 ms away. MikroTik's normal timeout is 300 ms. Too close. Without this, the router gives up and asks again, and the customer sees the login page fail even though the server answered.

**`/radius/incoming` is also mandatory.** This is how we disconnect a customer when his data finishes.

### Hotspot

```
/ip/hotspot/profile/set [find name=hsprof1] \
    use-radius=yes \
    radius-accounting=yes \
    radius-interim-update=1m \
    radius-mac-format=XX:XX:XX:XX:XX:XX \
    nas-port-type=wireless-802.11 \
    login-by=http-pap \
    split-user-domain=yes
```

**`login-by=http-pap` only.** No CHAP, no cookie.

Why: CHAP forces our server to know the real code, so we would have to store it in a readable way. Then anyone who copies the database gets working vouchers.

With PAP we store only a one-way number. A copied database is useless.

PAP is safe here because the message goes inside WireGuard, and is protected again by the RADIUS secret.

### Router name

```
/system/identity/set name="R3"
```

This becomes the `NAS-Identifier`. It is how we know which operator earned money from a session. If it is wrong, the money goes to the wrong person.

### Firewall on the router

```
/ip/firewall/filter/add \
    chain=input \
    in-interface=wg-netlink \
    src-address=!10.77.0.1 \
    action=drop \
    comment="NetLink: only the AAA server may reach us"
```

If another router is hacked, it cannot attack this one.

### Speed queues

```
/ip/hotspot/profile/set [find name=hsprof1] install-hotspot-queue=yes
```

So the speed we send in `Mikrotik-Rate-Limit` is actually applied.

---

## 7. The walled garden

### Why this is the most important part

Your `PRD.md` says the number one risk to launch is this:

> A customer opens the app **because he has no internet**. He must be able to buy a package with no data. For this, the router must allow him to reach the NetLink addresses before he pays.

If a router does not allow it, **customers there cannot buy anything**. And nobody would know. They would just stop buying, and you would think the market is bad.

### What the tool writes

The list comes from `API.md` §11, plus the payment companies that are turned on:

```
/ip/hotspot/walled-garden/add dst-host=api.netlinks.dev action=allow comment="NetLink API"
/ip/hotspot/walled-garden/add dst-host=cdn.netlinks.dev action=allow comment="NetLink files"

# Payment companies — from the database, changes when you enable one
/ip/hotspot/walled-garden/add dst-host=*.jawali.com.ye action=allow
/ip/hotspot/walled-garden/add dst-host=*.jaib.com.ye   action=allow
```

Also by IP address, because hostname rules do not always work for every kind of traffic:

```
/ip/hotspot/walled-garden/ip/add dst-address=<api server IP> action=accept comment="NetLink API"
```

**The tool writes both.** The list is built from our own code, so when you turn on a new payment company, every router is updated. Nobody has to remember.

### The daily test — this is the valuable part

Writing the list is not enough. Operators change their settings.

So the tool **tests it**, from outside, like a real customer with no data:

```
Every day, for every router:

  1. Connect to the hotspot, do NOT log in
  2. Try to open:
       GET  /v1/meta/health
       GET  /v1/packages
       GET  /v1/network/probe
       POST /v1/auth/login
       POST /v1/orders
       ... the full list from API.md §11
  3. Try every payment company address
  4. Write the result: pass or fail, for each one
```

| Result | What happens |
|---|---|
| All pass | Green in the dashboard |
| One fails | Red. Alert. The operator is told. |
| A new router fails | **It is not made live.** |

**This turns your biggest risk into a green or red light on a screen.**

### How the test runs

Two ways, both useful:

| Way | How |
|---|---|
| **From the router** | `/tool/fetch` from inside the hotspot's own rules. Works everywhere, no hardware needed. |
| **From a device** | A small box at a few sites, connected to the WiFi, not logged in. This is the real customer's view. |

Start with the first. Add the second at your biggest sites.

---

## 8. Apply, check, go back

Every change to a router follows the same five steps. Always.

```
 1. BUILD       Make the settings from the database
 2. READ        Read what is really on the router now
 3. DIFF        Show the difference
 4. APPLY       Send only the difference
 5. VERIFY      Check it works. If not → go back.
```

### Dry run is the default

```
$ netlinkctl router apply R3

  Router R3 (Taiz — Jamal Street)
  This is a DRY RUN. Nothing will be changed.

  + /radius set [find address=10.77.0.1] timeout=3s
      now:  300ms
      new:  3s

  + /radius/incoming set accept=yes port=3799
      now:  accept=no
      new:  accept=yes

  + /ip/hotspot/walled-garden/add dst-host=*.jaib.com.ye action=allow
      now:  missing
      new:  allow

  3 changes. To apply for real:
      netlinkctl router apply R3 --confirm
```

You always see what will happen before it happens.

### Every change is saved

Every apply writes a row in `config_revisions`: what was sent, when, by who, and the result.

To go back:

```
netlinkctl router rollback R3 --to-revision 41
```

### When the router was changed by hand

The tool reads the router every hour and compares it with the database.

If someone changed something by hand:

| In the dashboard | What you do |
|---|---|
| ⚠ **Settings changed by hand** | See exactly what changed, then keep it or put it back |

Nothing silently breaks any more.

---

## 9. Changing a secret

This is the fix for your leaked password, made permanent.

```
$ netlinkctl secret rotate --router R3

  1. Making a new 32-byte secret...              ok
  2. Saving it in SOPS...                        ok
  3. Adding it to FreeRADIUS (both old and new)  ok
  4. Writing the new secret to router R3...      ok
  5. Testing a login on R3...                    ok
  6. Removing the old secret...                  ok

  Done. R3 was never offline.
```

Step 3 is the trick. For a short moment FreeRADIUS accepts **both** secrets. So the router never fails, even if the change takes a few seconds.

### For all routers

```
netlinkctl secret rotate --all --batch-size 10
```

Ten at a time. If one fails, it stops and tells you.

**500 routers in about 10 minutes.** By hand this would be two weeks.

### Automatic

The tool changes every secret every 90 days, by itself, at night. You do not have to remember.

---

## 10. Watching the routers

Checked all the time, for every router:

| Check | How often | Means |
|---|---|---|
| WireGuard handshake age | 1 min | Tunnel alive |
| RADIUS test packet | 1 min | Server answers this router |
| Accounting arriving | 5 min | Sessions being counted |
| Settings match database | 1 hour | Nobody changed it by hand |
| **Walled garden test** | 1 day | Customers can still buy |
| CoA test | 1 hour | We can still disconnect |
| RouterOS version | 1 day | Old version, needs update |

### Quality numbers per router

These are also how you measure whether an operator deserves his money:

| Number | Why |
|---|---|
| Login success % | A router with many failures has a problem |
| Average session length | Very short sessions = bad WiFi |
| Disconnects per hour | Bad uplink |
| Data served | How much he earns |
| Hours online | Your `PRD` says payment depends on this |

Your `PRD.md` says operator payment is conditional on availability. **These numbers are what make that contract possible to enforce.**

---

## 11. The website

Inside the admin dashboard.

### Router list

```
  Routers                                    [ + Add router ]

  Search: ______________    Status: [All ▾]   Operator: [All ▾]

  ┌──────────────────────────────────────────────────────────────┐
  │ R1  Sana'a — Hadda          ● online   OK       142 online   │
  │ R2  Sana'a — Sixty Road     ● online   OK        89 online   │
  │ R3  Taiz — Jamal Street     ● online   ⚠ Walled garden       │
  │ R4  Aden — Mualla           ○ offline  2h ago     0 online   │
  │ R5  Taiz — Al Hawban        ● online   ⚠ Changed by hand     │
  └──────────────────────────────────────────────────────────────┘
```

### One router

```
  R3 — Taiz, Jamal Street
  Operator: Al-Noor Communications        [Apply settings] [Rollback]

  ┌─ Health ────────────────────────────────────────┐
  │ Tunnel          ● up, handshake 12 seconds ago  │
  │ RADIUS          ● answers in 148 ms             │
  │ Accounting      ● last message 31 seconds ago   │
  │ CoA             ● works                         │
  │ Walled garden   ✕ FAILED — see below            │
  │ Settings        ● match the database            │
  └─────────────────────────────────────────────────┘

  ┌─ Walled garden test — today 06:00 ──────────────┐
  │ ✓ api.netlinks.dev/v1/meta/health                 │
  │ ✓ api.netlinks.dev/v1/packages                    │
  │ ✕ jawali.com.ye          ← BLOCKED              │
  │                                                  │
  │ Customers on this router cannot pay with Jawali │
  │                              [Fix automatically] │
  └─────────────────────────────────────────────────┘

  ┌─ Quality, last 7 days ──────────────────────────┐
  │ Logins            2,184    97.2% success        │
  │ Data served       412 GB                        │
  │ Average session   34 minutes                    │
  │ Online            99.1% of the time             │
  └─────────────────────────────────────────────────┘
```

### Other screens

| Screen | What |
|---|---|
| **Add router** | Makes the one line. Shows it with a copy button. Waits and shows live progress. |
| **WireGuard** | All peers, addresses, handshake times, free addresses |
| **Secrets** | When each was last changed, button to change now |
| **History** | Every change ever made to every router, who did it |
| **Bulk** | Apply a change to many routers, with a dry run first |

---

## 12. The command line

For engineers. Same engine as the website.

```bash
# Routers
netlinkctl router list
netlinkctl router list --status offline
netlinkctl router add --site taiz-1 --name R7
netlinkctl router show R3
netlinkctl router apply R3                    # dry run
netlinkctl router apply R3 --confirm
netlinkctl router apply --all --confirm --batch-size 10
netlinkctl router rollback R3 --to-revision 41
netlinkctl router remove R7 --confirm

# WireGuard
netlinkctl wg list
netlinkctl wg free-addresses

# Secrets
netlinkctl secret rotate --router R3
netlinkctl secret rotate --all --batch-size 10

# RADIUS servers
netlinkctl radius add-server 10.77.0.2 --apply-all
netlinkctl radius remove-server 10.77.0.1 --apply-all

# Walled garden
netlinkctl garden test --router R3
netlinkctl garden test --all
netlinkctl garden add-host pay.newprovider.com --apply-all

# Whole deployment as a file, for review in git
netlinkctl export > deployment.yaml
netlinkctl plan deployment.yaml          # shows what would change
netlinkctl apply deployment.yaml --confirm
```

That last group lets you put the whole deployment in git and review changes before they happen.

---

## 13. How it talks to MikroTik

| RouterOS | Method | Port |
|---|---|---|
| v7 | REST API over HTTPS | 443 or 8729 |
| v6 | Binary API | 8728 / 8729 |
| Both | SSH, if the API is off | 22 |

The tool knows which version each router runs and uses the right one.

### Differences between versions

Your report §5 found one already: on your version there is no separate `/radius/domain` path — `domain` is a setting inside the RADIUS entry.

The tool knows these differences and writes the correct form for each router. This is why it stores `routeros_version`.

Other differences it handles:

| Thing | v6 | v7 |
|---|---|---|
| WireGuard | Not available | Built in |
| Command paths | `/ip hotspot` | `/ip/hotspot` |
| REST API | No | Yes |

**Routers on v6 cannot use WireGuard.** The tool marks them and tells you they must be updated before they can join.

### Reaching the router

The tool reaches routers **through the WireGuard tunnel**, not the public internet. The router's management port is never open to the world.

For a new router that has no tunnel yet — the router calls **us** during enrolment. We never call it. So it can sit behind any NAT, any mobile connection, anywhere.

---

## 14. Safety rules

These are rules for the tool itself.

| # | Rule | Why |
|---|---|---|
| 1 | **Dry run is the default.** `--confirm` is always needed. | You never change 500 routers by accident |
| 2 | **Bulk changes go in batches.** 10 at a time. Stop on failure. | One bad setting does not kill the whole country |
| 3 | **Always verify after applying.** If the check fails, go back. | A router never stays broken |
| 4 | **Never touch the operator's own settings.** Only our section. | It is his router, not ours |
| 5 | **Every change is written to `audit_log`.** | Who did what, when |
| 6 | **Private keys never leave the router.** | Even we cannot read their traffic |
| 7 | **Each router has a different secret.** | One stolen router is not all of them |
| 8 | **A router that fails the walled garden test cannot go live.** | Silent money loss is stopped |

### The dangerous case

What if the tool breaks the tunnel and cannot reach the router any more?

Protection:

1. The change is sent inside a **safe mode** block. If the connection drops, RouterOS puts the old settings back by itself.
2. Tunnel changes are applied **last**.
3. After any tunnel change, the tool waits 30 seconds and checks the handshake. If it fails → go back.

```
/system/script/add name="nl-rollback" source={...} 
/system/scheduler/add name="nl-rollback" interval=2m on-event="nl-rollback"
```

A timer on the router puts the old settings back if we do not confirm within 2 minutes.

---

## 15. How we build it

Part of Phase 4 in `PLAN.md`, weeks 12–17.

| Step | What | Days |
|---|---|---|
| 1 | Tables, and the address manager | 3 |
| 2 | Settings builder for RouterOS v6 and v7 | 5 |
| 3 | MikroTik driver (REST + binary API) | 5 |
| 4 | WireGuard on the server, with `wgctrl` | 3 |
| 5 | FreeRADIUS clients file + reload | 2 |
| 6 | Apply, diff, verify, rollback | 4 |
| 7 | Enrolment — the one line | 4 |
| 8 | **Walled garden test** | 4 |
| 9 | Health watching | 3 |
| 10 | `netlinkctl` | 3 |
| 11 | The website screens | 5 |
| 12 | Secret rotation | 2 |

**About 43 days for one person.** Roughly 6 weeks.

### Test it safely

We test against **CHR** — MikroTik's Cloud Hosted Router. It is real RouterOS, running in a virtual machine, free for testing.

So every change to the tool is tested against a real RouterOS before it touches a customer's router.

We keep one v6 and one v7 CHR for testing both versions.

---

## What this tool gives you

| Before | After |
|---|---|
| 30 minutes and an engineer to add a router | 5 minutes, anyone |
| Nobody knows what is on the server | One screen shows everything |
| Secret change = 2 weeks | 10 minutes, automatic every 90 days |
| Walled garden broken and nobody knows | Tested every day, alert when it breaks |
| Router changed by hand and forgotten | Found within an hour |
| One secret for many routers | A different one for each |
| Config files edited by people | Generated, never touched |

And one more, which matters for money:

**Your biggest launch risk — the walled garden — becomes a number you can watch every day.**

---

*Part of `PLAN.md` §8. Built in Phase 4.*
