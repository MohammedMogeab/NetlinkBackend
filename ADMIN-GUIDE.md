# How the team works with NetLink

Everything here is done from a laptop, with `netlinkctl`. Nobody needs a login
on the server.

That is the point of it. The server holds every RADIUS secret and every access
code key in the country. Before this, "can add a shop" and "can read every
secret we have" were the same permission — and once several people have root,
taking it back is an argument, not a decision.

---

## Get the tool

```bash
cd /path/to/netlinkbackend
make build
```

`netlinkctl` appears in `bin/`. Copy it somewhere on your PATH.

It needs to know where the server is:

```bash
export NETLINK_API=https://api.netlinks.dev      # production
export NETLINK_API=https://api-staging.netlinks.dev
```

## Sign in

```bash
netlinkctl login -phone +967771234567 -password '...'
```

The token is saved in `~/.netlink/token`, readable only by you. Sign in again
when it expires.

---

## Two roles

| | What it can do |
|---|---|
| **staff** | sites, routers, settle orders, read everything except the audit log |
| **admin** | all of that, plus operators, packages, logins, and the audit log |

The line is **money**, not seniority.

- Setting an operator's revenue share decides who gets paid how much.
- Creating a login decides who can do any of this at all.
- Reading the audit log means reading the record of everything anybody did —
  including your own mistakes.

Enrolling a router is field work. It happens every week, so it is staff.

Give most of the team **staff**. Two or three people get **admin**.

---

## The first admin

One account has to be made on the server, because creating a login through the
API needs a login. This is the only account that will not appear in the audit
log.

```bash
ssh mohammedmogeab@100.111.51.51
netlink-admin staff add -phone +967771234567 -name "Mohammed" \
                        -password '...' -role admin
```

After that, everybody else is created over HTTP:

```bash
netlinkctl staff add -phone +967771234568 -name "Ahmed" \
                     -password '...' -role staff \
                     -reason "new field engineer"
```

Tell them the password yourself. It is not printed and not stored — only its
Argon2id hash is.

---

## Adding an operator, a site and a router

This is the whole flow for one new shop.

### 1. The operator — the business that owns the routers

```bash
netlinkctl operator add -name "Al-Noor Internet" -share-bps 1500 \
                        -reason "signed today"
```

`-share-bps` is basis points. **1500 is 15%.** Never a decimal — a share stored
as `0.15` becomes `0.1499999` somewhere and then a payout that does not
reconcile.

It prints the operator id. Keep it.

### 2. The site — one shop, cafe or building

```bash
netlinkctl site add -operator <OPERATOR> -name "Main branch" -city Sanaa
```

### 3. The router

```bash
netlinkctl router add -site <SITE> -name "Counter" \
                      -nas nl-sanaa-01 -version 7.14.2 -board "hAP ac2" \
                      -out router.rsc
```

> **`-nas` is the one to get right.** A session is credited to an operator by
> the router's NAS-Identifier. Wrong here means the money goes to the wrong
> person. It cannot be changed later by pointing it at a different operator —
> the server refuses, because that is either a mistake or an attempt to
> redirect somebody's revenue.

> If the shop's hotspot profile is not the default `hsprof1`, add
> `-hotspot-profile <name>`. The script cannot guess it, and getting it wrong
> means the tunnel comes up, the router looks enrolled, and the hotspot never
> uses RADIUS.

`router.rsc` holds the RADIUS secret and the preshared key in the clear. The
router needs them. **Do not put it in a chat group and do not leave it on a
shared machine.** Delete it once it is applied.

### 4. The operator pastes it

Send the operator the script. They paste it into Winbox → New Terminal.

Two requirements before they do:

1. **RouterOS 7 or later.** Version 6 has no WireGuard and is refused.
2. **A hotspot must already exist** — `/ip hotspot setup` first. NetLink
   configures a hotspot; it does not create one.

Watch for `NetLink: configuration revision 1 applied` at the end.

### 5. Their key, then live

On the router:

```
/interface/wireguard print
```

Copy the `public-key`. Then:

```bash
netlinkctl router confirm -id <ROUTER> -key "<PUBLIC-KEY>"
```

The server side is rewritten **within a minute** by a timer on the server. You
do not run anything. Wait a minute, then:

```bash
netlinkctl router golive -id <ROUTER>
netlinkctl router show   -id <ROUTER>
```

### 6. Check it really works

`golive` today only checks that a key was recorded. It does **not** yet check
the tunnel, RADIUS or the walled garden — so check by hand:

```bash
ssh mohammedmogeab@100.111.51.51 'sudo wg show wg-netlink'
```

Look for a **`latest handshake`** against the new peer, and non-zero transfer.
That one line proves the endpoint, both keys, the firewall and the MTU.

Then have somebody connect a phone to the hotspot and log in with a real code.

---

## Every day

```bash
netlinkctl router list                     # everything, and where it got to
netlinkctl router list -status enrolling    # stuck, not yet live
netlinkctl router list -operator <ID>       # one operator's
netlinkctl operator list                    # with site and router counts
netlinkctl package list
```

`router list` shows `KEY waiting` for a router whose operator has not run the
script yet. That is the usual reason a new shop is not live.

---

## Packages

Admin only, because a package is a price.

```bash
netlinkctl package add -name-ar "١ غيغا" -name-en "1 GB" \
                       -price 150000 -days 30 -data-gb 1

netlinkctl package list
netlinkctl package retire -id <PACKAGE>
```

Two rules the tool enforces:

- **Arabic is not optional.** Most customers cannot read the English name, and
  a package they cannot read is a package they will not buy.
- **Leaving out `-data-gb` means unlimited. Zero is not unlimited** and is
  refused. A package sold with a zero data limit sells and then lets nobody
  online.

Retiring never deletes. Cards already sold reference the package for their
speed limits and validity, and a card whose package vanished cannot be
authenticated.

---

## `-reason`, and why to bother

Almost every command takes it:

```bash
netlinkctl operator set -id <ID> -share-bps 2000 \
                        -reason "renegotiated, see the signed addendum"
```

It is recorded with the action. In six months, *"the operator asked for the
router to be moved"* is worth more than knowing only that it was moved.

---

## The audit log

Admin only.

```bash
netlinkctl audit tail
netlinkctl audit tail -target <ROUTER>     # one thing's whole history
netlinkctl audit tail -actor <USER>        # one person's actions
netlinkctl audit tail -action router.enrolled
```

Every write records **who, what, when, the values before and after, and why**.

### Checking it has not been tampered with

```bash
netlinkctl audit verify
```

Each row carries the hash of the row before it. Removing a row, reordering two,
or editing a timestamp breaks the chain from that point on.

```
the audit log is intact
```

Anything else means a row was changed after it was written, and everything from
that position on cannot be relied on. It exits non-zero, so it can be a check
in a script.

> This is not protection against an attacker with the database and time — they
> can recompute the whole chain. It is protection against the realistic case:
> somebody with SQL access quietly changing one row to hide a mistake, and
> against a bug silently dropping entries.

**Nothing runs this on a schedule yet.** Until something does, run it yourself
once a week. An audit log nobody verifies is a log that only looks like
evidence — the chain could be broken for months and the first anyone knew of it
would be the day somebody needed it.

---

## Retrying safely

Every write sends an idempotency key. If your connection drops and you are not
sure whether the command worked, **run exactly the same command again.** The
server replays its first answer instead of doing the work twice, and says so:

```
(this request had already been done; replaying the first answer)
```

Changing any flag makes it a different request, and that one will be refused
rather than guessed at.

---

## What still needs the server

Two things, and only two.

| | Why |
|---|---|
| `netlink-admin staff add -role admin` | the first login, before any login exists |
| `netlink-provision` | `sync` writes `/etc/wireguard/wg-netlink.conf` and `clients.conf` and reloads two services — no API process can or should be able to do that |

You do not normally run `sync`. A systemd timer runs `netlink-provision
sync-if-changed` every minute. It compares before it applies, so FreeRADIUS is
only restarted when the client list actually changed — a `confirm` changes the
tunnel and not the client list, so bringing one router online no longer
interrupts logins at every other shop.

To see it:

```bash
systemctl list-timers netlink-sync.timer
journalctl -u netlink-sync.service --since '1 hour ago'
```

---

## When something is refused

The message says what is wrong and carries a request id:

```
error: revenue share 12000 is not between 0 and 10000 basis points
  (request a1a5c366...)
```

Give that id to whoever has server access and they can find the exact request
in the log.

| Message | What to do |
|---|---|
| `This account cannot do that.` | you need admin for that route |
| `Please sign in.` | `netlinkctl login` again |
| `another router already uses this NAS identifier` | the name is taken; it says by whom |
| `That is not a WireGuard public key` | 44 characters, from `/interface/wireguard print` |
| `no public key recorded yet, run confirm first` | the operator has not run the script, or you have not confirmed |
| `That request is still being processed` | your retry arrived before the first finished; wait and retry |

---

## What this does not do yet

Being clear, so nothing is assumed:

- **`golive` does not verify anything but the key.** No tunnel check, no RADIUS
  check, no walled garden check. That was the next phase and is not built.
- **Nothing reads the router.** There is no drift detection and no way to
  re-apply config to a router already enrolled — a change means enrolling
  again and pasting a new script.
- **No self-service.** The operator cannot enrol their own router with one
  line; somebody on the team has to send them a script.
- **No dashboard.** This tool is the interface.
- **No operator reports.** The data is all there and nothing reads it.
- **Nothing verifies the audit chain on a schedule.** Run it yourself.
