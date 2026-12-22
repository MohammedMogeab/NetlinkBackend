<div align="center">

<img src=".github/assets/mark.png" alt="" width="84" height="84">

# NetLink

**One prepaid code. Every hotspot. One balance.**

A complete prepaid Wi‑Fi platform — billing engine, RADIUS decision service,
router provisioning, two dashboards and a mobile app.

[![CI](https://github.com/MohammedMogeab/NetlinkBackend/actions/workflows/ci.yml/badge.svg)](https://github.com/MohammedMogeab/NetlinkBackend/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/license-Apache--2.0-d4a033)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![Docs](https://img.shields.io/badge/docs-netlinks.dev-e06c2b)](https://netlinks.dev/docs)

[**Documentation**](https://netlinks.dev/docs) ·
[Architecture](https://netlinks.dev/docs/architecture) ·
[Data model](https://netlinks.dev/docs/reference/data-model) ·
[Security](SECURITY.md) ·
[Contributing](CONTRIBUTING.md) ·
[Mobile app →](https://github.com/MohammedMogeab/netlink-app)

</div>

---

A customer buys one code. That code works at **any** hotspot on the network,
draws from **one** balance, and keeps working when they walk from one
neighbourhood to the next. Behind it sits a network of independently owned
routers whose owners each charge a different wholesale rate — and who each
have to be paid correctly for what they actually carried.

Most of the interesting engineering in this repository comes from those two
sentences being true at the same time.

## The idea in one picture

<div align="center">
  <img src=".github/assets/architecture.gif" alt="NetLink architecture: a login travelling from a device through the router and RADIUS layer into the Go services and PostgreSQL" width="100%">
</div>

<div align="center"><sub>

The orange path is a real login, in order. Lit cards are code in these
repositories; dim cards are software we run.
[High‑resolution still](.github/assets/architecture.png) ·
[source](diagrams/) — `npm run still`, `npm run gif` ·
[Excalidraw version](docs/public/diagrams/architecture.excalidraw)

</sub></div>

RADIUS is a wire format, and FreeRADIUS is very good at speaking it: reading
packets, checking each router's shared secret, handling retransmits. It is kept
for exactly that and nothing else — it is configured, not written, and it
decides nothing.

Every accept, reject, quota, cost and disconnect comes from `netlink-aaa`,
which FreeRADIUS reaches over HTTP on localhost through `rlm_rest`. The seam is
one HTTP status code:

```
200 → Access-Accept, with the attributes we returned
401 → Access-Reject
204 → nothing to add
```

That boundary is the whole design. The business rules live in Go where they can
be read, tested and changed on a branch, instead of in stored procedures that
run on every packet and cannot be run twice.

## What it looks like

<div align="center">

| | | | |
|:--:|:--:|:--:|:--:|
| <img src="docs/public/screenshots/app/en-01-home.png" width="190"> | <img src="docs/public/screenshots/app/en-02-connect.png" width="190"> | <img src="docs/public/screenshots/app/en-05-packages.png" width="190"> | <img src="docs/public/screenshots/app/en-06-my-code.png" width="190"> |
| Balance | Connect | Packages | The code |

</div>

The app is **Arabic‑first** — right‑to‑left by default, ten languages — and
is a separate repository: [**netlink-app**](https://github.com/MohammedMogeab/netlink-app).

<div align="center">

| Staff dashboard | Operator portal |
|:--:|:--:|
| <img src="docs/public/screenshots/web/dashboard-en-01-overview.png" width="430"> | <img src="docs/public/screenshots/web/portal-en-03-usage.png" width="430"> |
| Everything, audited | What a router carried, and what it earned |

</div>

<details>
<summary><b>More screens</b> — routers, finance, audit, and the Arabic interface</summary>

<br>

| | |
|:--:|:--:|
| <img src="docs/public/screenshots/web/dashboard-en-04-routers.png" width="420"> | <img src="docs/public/screenshots/web/dashboard-en-06-finance.png" width="420"> |
| Routers and their health | Finance |
| <img src="docs/public/screenshots/web/dashboard-en-08-audit.png" width="420"> | <img src="docs/public/screenshots/web/dashboard-ar-01-overview.png" width="420"> |
| The audit log | The same dashboard, in Arabic |

</details>

## How a login actually works

A customer types their code into the hotspot page. Eight things have to agree
before the internet turns on, and every one of them is a decision this code
makes:

```mermaid
sequenceDiagram
    autonumber
    participant D as Device
    participant R as MikroTik
    participant F as FreeRADIUS
    participant A as netlink-aaa
    participant P as PostgreSQL

    D->>R: code@realm
    R->>F: Access-Request (PAP)
    F->>A: POST /radius/authorize
    A->>P: look the code up by HMAC
    P-->>A: card, package, entitlements
    Note over A: is it active? expired?<br/>already in use elsewhere?<br/>is there balance left?
    A-->>F: Accept + Session-Timeout + Total-Limit
    F-->>R: Access-Accept
    R-->>D: online
    loop every 5 minutes
        R->>F: Interim-Update (bytes used)
        F->>A: POST /radius/accounting
        A->>P: convert to cost, decrement, extend the lease
    end
```

The **lease** in the last step is the part worth stealing. A card is held by
one session at a time, but the hold expires on its own. When a router loses
power mid‑session it cannot send a stop, and a naive design locks the customer
out of their own card until somebody intervenes. Here the lease simply runs
out and the next login succeeds.

Read the whole path, including what each failure looks like from the
customer's side, in [the login path](https://netlinks.dev/docs/architecture/login-path).

## Decisions that shaped the code

<table>
<tr><td width="34%"><b>Money is integers</b></td>
<td>Minor units — hundredths of a rial — everywhere inside the system, converted once at the edge. There is no <code>float64</code> in any billing path, and a test fails if one appears.</td></tr>

<tr><td><b>A gigabyte is 10⁹ bytes</b></td>
<td>Not 2³⁰, because that is what the wholesale agreements say. The 7.4% between the two definitions is real money at the end of a month.</td></tr>

<tr><td><b>Empty means unlimited</b></td>
<td>Zero means zero. A surprising amount of prepaid billing goes wrong on exactly this distinction.</td></tr>

<tr><td><b>The code is the credential</b></td>
<td>There is no second factor at a hotspot — the customer types one string. That assumption shapes how codes are generated, stored, logged and shown.</td></tr>

<tr><td><b>Every rate is weighted</b></td>
<td>Routers cost different amounts per GB. A customer's balance buys fewer bytes on an expensive one, and the owner is paid for what they carried.</td></tr>
</table>

### Cost weighting, concretely

Each operator has a wholesale rate. The system converts it into a **weight** in
basis points against a standard rate, so one balance can be spent across a
network of routers that cost different amounts:

```
weight = rate × 10000 / standard_rate
```

A router charging 142.00 where the standard is 150.00 gets a weight of
**9466** — so 1 GB there costs the customer 0.9466 GB of balance. The arithmetic
is integer throughout; the rounding rule and its edge cases are
[documented](https://netlinks.dev/docs/concepts/cost-weighting), because
getting it wrong by one basis point is a slow leak nobody notices.

## How the sensitive parts are handled

Codes are money. They are also the only thing standing between a stranger and
somebody's balance, so none of the usual shortcuts were taken.

**A code is never stored.** Not hashed-in-a-column, not encrypted-and-decrypted
on read — the plaintext does not exist in the database at all:

```mermaid
flowchart LR
    C["NLAHMED00000000"] --> L["code_lookup<br/><i>HMAC, indexed</i>"]
    C --> M["code_mac<br/><i>HMAC, verified</i>"]
    C --> E["code_encrypted<br/><i>for reprinting only</i>"]
    K(["key, outside<br/>the database"]) -.-> L
    K -.-> M
    K -.-> E
```

A stolen database dump yields no codes. The lookup is an indexed HMAC, so
finding a card is still one index hit rather than a table scan — the usual
reason people give up and store the plaintext.

| | |
|---|---|
| **Passwords** | argon2id, 64 MiB × 2 passes × up to 4 lanes, per-user salt |
| **Unknown accounts** | a sign-in for a phone number that does not exist is still verified, against a dummy hash, so the response time does not reveal which numbers are registered |
| **Card codes** | HMAC for lookup and verification, key held outside the database |
| **RADIUS secrets** | one per router, stored encrypted; a router cannot be given another's |
| **Tokens** | every session carries the *audience* it was minted at, and a test proves each role belongs to exactly one |
| **Audit log** | each row carries the hash of the row before it; `verify` walks the chain and names the first row that breaks it |
| **Secrets at rest** | sops‑encrypted, decrypted only in memory at deploy time |
| **CI** | gitleaks on every push, govulncheck on every dependency |

The audit chain is the one to look at if you only look at one. It makes
tampering **detectable** rather than merely discouraged: changing or deleting a
row invalidates every row after it, and the verifier says exactly where.

Known gaps are written down rather than hidden — see [SECURITY.md](SECURITY.md).

## Run it

Requires Go 1.26+ and Docker.

```bash
git clone https://github.com/MohammedMogeab/NetlinkBackend.git
cd NetlinkBackend

make db-up        # PostgreSQL + TimescaleDB in Docker
make migrate      # applies migrations/*.sql in order
docker compose up # the database and netlink-aaa together
```

Or run a service on its own:

```bash
go run ./cmd/netlink-aaa      # the RADIUS decision service
go run ./cmd/netlink-api      # the HTTP API behind the app and dashboards
go run ./cmd/netlink-jobs     # the reaper, statements, scheduled work
```

Every address comes from the environment, never from the code. Follow
[running locally](https://netlinks.dev/docs/guides/running-locally) to sign in,
issue a card and watch a simulated RADIUS login succeed — no router required.

```bash
make check        # vet + race + tests. Exactly what CI runs.
```

## What is in here

```
cmd/                netlink-api · netlink-aaa · netlink-provision
internal/
  domain/           the rules. No database, no network, no clock.
  store/            every SQL statement in the system
  api/              parse, authorise, call, render
  radius/           the AAA surface FreeRADIUS talks to
  provision/        routers, keys, walled garden
migrations/         35 files, forward-only
web/                staff dashboard   (React + Vite)
portal/             operator portal   (React + Vite)
landing/            the public site
docs/               this documentation, as a static site
deploy/             infrastructure, kept separate on purpose
```

Business rules live in `internal/domain` and are tested without a database.
Everything that touches SQL lives in `internal/store`. The split is enforced
in review, and it is why the billing rules can be read in an afternoon.

## Tests

**837 test functions** across 171 Go files. Run them with:

```bash
make test         # go test -p 1 ./...
```

The `-p 1` is a correctness setting, not a speed one: store and provisioning
tests share one database and each truncates the tables it uses. Plain
`go test ./...` produces deadlocks that look like real bugs and are not.

## The two repositories

| | |
|---|---|
| **[NetlinkBackend](https://github.com/MohammedMogeab/NetlinkBackend)** | this one — the engine, the dashboards, the documentation |
| **[netlink-app](https://github.com/MohammedMogeab/netlink-app)** | the customer app, React Native, Arabic-first, ten languages |

Start here. The app displays concepts — entitlements, weighting, leases — that
are defined and documented in this repository.

## Contributing

Issues and pull requests are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) covers
running the tests, the conventions that are not style, and what a good commit
message looks like here — the history is meant to be read.

Found a vulnerability? **Do not open an issue.** See [SECURITY.md](SECURITY.md).

## Licence

[Apache License 2.0](LICENSE). The licence covers the code; the NetLink name,
mark and domain are reserved — see [NOTICE](NOTICE).
