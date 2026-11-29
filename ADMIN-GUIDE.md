# How the team works with NetLink

Everything here is done from a laptop. Nobody needs a login on the server.

That is the point of it. The server holds every RADIUS secret and every access
code key in the country. Before this, "can add a shop" and "can read every
secret we have" were the same permission — and once several people have root,
taking it back is an argument, not a decision.

---

## Two ways in

**A browser:** <https://admin.netlinks.dev>

**Or the command line:** `netlinkctl`, below.

They are not two systems. The dashboard calls exactly the same endpoints as the
tool, with the same roles and the same audit log, so it does not matter which
one a change was made from — `netlinkctl audit tail` shows both.

The dashboard is in Arabic, with an English toggle in the top corner. Use it for
the things that are easier to read than to type: the morning list of routers
that are stuck, an operator's details, the audit log. Use `netlinkctl` when you
are doing the same thing twenty times, or scripting it.

Two things the dashboard cannot do, and will not learn to:

- **`sync`**, and anything else that writes files on the server. That is
  `netlink-provision` on the box, and it needs a shell. See
  *What still needs the server*.
- **Create the first admin.** Nothing can, until there is somebody to sign in
  as. See *The first admin*.

The rest of this guide is written with `netlinkctl` commands, because they are
exact and a screenshot is not. Every one of them has a button.

---

## Get the tool

**macOS and Linux:**

```bash
curl -fsSL https://get.netlinks.dev | sh
```

**Windows**, in PowerShell:

```powershell
irm https://get.netlinks.dev/install.ps1 | iex
```

That is the whole install. No Go, no repository, no build. It picks the right
build for your machine, checks it against a published SHA-256, and puts it on
your PATH.

**To upgrade, run the same command again.** It replaces the binary in one step,
so a failure part-way leaves the working one alone.

Check what you have:

```bash
netlinkctl -version
```

Always include that line when you report a problem. A year-old binary against a
current server produces failures that look like server faults.

<details>
<summary>Other ways, if you need them</summary>

Install somewhere specific:

```bash
curl -fsSL https://get.netlinks.dev | NETLINK_BIN=~/bin sh
```

Pin a version — useful if a new one misbehaves and you need to get back to work:

```bash
curl -fsSL https://get.netlinks.dev | NETLINK_VERSION=v1.0.0 sh
```

Build it yourself, from a clone of the repository with Go installed:

```bash
make build      # netlinkctl appears in bin/
```

A self-built binary reports its version as a commit hash with `-dirty` on the end
if the tree had uncommitted changes. That is deliberate — it should not claim to
be a release it is not.

</details>

### If you do not trust piping to a shell

Fair. Read it first — it is served as plain text:

```bash
curl -fsSL https://get.netlinks.dev -o install.sh
less install.sh
sh install.sh
```

Or skip it entirely and take the binary by hand. The checksums are published
next to it:

```bash
V=$(curl -fsSL https://get.netlinks.dev/VERSION)
curl -fsSLO "https://get.netlinks.dev/$V/netlinkctl-linux-amd64"
curl -fsSL  "https://get.netlinks.dev/$V/SHA256SUMS" | grep linux-amd64 | sha256sum -c -
chmod +x netlinkctl-linux-amd64
```

---

## Point it at a server

It needs to know where the server is:

```bash
export NETLINK_API=https://api.netlinks.dev      # production
export NETLINK_API=https://api-staging.netlinks.dev
```

If `NETLINK_API` is not set it uses `https://api.netlinks.dev`. **Check which one
you are pointed at before creating anything.** Nothing in the output says.

## Sign in

```bash
netlinkctl login -phone +967771234567 -password '...'
```

The token is saved in `~/.netlink/token`, readable only by you. Sign in again
when it expires — you will know because the next command says `Please sign in.`

For a script or a CI job, set `NETLINK_TOKEN` instead and skip `login`
altogether. It takes priority over the saved file.

```bash
NETLINK_TOKEN=$(cat ./ci-token) netlinkctl router list
```

Two things to know about `login`:

- The password is a flag, so it goes into your shell history. On a shared
  machine, prefix the command with a space if your shell is set up to skip those,
  or use `NETLINK_TOKEN`.
- If the account needs a one-time code, `login` will say so and refuse rather
  than saving an empty token. `netlinkctl` does not handle SMS codes. Staff and
  admin accounts do not need one.

---

## Two roles

| | What it can do |
|---|---|
| **staff** | sites, routers, settle orders, read everything except the audit log |
| **admin** | all of that, plus operators, packages, logins, and the audit log |

The line is **money**, not seniority.

- Setting an operator's cost per GB decides how much we pay them every month.
- Creating a login decides who can do any of this at all.
- Reading the audit log means reading the record of everything anybody did —
  including your own mistakes.

Enrolling a router is field work. It happens every week, so it is staff.

Give most of the team **staff**. Two or three people get **admin**.

### And two roles that are not the team

| | What it is |
|---|---|
| **customer** | everybody who registers in the app |
| **supplier** | a reseller. Sees **wholesale prices** on every package. |

**A supplier sees what we pay, so it sees our margin.** Nothing else is unlocked
by it today — wallets and stock are not built — but that alone is commercially
sensitive, and it is why the role is handed out and not requested.

Registration always creates a **customer**. It used to honour the role the app
asked for whenever the app asked for `supplier`, which meant anybody could
register as a supplier and read our buy prices from an endpoint that needs no
token at all. That is closed.

To make somebody a supplier, promote the account they already have:

```bash
netlinkctl user role -id 8f3c… -role supplier \
  -reason "signed the reseller agreement on 2026-09-26"
```

Admin only, and recorded in the audit log with the role it replaced. To take it
back, the same command with `-role customer`.

**If the app has a "register as a reseller" screen, it now produces an ordinary
customer.** That is the intended behaviour — they sign up, you check who they
are, then you promote them. Nobody is blocked from registering; they simply do
not get wholesale prices by asking.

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
netlinkctl operator add -name "Al-Noor Internet" -rate-minor-per-gb 15000 \
                        -reason "signed today"
```

`-rate-minor-per-gb` is **what we pay them for each GB our customers use**, in
minor units. `15000` is 150.00 YER per GB. We buy their bandwidth; this is the
price.

**A GB is 1,000,000,000 bytes**, not 2^30. The two differ by 7.4%, which on a
bandwidth bill is the difference between a margin and no margin — so it is
written into the operator agreement in words, not left to whichever one somebody
assumed.

Leave the flag out and they have **no rate**, which is normal: the paperwork
often comes before the price. An operator with no rate cannot be invoiced at the
end of the month, and every screen says so in words rather than showing a price
of zero.

`-rate-from YYYY-MM-DD` sets the date it applies from, in Aden time. The default
is today.

It prints the operator id — and only the id, on stdout, so `OP=$(netlinkctl
operator add -name ...)` works. Keep it.

### 2. The site — one shop, cafe or building

```bash
netlinkctl site add -operator <OPERATOR> -name "Main branch" -city Sanaa
netlinkctl site add -operator <OPERATOR> -name "Second branch" -city Sanaa \
                    -district "Hadda"
```

`-district` is optional and only for telling two sites in one city apart.

This also prints just the id.

### 3. The router

```bash
netlinkctl router add -site <SITE> -name "Counter" \
                      -nas nl-sanaa-01 -version 7.14.2 -board "hAP ac2" \
                      -out router.rsc
```

Without `-out` the script goes to stdout, so `> router.rsc` works too —
everything else is printed to stderr on purpose, so the file holds only the
script and the secrets in it never end up mixed into a log.

`-port` sets the router's own WireGuard listen port. Leave it out unless the shop
has something else on the default already.

> **`-nas` is the one to get right.** A session is credited to an operator by
> the router's NAS-Identifier. Wrong here means the money goes to the wrong
> person. It cannot be changed later by pointing it at a different operator —
> the server refuses, because that is either a mistake or an attempt to
> redirect somebody's money.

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
netlinkctl router list                      # everything, and where it got to
netlinkctl router list -status enrolling    # stuck, not yet live
netlinkctl router list -operator <ID>       # one operator's
netlinkctl router list -site <ID>           # one shop's
netlinkctl router show -id <ID>             # one router, in full

netlinkctl operator list                    # with site and router counts
netlinkctl site list                        # all sites, with router counts
netlinkctl site list -operator <ID>         # one operator's shops
netlinkctl package list
```

`router list` shows `KEY waiting` for a router whose operator has not run the
script yet. That is the usual reason a new shop is not live.

Router statuses you will see: **`enrolling`** (created, not yet live),
**`live`**, **`suspended`**, **`offline`**.

---

## Changing an operator

```bash
netlinkctl operator set -id <ID> -name "Al-Noor Internet Co."
netlinkctl operator set -id <ID> -status suspended -reason "not paying"
```

Admin only, because both touch whether a business is trading. Only the flags you
give are changed — the others are left alone.

**The cost per GB is not changed here.** It applies from a date, so it is not a
field you edit; see the next section.

---

## What we pay an operator per GB

```bash
netlinkctl operator rate  -id <ID> -minor-per-gb 30000 \
                          -from 2026-11-01 -reason "renegotiated"
netlinkctl operator rates -id <ID>
```

`-minor-per-gb` is minor units per 1,000,000,000 bytes. `30000` is 300.00 YER.
`-from` is a date in Aden time; the default is today. `-note` is free text kept
with the rate, for the detail `-reason` will not hold.

`operator rates` prints the history, newest first.

### Why it is dated instead of just a number

Because a single number rewrites the past. Raise a price on the 15th and every
day you have already billed is suddenly priced at the new rate — including months
you have already paid for.

So each rate is a row with a start date, and old ones stay. **The rate in force
on any day is the newest one starting on or before it.** Last March keeps March's
price, for ever.

```
150.00/GB from 2026-09-01     <- what September and October cost
300.00/GB from 2026-11-01     <- what November costs
```

### What you cannot do

**Change a rate whose date has already passed.** It may already have been
invoiced, and rewriting it changes what you owed for a settled month. The command
refuses it and tells you to add a new rate from a later date, which is how a
renegotiation is recorded.

**Today's** rate can still be corrected, as often as you like — nothing has been
billed with it yet, so a typo does not mean waiting a day.

### Why the month boundary is in Aden time

Yemen is UTC+3. A month that starts at midnight in UTC starts at 03:00 in Aden,
so three hours of every month would be billed in the wrong one — every month, on
both sides of an invoice. Every date in these commands is a civil date in
`Asia/Aden`.

| `-status` | Means |
|---|---|
| `pending` | signed up, not trading yet |
| `active` | normal. This is what a new operator gets |
| `suspended` | temporarily stopped |
| `ended` | finished, kept for the records |

Anything else is refused by name, so a typo tells you what the four are instead
of failing strangely.

> **Suspending an operator does not turn their routers off.** It is a business
> status and nothing else reads it. Authentication only ever asks whether the
> *router* is live, so customers at a suspended operator's shops stay online and
> keep spending balance the operator will be credited for.
>
> There is **no command at all** for stopping one router — not here and not on the
> server. Today it needs somebody with database access to set the router's status
> by hand. If you need this, say so; it is a small thing to add and nobody has
> needed it yet.

---

## Packages

Admin only, because a package is a price.

```bash
netlinkctl package add -name-ar "١ غيغا" -name-en "1 GB" \
                       -price 150000 -days 30 -data-gb 1

netlinkctl package list          # on sale
netlinkctl package list -all     # including retired ones
netlinkctl package retire -id <PACKAGE>
```

`-price` is in minor units with **no decimal point** — `150000` is 150,000
rials. `-days` is how long the card lives **once it is first used**, not from the
day it was sold.

### The limit

A package is limited by data, by time, by both, or by neither.

```bash
-data-gb 1        # 1 GB, then it stops
-hours 5          # 5 hours of connected time
-data-gb 1 -hours 5   # whichever runs out first
# neither flag    # unlimited
```

- **Arabic is not optional.** Most customers cannot read the English name, and a
  package they cannot read is a package they will not buy.
- **Leaving a flag out means unlimited. Zero is not unlimited** and is refused. A
  package sold with a zero data limit sells and then lets nobody online.
- A package must expire: `-days` is required.

### Speed, and the default that will surprise you

```bash
-up-mbps 2 -down-mbps 4
```

**Those are the defaults, and they apply whether or not you type them.** Every
package you have created so far is 2 Mbps up and 4 Mbps down. If you are selling
a premium package, you have to say so:

```bash
netlinkctl package add -name-ar "١٠ غيغا سريع" -name-en "10 GB fast" \
                       -price 900000 -days 30 -data-gb 10 \
                       -up-mbps 10 -down-mbps 20
```

These are the speeds RADIUS hands the router per session, so they take effect on
the customer's next login and cannot be changed for a card already sold.

### Region

```

### Correcting a package

A package used to be permanent once created, and that cost real money: one
was created with a ten-minute re-login interval and every customer on it
retyped a fifteen-character code six times an hour for six weeks, because
nothing could change it.

Only the flags you pass are sent. Everything else is left alone.

```
netlinkctl package edit -id 832fd5c4-... -session-minutes 240   -reason "ten minutes was a test value nobody changed back"
```

Removing a limit is its own flag, because a flag with no value cannot tell
"leave it alone" from "make it unlimited":

```
netlinkctl package edit -id 832fd5c4-... -unlimited-time -default-session   -reason "sell a gigabyte, not a gigabyte-or-twelve-hours"
```

**Cards already sold keep what they were sold.** Their data, time, speeds and
timeouts were copied onto the card when it was bought. The one exception is
validity, which is read from the package for a card nobody has used yet — so
shortening validity shortens unactivated cards too.

Price is not here. That is `package price`, which refuses a price at or below
what a gigabyte costs you unless you say so explicitly.
bash
-region sanaa     # or aden; leave it out for everywhere
```

Leave it out unless you are deliberately selling something in one city only.

### Retiring

Retiring never deletes, and it is quiet if the package was already retired — so
running it twice is safe. Cards already sold keep working: they reference the
package for their speed limits and validity, and a card whose package vanished
cannot be authenticated at all.

### Two timeouts, and when they matter

```bash
-idle-minutes 30       # close a session that stops passing traffic
-session-minutes 120   # make the customer type the code again
```

Both are off unless you set them.

**`-idle-minutes` matters on any package sold by the hour.** Without it, a
customer connects, walks out of the cafe, and his 5 hours keep draining while
nothing is being downloaded. Thirty minutes is a reasonable value.

**`-session-minutes` is a safety net for one situation:** the tunnel breaks and
the router keeps serving customers while we can neither see nor reach it. How
much that costs depends on what the router can enforce alone:

| Package | Suggested |
|---|---|
| limited data | the router enforces the data cap itself, so exposure is near zero — 12 hours (`720`) |
| **unlimited** | the router has nothing to enforce. This is the only control left — 1 to 2 hours (`60`–`120`) |

It does not touch the customer's balance. It only makes them log in again.

---

## Paying an operator: the monthly statement

At the end of each month you work out what each operator is owed for the
bandwidth our customers used at their routers, and pay it.

### 1. Look at it first

```bash
netlinkctl statement preview -operator <ID>
netlinkctl statement preview -operator <ID> -period 2026-09 -lines
```

`-period` is the month as `YYYY-MM`. Leave it out and it uses **the month that
just finished**, which is the one you normally want. `-lines` prints the
breakdown: one row per day per router.

A preview is computed fresh every time and **stored nowhere**. Run it as often
as you like.

### 2. Issue it

```bash
netlinkctl statement issue -operator <ID> -period 2026-09 \
                           -note "paid by transfer on the 5th" \
                           -reason "September, agreed on the call"
```

Admin only. This is the moment the number becomes something we owe, so it is
**frozen**: from here on the statement says the same thing for ever, even if
late usage arrives for that month afterwards.

There is no undo. A month can only be issued **once** — trying again is refused,
because two statements for one month means paying twice and the second one looks
just as official as the first.

### 3. Mark it paid

```bash
netlinkctl statement list
netlinkctl statement list   -operator <ID>
netlinkctl statement show   -id <STATEMENT>
netlinkctl statement status -id <STATEMENT> -status paid -reason "transfer 4471"
```

`-status` is `issued`, `disputed` or `paid`. Marking it paid records **when**.

### Why you cannot edit the amount

If an operator disagrees, mark it `disputed` and sort it out. The amount does not
change, because an invoice that changes when somebody complains is not a record
of anything. If the number really was wrong, the fix is a correction on the next
month's statement, with a `-note` saying why.

### When to run it

**Not on the 1st.** Late `Accounting-Stop` packets and the stale-session reaper
are still adding usage to the month that just ended. The 2nd or the 3rd gives a
settled number.

A month that has not finished yet cannot be issued at all — the command refuses
it, because a partial number frozen for ever is the worst of both.

### What the statement tells you

```
Al-Noor Internet — 2026-09  [issued, paid]
  covers      2026-09-01 to 2026-10-01 (Aden)
  billed      1483.220 GB
  amount      YER 222483.00
  id          7f3c...
```

- **billed** is upload plus download, in GB of 1,000,000,000 bytes.
- **amount** is each day priced at the rate in force *that day*. If you changed
  the rate mid-month, the two halves are billed differently and the breakdown
  shows it.
- **covers** is a half-open range: the 1st of October is *not* in September.

Sometimes there is one more line:

```
  WARNING     12.400 GB could not be charged to any card, and we pay for it anyway
```

That is traffic that arrived for a code we could not find — so no customer was
billed for it, and the operator still charges us. A small number is normal. A
large or growing one means something is wrong, usually a router sending
`User-Name` in a format we do not recognise. Worth chasing, because it is pure
loss.

### 4. Record what they invoiced

When the operator sends their own invoice, write it down next to ours:

```bash
netlinkctl statement claim -id <STATEMENT> -gb 1483.22 -amount-minor 22248300 \
                           -note "their invoice 4471" \
                           -reason "arrived by email on the 4th"
```

`-gb` is what **they** say they served, in GB of 1,000,000,000 bytes.
`-amount-minor` is what they are asking for, exactly as their invoice says it —
not recomputed from their GB. If they have applied the rate differently, that is
the thing worth seeing.

Our numbers do not change. Both sit side by side:

```
Al-Noor Internet — 2026-09  [issued, paid]
  billed      1483.220 GB
  amount      YER 222483.00
  they claim  1501.400 GB, YER 225210.00
  difference  +1.23% (+18.180 GB)
  on amount   YER 2727.00
```

### The two numbers will never match, and that is fine

A router counts bytes on its own interface. We count what a RADIUS session
reported. They are measuring different things:

- **layer-2 overhead** is on their counter and not on ours
- **traffic before a customer logs in**, and anything in the walled garden,
  crosses their router belonging to no session at all
- **a lost `Accounting-Stop`** means we recorded less than really happened —
  which is exactly what the "could not be charged" line is telling you

So the question is never *do they agree*. It is **do they disagree by more than
usual**, which is why both numbers are kept for every month instead of compared
once in a spreadsheet. The month somebody is busy is the month that does not get
done.

A **positive** difference means they claim more than we counted. That is the
normal direction. A **negative** one is rarer and more interesting: it usually
means we are counting something twice.

### What to check when a month looks wrong

1. **The "could not be charged" figure for that month.** Those bytes are on their
   invoice and not in our total, so they explain part of every gap. A large or
   growing number usually means a router is sending `User-Name` in a format we do
   not recognise.
2. **The day-by-day breakdown**, against theirs. One bad day is a router problem;
   every day being off by the same percentage is a measurement difference.
3. **Whether the rate changed mid-month.** Our statement prices each day at the
   rate in force that day. If they billed the whole month at one rate, the bytes
   will agree and the amount will not.

If you cannot resolve it, mark the statement `disputed` and pay nothing until you
can. The amount never changes; a correction goes on next month's statement with a
note saying why.

---

## Cutting a customer off

Until now, nothing could end a session that was already running. A card you
disabled kept working. A card whose validity ran out kept working. Both only
stopped when the customer happened to reconnect — which on an unlimited package
could be hours.

That is fixed, and it needs nothing from you: two jobs run every minute in
`netlink-jobs`.

```
session.sweep       finds open sessions whose card is disabled or expired
session.disconnect  sends the router a RADIUS Disconnect-Request on port 3799
```

**Data running out was already handled** and still is, by the router itself, from
the limit we send it at login. What these two add is everything a date or an
admin decision causes, which no packet ever announced.

### What it needs to work

`PROVISION_VAULT_KEY` must be set for `netlink-jobs`. It is what opens each
router's RADIUS shared secret, and without the secret no Disconnect-Request can
be signed.

If it is missing, the jobs are **not scheduled at all** and the log says so once
at start-up:

```
PROVISION_VAULT_KEY is not set, so no router's shared secret can be opened
and sessions cannot be cut off.
```

That is deliberate. Scheduling work that can only fail would bury every real
failure in a minute-by-minute stream of the same error.

### When a customer stays online anyway

Three different problems, and the session row tells you which:

| What you see | What it means |
|---|---|
| nothing requested | nothing decided this session should end |
| requested, never sent | we decided and could not deliver — tunnel down, router off, or the shared secret will not open |
| sent, still connected | the router took the packet and ignored it. A RouterOS or configuration problem |

The alert to watch is on the middle one. Every session in that state is a
customer using data on a card you have already decided to stop.

### What the router answers

A **Disconnect-NAK** — "I have no such session" — is recorded as `refused` and is
**not** a failure. It almost always means the customer had already gone, which is
the outcome you wanted, reached without you.

A reply that is not signed with the router's shared secret is recorded and
flagged. It means either the secret is wrong or something else on the tunnel is
answering for the router, and both are worth looking at the same day.

### Retrying

Five attempts, one a minute. After that the session is left alone and counted as
undeliverable: a router that has been unreachable for five minutes is not coming
back inside the window that matters, and the session closes on its own once the
stale-session reaper notices it stopped reporting.

---

## `-reason`, and why to bother

Almost every command takes it:

```bash
netlinkctl operator rate -id <ID> -minor-per-gb 30000 \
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
netlinkctl audit tail -limit 200           # default is 30
```

Filters combine, so `-actor <USER> -action operator.updated` answers "what did
this person change about operators".

Every write records **who, what, when, the values before and after, and why**.
The `WHO` column shows a name for a person and `system` for a timer or a
command-line tool, which have no login.

The actions you will see:

| | |
|---|---|
| `operator.created`, `operator.updated` | |
| `site.created` | |
| `router.enrolled`, `router.confirmed`, `router.went_live` | |
| `package.created`, `package.retired` | |
| `staff.created` | |
| `order.settled` | a card was issued; the target is the order |
| `config.synced` | the timer on the server, not a person |

That is the whole list. If an action is not there, it is not recorded.

`audit tail` shows only a summary line. The before-and-after values are recorded
but not printed by the tool — reading those needs the API directly or database
access.

### `order.settled`, the one to watch

`POST /v1/orders/{id}/settle` is the staff-only stand-in for a payment provider.
It marks an order paid and hands out a card with a real code — so it is the one
place in the whole system where somebody creates something worth money by typing.

```bash
netlinkctl audit tail -action order.settled
```

The row names the staff member, the order, and the card that came out of it, and
says whether it was a top-up. It is written **inside the same transaction as the
card**, so a card that exists always has a row saying who caused it to exist —
there is no window where one is there and the other is not.

It never contains the code. Nobody can read a customer's code out of the audit
log, and a test checks the whole row for it.

> Not exposed by the tool yet: filtering by time. The API takes `since` and
> `until`, so `-limit` is the only way to go further back for now.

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
error: a rate of 0 is not a price; what we pay per GB must be more than zero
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
| `"suspend" is not an operator status` | it lists the four; you probably want `suspended` |
| `nothing to change: give -name or -status` | `operator set` with no change to make |
| `a rate from <date> is already in the past and may have been billed at` | Add a new rate from a later date |
| `That month has already been invoiced for this operator.` | Open the statement that exists; a month is issued once |
| `the month starting <date> has not finished yet` | Wait until it is over — the 2nd or 3rd |
| `there is N bytes of usage on <date> but no agreed rate for that day` | Set a rate covering that day, then issue |
| `no token came back` | that account needs an SMS code, which this tool does not do |
| `not signed in` | no token yet; run `netlinkctl login` |

---

## Every command, every flag

The complete list. `netlinkctl` with no arguments prints a short version of this.

**Bold** is required. Everything else is optional, with its default shown.

### login

| | |
|---|---|
| `netlinkctl login` | **`-phone`** **`-password`** |

### operator — admin, except `list`

| | |
|---|---|
| `operator add` | **`-name`** `-rate-minor-per-gb 0` `-rate-from` `-reason` |
| `operator list` | *(staff)* |
| `operator set` | **`-id`** `-name` `-status` `-reason` |
| `operator rate` | **`-id`** **`-minor-per-gb`** `-from` `-note` `-reason` |
| `operator rates` | **`-id`** |
| `statement preview` | **`-operator`** `-period` `-lines` |
| `statement issue` | **`-operator`** `-period` `-note` `-reason` |
| `statement list` | `-operator` |
| `statement show` | **`-id`** |
| `statement status` | **`-id`** **`-status`** `-reason` |
| `statement claim` | **`-id`** **`-gb`** **`-amount-minor`** `-note` `-reason` |

`operator set` changes only the flags you give. `operator rate` refuses 0, which is
why it is left alone unless named rather than defaulted to zero.

### site — staff

| | |
|---|---|
| `site add` | **`-operator`** **`-name`** **`-city`** `-district` `-reason` |
| `site list` | `-operator` |

### router — staff

| | |
|---|---|
| `router add` | **`-site`** **`-name`** **`-nas`** **`-version`** `-board` `-port` `-hotspot-profile` `-out` `-reason` |
| `router confirm` | **`-id`** **`-key`** `-reason` |
| `router golive` | **`-id`** `-reason` |
| `router list` | `-operator` `-site` `-status` |
| `router show` | **`-id`** |

`-status` takes `enrolling`, `live`, `suspended` or `offline`.

### package — admin, except `list`

| | |
|---|---|
| `package add` | **`-name-ar`** **`-price`** **`-days`** `-name-en` `-data-gb` `-hours` `-up-mbps 2` `-down-mbps 4` `-region` `-session-minutes` `-idle-minutes` `-reason` |
| `package edit` | **`-id`** `-name-ar` `-name-en` `-days` `-data-gb` `-hours` `-up-mbps` `-down-mbps` `-region` `-session-minutes` `-idle-minutes` `-unlimited-data` `-unlimited-time` `-default-session` `-no-idle` `-reason` |
| `package list` | `-all` *(staff)* |
| `package retire` | **`-id`** `-reason` |

### staff — admin

| | |
|---|---|
| `staff add` | **`-phone`** **`-name`** **`-password`** `-role staff` `-reason` |

`-role` takes `staff` or `admin`. A typo is refused rather than defaulted —
quietly becoming the lower privilege is a confusing permission failure a week
later, and quietly becoming the higher is much worse.

### user — admin

| | |
|---|---|
| `user role` | **`-id`** **`-role customer\|supplier`** **`-reason`** |

`-reason` is **required here**, unlike everywhere else. On this action the reason
is the record: "became a supplier" without one tells a reader nothing they could
not already see from the role.

`-role` takes only `customer` or `supplier`. It cannot make staff or admin —
those are `staff add`, with a password somebody hands over deliberately. Keeping
them apart is the point: "give this reseller wholesale prices" and "give this
person the keys" must not be the same command.

Setting the role an account already has is **not** an error and writes nothing. A
script that runs twice is not a mistake, but an audit log is only worth reading
if every line in it means something changed.

### audit — admin

| | |
|---|---|
| `audit tail` | `-target` `-actor` `-action` `-limit 30` |
| `audit verify` | |

### Environment

| | |
|---|---|
| `NETLINK_API` | default `https://api.netlinks.dev` |
| `NETLINK_TOKEN` | a token, used instead of `~/.netlink/token` |

### What it prints where

This is worth knowing if you script any of it.

- **stdout** is the answer: an id from `add`, a table from `list`, the config
  script from `router add` when `-out` is not given.
- **stderr** is everything else — progress, warnings, the "what to do next"
  note, and the replay notice.

So `OP=$(netlinkctl operator add -name "X")` gives you the id and nothing else,
and `netlinkctl router add ... > router.rsc` gives a file holding only the
script.

**Exit codes:** `0` for success, `1` for a refusal or a broken audit chain, `2`
for a command or flag that does not exist.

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
- **No operator reports.** The data is all there and nothing reads it. This is
  the biggest gap the dashboard has, because it is the one screen an operator
  would ask for — and so the dashboard is still for the team only.
- **The dashboard is read-and-write, not a monitor.** It shows what the database
  says. No graphs, no live sessions, no alerting; those are Grafana, from
  `monitoring.yml`.
- **Nothing verifies the audit chain on a schedule.** Run it yourself.
- **No way to stop one router,** or to turn off a suspended operator's routers.
  It needs database access today.
- **Nothing can be deleted.** No `operator remove`, no `site remove`, no
  `router remove`. Retiring a package and suspending an operator are as far as it
  goes, which is deliberate for anything a sold card points at — but it does mean
  a mistyped site stays in the list for ever.
- **`audit tail` cannot filter by date.** `-limit` is the only way back.
