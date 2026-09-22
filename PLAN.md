# NetLink — The Plan

**Date:** 22 September 2026
**Status:** For review

This document is written in simple English on purpose.

### Scope

**This plan is the backend only.**

The mobile app is finished and is not part of this work. We do not change it, and we do not ask the app team for anything.

`API.md` is the line between us. The app already speaks it. **Our job is to build a server that answers it correctly.** If we ever want to change `API.md`, that is a separate conversation with the app team — not part of this plan.

---

## Contents

1. [What we are building](#1-what-we-are-building)
2. [What is wrong today](#2-what-is-wrong-today)
3. [The decisions](#3-the-decisions)
4. [The architecture](#4-the-architecture)
5. [The server](#5-the-server)
6. [The database](#6-the-database)
7. [FreeRADIUS and the Go brain](#7-freeradius-and-the-go-brain)
8. [netlink-provision — the router tool](#8-netlink-provision--the-router-tool)
9. [The two dashboards](#9-the-two-dashboards)
10. [Security](#10-security)
11. [How we deploy](#11-how-we-deploy)
12. [Growing in the future](#12-growing-in-the-future)
13. [What we build, in order](#13-what-we-build-in-order)
14. [Decisions I need from you](#14-decisions-i-need-from-you)

---

## 1. What we are building

NetLink joins many small MikroTik hotspots into one network.

A customer buys one code. That code works at **any** NetLink hotspot in the country. One balance, everywhere.

Four groups of people use the system:

| Who | What they do |
|---|---|
| **Customer** | Buys a package. Gets a code. Connects at any hotspot. |
| **Supplier** | A shop. Buys packages cheap, sells them to walk-in customers. |
| **Operator** | Owns the MikroTik router. Earns money when people use his hotspot. |
| **NetLink (you)** | Runs the platform. |

We already have:
- The mobile app (built, working against a fake server)
- Good product documents (`PRD.md`, `SRS.md`, `API.md`)
- A working test with 3 routers

We do **not** have: the real server. That is what we build.

---

## 2. What is wrong today

The test system works. But it cannot grow. Here is why.

### The main problem

**The business rules are inside the database.**

Rules like "when a card is accepted, make it active" are written as MariaDB triggers and stored procedures.

This is bad because:

| Problem | Result |
|---|---|
| Nobody can read them | New people cannot understand the system |
| Nobody can test them | You find bugs in production, with real customers |
| They run on every packet | The system becomes slow |
| They cannot do difficult things | Unlimited packages do not work |
| You can never split the database | Growing becomes impossible |

### Other problems found

| # | Problem | How bad |
|---|---|---|
| 1 | A password is written in plain text in a file in your workspace | **Critical** |
| 2 | Sessions over 4 GB are counted wrong — **you are losing money now** | **Critical** |
| 3 | Nothing can disconnect a customer (no CoA) | **Critical** |
| 4 | Codes are stored so they can be read. Someone who copies the database gets working vouchers. | **Critical** |
| 5 | Routers can attack each other through the tunnel | High |
| 6 | When a router loses power, the customer is locked out of his own card | High |
| 7 | Every login reads the whole usage history | High |
| 8 | Unlimited packages do not work | High |
| 9 | The database cannot store a top-up | High |
| 10 | Router config is edited by hand, and is already wrong | High |

### About problem 2 — read this one

RADIUS counts data in a number that stops at 4 GB. After 4 GB it goes back to zero and starts again. The real total comes in a second number.

If your system only reads the first number, then **every session bigger than 4 GB is counted wrong**.

Your 5 GB and 10 GB packages are the ones you most want to sell. They are the ones counting wrong.

This must be checked this week.

---

## 3. The decisions

| Question | Decision |
|---|---|
| Language on the server | **Go** |
| Language for the websites | **TypeScript + Next.js** |
| Database | **PostgreSQL + TimescaleDB** |
| RADIUS | **Keep FreeRADIUS.** Move the rules into Go. |
| Where the servers are | **the cloud provider. Nothing in Yemen.** |
| How many servers | **One** (plus one small one for testing) |
| Web server | **Nginx** |
| Containers | **Docker Compose** |
| Server setup | **Ansible** |
| Code pipeline | **GitHub Actions** |
| Monitoring | **Grafana Cloud** (free plan) |
| Secrets | **SOPS** |
| SSH | **Tailscale only. Port 22 closed.** |
| Kubernetes | **No** |
| Redis | **No** (not needed with one server) |
| Kafka / NATS | **No** |

**Cost: about €45 per month.**

### Why Go

- It makes **one file** that you copy to a server and run. Nothing to install.
- It is fast.
- Many engineers know it.
- Good for network programs.

### Why PostgreSQL and not MariaDB

- Better for money and correctness.
- **TimescaleDB** works with it. This calculates the usage totals in advance, so reports are fast.
- Better tools for growing later.

The usual reason to keep MariaDB is that FreeRADIUS works well with it. But FreeRADIUS will not talk to the database at all any more. So that reason is gone.

### Why we keep FreeRADIUS

I first said we should write our own RADIUS server. That was wrong. FreeRADIUS already works for you, your team knows it, and it handles all the difficult protocol details.

The problem was never FreeRADIUS. The problem is that the rules are in SQL.

So: FreeRADIUS stays. The rules move to Go.

---

## 4. The architecture

### The simple idea

**FreeRADIUS speaks the language. Go makes the decisions.**

```
   Customer types his code at the hotspot
                │
                ▼
          MikroTik router
                │  RADIUS, inside WireGuard
                ▼
        ┌────────────────┐
        │   FreeRADIUS   │   speaks RADIUS. Nothing else.
        └───────┬────────┘
                │  HTTP, on the same machine
                ▼
        ┌────────────────┐
        │  netlink-aaa   │   the brain. Go code.
        │      (Go)      │   Is the card valid?
        └───────┬────────┘   How much is left?
                │            What speed?
                ▼
        ┌────────────────┐
        │   PostgreSQL   │
        └────────────────┘
```

FreeRADIUS uses a module called `rlm_rest`. Instead of asking SQL, it asks our Go program over HTTP.

The Go program answers: yes or no, and with what limits.

### What each part does

| Part | Job |
|---|---|
| **MikroTik** | Gives internet. Stops people who are not allowed. |
| **WireGuard** | Protects the RADIUS messages between router and server. |
| **FreeRADIUS** | Reads RADIUS packets. Checks the router's secret. Handles repeats. |
| **netlink-aaa (Go)** | Decides. Holds all the business rules. |
| **PostgreSQL** | Keeps everything: customers, cards, money, usage. |
| **netlink-api (Go)** | Talks to the mobile app. |
| **Nginx** | Receives HTTPS from the app and the websites. |

### The whole platform

| Program | Job |
|---|---|
| `netlink-aaa` | The AAA brain. Answers FreeRADIUS. Disconnects customers. |
| `netlink-api` | The API for the mobile app. |
| `netlink-billing` | Orders, payments, supplier wallets. |
| `netlink-ledger` | The record book: entitlement and usage. |
| `netlink-provision` | Manages routers, WireGuard, FreeRADIUS config. |
| `netlink-settle` | Calculates operator earnings. |
| `netlink-notify` | SMS, WhatsApp, push. |
| `netlink-jobs` | Work on a timer: expiry, reports, reconcile. |

All of them are Go. At the start they run as **one program** with clear parts inside. We split them into separate programs only when there is a real reason.

### One important idea: the lease

Before a customer connects, the system takes a **lease** on his card.

A lease is a lock with a time limit. Example:

> *Card `NLAHMED0000` is now used at router R7. Nobody else can use it. This lock ends in 10 minutes unless it is renewed.*

**Why this is good:**

| Problem | How the lease fixes it |
|---|---|
| Same code used on two phones | Impossible. Only one lease exists. |
| Router loses power → customer locked out forever | The lease ends by itself. The customer is free again. |
| Need to read all history to know the balance | Not needed. The lease carries the allowance. |

Your system now uses `Simultaneous-Use` for this. It does not work well. When a router loses power, the customer is locked out of a card he paid for. The lease fixes that.

The lease lives in PostgreSQL. One table.

---

## 5. The server

### One server

| | |
|---|---|
| Provider | the hosting provider |
| Type | CCX23 — 4 dedicated CPU, 16 GB RAM, NVMe disk |
| System | Ubuntu 24.04 LTS |
| Price | about €30/month |

Use **dedicated** CPU, not shared. PostgreSQL is on this machine, and databases work badly on shared CPU.

### What runs on it

```
┌──────────────────────────────────────────┐
│            ONE SERVER                    │
│                                           │
│  Nginx                    (Docker)        │
│  FreeRADIUS               (Docker)        │
│  netlink-aaa              (Docker)        │
│  netlink-api, billing,    (Docker)        │
│  ledger, provision,                       │
│  settle, notify, jobs                     │
│  WireGuard                (on the host)   │
│  PostgreSQL + TimescaleDB (on the host)   │
└──────────────────────────────────────────┘
```

**PostgreSQL is not in Docker.** The database is the one thing you must never lose. Installing it normally makes backups, tuning and repair simpler.

**WireGuard is not in Docker.** It works with the Linux kernel directly. Simpler and faster outside a container.

### Also

| | Price |
|---|---|
| Small test server (CPX11) | €5 |
| Backup storage (Storage Box) | €4 |
| Monitoring (Grafana Cloud free) | €0 |

**Total: about €45/month.**

### How much it serves

**Important:** the customer's internet does **not** pass through our server. Only small RADIUS messages pass.

| | |
|---|---|
| Logins per second it can do | 2,000+ |
| Logins per second you need at 500 routers | 7 |
| People online at the same time | 25,000 comfortable |
| Routers | **500 comfortable** |

Your Year-1 plan is 500 routers. One server covers all of it.

---

## 6. The database

### Rules we follow

1. **Money and balance are a list of lines, not one number.** Every change is a new row. The current total is also saved, ready to read.
2. **Empty means unlimited. Zero means zero.** (Today zero means unlimited, and this is a bug.)
3. **IDs are UUIDv7.** Not 1, 2, 3. So that any machine can make an ID, and two databases can never make the same one.
4. **Every big table carries `operator_id` and the time.** So we can split it later if we need to.
5. **Money is a whole number** (for example 150000 = 1500.00 YER) plus a currency code. Never a decimal number.

### The tables

```sql
-- ─── People and companies ────────────────────────────────

users (
  id            uuid primary key,          -- UUIDv7
  phone_e164    text unique not null,      -- +967771234567
  phone_hash    bytea not null,            -- for contact matching
  full_name     text not null,
  email         text,
  role          text not null,             -- customer | supplier
  locale        text not null default 'ar',
  region        text,                      -- sanaa | aden
  status        text not null,             -- active | suspended
  password_hash text not null,             -- Argon2id
  created_at    timestamptz not null
)

operators (
  id                uuid primary key,
  legal_name        text not null,
  contact_user_id   uuid references users(id),
  revenue_share_bps int not null,          -- 1500 = 15%
  status            text not null,
  onboarded_at      timestamptz
)

sites (
  id          uuid primary key,
  operator_id uuid not null references operators(id),
  name        text not null,
  city        text not null,
  district    text,
  latitude    double precision,
  longitude   double precision,
  status      text not null
)

routers (
  id               uuid primary key,
  site_id          uuid not null references sites(id),
  operator_id      uuid not null references operators(id),
  name             text not null,
  nas_identifier   text unique not null,
  routeros_version text,
  status           text not null,
  last_seen_at     timestamptz
)

-- ─── What we sell ────────────────────────────────────────

packages (
  id                 uuid primary key,
  name               jsonb not null,        -- {"ar": "...", "en": "..."}
  price_minor        bigint not null,
  currency           text not null,
  region             text,

  data_limit_bytes   bigint,                -- NULL = unlimited
  time_limit_seconds bigint,                -- NULL = unlimited
  validity_seconds   bigint not null,

  upload_bps         bigint not null,
  download_bps       bigint not null,
  is_active          boolean not null,
  sort_order         int not null,

  check (data_limit_bytes   is null or data_limit_bytes   > 0),
  check (time_limit_seconds is null or time_limit_seconds > 0)
)
```

Look at `data_limit_bytes`. It can be **empty** (NULL). Empty means unlimited. This one change fixes the unlimited package problem.

```sql
-- ─── The card (the customer's code) ──────────────────────

cards (
  id                  uuid primary key,
  owner_user_id       uuid references users(id),
  operator_id         uuid references operators(id),

  code_mac            bytea not null,        -- HMAC of the code, NOT the code
  code_lookup         bytea not null unique, -- to find it fast
  vanity_part         text,                  -- "AHMED" — not secret
  realm               text not null,

  status              text not null,         -- unused | active | expired
                                             -- | disabled | replaced
  expire_reason       text,                  -- data | time | validity
  activated_at        timestamptz,
  expires_at          timestamptz,

  replaced_by_card_id uuid references cards(id),
  replaces_card_id    uuid references cards(id),
  issued_by_order_id  uuid,
  created_at          timestamptz not null
)
```

**The code is not stored.** We store an HMAC — a one-way number made with a secret key. The key is kept outside the database.

So if someone copies the database, he cannot use the codes. He does not have the key.

```sql
-- Every gift of entitlement. Never changed, never deleted.
-- This is what makes top-up possible.
card_entitlements (
  id               uuid primary key,
  card_id          uuid not null references cards(id),
  source_order_id  uuid,
  granted_at       timestamptz not null,
  data_bytes       bigint,      -- NULL = unlimited
  time_seconds     bigint,
  validity_seconds bigint,
  note             text
)

-- The totals, ready to read. Updated in the same transaction.
card_balances (
  card_id       uuid primary key references cards(id),
  data_entitled bigint,          -- NULL = unlimited
  data_used     bigint not null default 0,
  time_entitled bigint,
  time_used     bigint not null default 0,
  expires_at    timestamptz,
  version       bigint not null default 0,
  updated_at    timestamptz not null
)
```

**Why two tables?**

`card_entitlements` is the truth. Every purchase adds a row. A top-up is just another row. The total grows by itself.

`card_balances` is the same information, already added up. Login reads **one row**, not the whole history.

Every night a job checks that the two agree. If they do not, we get an alert.

```sql
-- ─── Sessions and usage ──────────────────────────────────

-- The lock. One row = one card in use.
card_leases (
  card_id           uuid primary key references cards(id),
  router_id         uuid not null references routers(id),
  fencing_token     bigint not null,
  allowance_bytes   bigint,
  allowance_seconds bigint,
  granted_at        timestamptz not null,
  expires_at        timestamptz not null
)

sessions (
  id               uuid primary key,
  card_id          uuid not null references cards(id),
  router_id        uuid not null references routers(id),
  operator_id      uuid not null,
  acct_session_id  text not null,
  framed_ip        inet,
  started_at       timestamptz not null,
  ended_at         timestamptz,
  input_bytes      bigint not null default 0,
  output_bytes     bigint not null default 0,
  duration_seconds bigint not null default 0,
  terminate_cause  text,
  unique (router_id, acct_session_id)
)

-- Usage over time. A TimescaleDB table, split by month.
usage_events (
  time            timestamptz not null,
  card_id         uuid not null,
  router_id       uuid not null,
  operator_id     uuid not null,
  session_id      uuid not null,
  delta_in_bytes  bigint not null,
  delta_out_bytes bigint not null,
  delta_seconds   bigint not null
)
```

**Important:** we do **not** write one row every minute.

The Go program keeps the numbers in memory and writes **one row every 15 minutes** for each session. This is 15 times less data.

```sql
-- ─── Money ───────────────────────────────────────────────

orders (
  id               uuid primary key,
  user_id          uuid not null references users(id),
  status           text not null,
  package_id       uuid references packages(id),
  quantity         int not null default 1,
  unit_price_minor bigint not null,
  total_minor      bigint not null,
  currency         text not null,
  payment_method   text not null,
  is_top_up        boolean not null default false,
  recipient        jsonb,
  created_at       timestamptz not null,
  updated_at       timestamptz not null
)

payments (
  id           uuid primary key,
  order_id     uuid not null references orders(id),
  provider     text not null,
  provider_ref text,
  status       text not null,
  amount_minor bigint not null,
  raw          jsonb,
  created_at   timestamptz not null
)

wallets (
  id            uuid primary key,
  user_id       uuid not null unique references users(id),
  balance_minor bigint not null default 0,
  currency      text not null,
  version       bigint not null default 0
)

-- Every wallet movement. Never changed, never deleted.
wallet_entries (
  id                 uuid primary key,
  wallet_id          uuid not null references wallets(id),
  delta_minor        bigint not null,
  balance_after_minor bigint not null,
  reason             text not null,
  ref_type           text,
  ref_id             uuid,
  created_at         timestamptz not null
)

distributions (
  id               uuid primary key,
  supplier_user_id uuid not null references users(id),
  card_id          uuid not null references cards(id),
  recipient_phone  text not null,
  channel          text not null,        -- sms | whatsapp
  status           text not null,
  cost_minor       bigint not null,
  retail_minor     bigint not null,
  sent_at          timestamptz,
  delivered_at     timestamptz,
  redeemed_at      timestamptz
)

-- ─── Router settings ─────────────────────────────────────

radius_clients (
  router_id   uuid primary key references routers(id),
  secret_ref  text not null,      -- a name. The real secret is in SOPS.
  rotated_at  timestamptz
)

wg_peers (
  router_id         uuid primary key references routers(id),
  public_key        text not null,
  preshared_key_ref text not null,
  allowed_ip        cidr not null unique,
  last_handshake_at timestamptz
)

config_revisions (
  id         uuid primary key,
  router_id  uuid not null references routers(id),
  config     text not null,
  applied_at timestamptz not null,
  applied_by uuid,
  result     text not null
)

-- ─── Safety ──────────────────────────────────────────────

-- Every action by a person. Cannot be changed secretly.
audit_log (
  id          uuid primary key,
  actor_id    uuid,
  actor_type  text not null,
  action      text not null,
  target_type text,
  target_id   uuid,
  before      jsonb,
  after       jsonb,
  at          timestamptz not null,
  prev_hash   bytea,
  hash        bytea not null
)

-- Stops double payment.
idempotency_keys (
  user_id         uuid not null,
  key             text not null,
  endpoint        text not null,
  request_hash    bytea not null,
  response_status int,
  response_body   jsonb,
  created_at      timestamptz not null,
  primary key (user_id, key)
)

-- Background work. PostgreSQL is our queue.
jobs (
  id          uuid primary key,
  kind        text not null,
  payload     jsonb not null,
  run_after   timestamptz not null,
  attempts    int not null default 0,
  locked_by   text,
  locked_at   timestamptz,
  finished_at timestamptz,
  error       text
)
```

### How the balance is calculated now

Before (slow — reads all history):

```
remaining = package limit − SUM(all usage rows)
```

Now (fast — reads one row):

```
data remaining     = data_entitled is NULL  ? unlimited : data_entitled − data_used
time remaining     = time_entitled is NULL  ? unlimited : time_entitled − time_used
validity remaining = expires_at is NULL     ? not started : expires_at − now()
```

One row. Always fast, even with 10 years of history.

---

## 7. FreeRADIUS and the Go brain

### What changes in FreeRADIUS

| Remove | Keep |
|---|---|
| `rlm_sql` — no database access at all | `require_message_authenticator = true` |
| All triggers and stored procedures | WireGuard |
| `Simultaneous-Use` | The general setup |
| `clients.conf` edited by hand | |

| Add | |
|---|---|
| `rlm_rest` pointing at `netlink-aaa` | |
| FreeRADIUS 3.2 (you are on 3.0) | |
| Config in git, deployed by Ansible | |

After this, the FreeRADIUS config is about **40 lines**. Not hundreds.

### What happens on a login

```
1. The packet arrives from the router.
2. FreeRADIUS checks the router's secret. Wrong secret → throw away.
3. FreeRADIUS asks netlink-aaa over HTTP.
4. netlink-aaa:
     a. Is this code being tried too many times? → refuse
     b. Find the card (by the HMAC lookup value)
     c. Check the code
     d. Check the rules:
          card exists?
          not disabled?
          not expired?
          package still active?
          data left?
          time left?
          validity left?
     e. Take the lease. Already taken by someone else? → refuse
     f. Answer with the limits
5. FreeRADIUS sends Access-Accept to the router, with:
     Session-Timeout       = smallest of (time left, validity left, lease)
     Mikrotik-Rate-Limit   = "2M/4M"
     Mikrotik-Total-Limit  + Mikrotik-Total-Limit-Gigawords
                             (NOT sent if the package is unlimited)
     Acct-Interim-Interval
```

Step 4d is a **pure function** in Go. It takes numbers and gives an answer. No database inside it. This means we can test every case:

```go
// Every rule becomes a test
{name: "expired card",        card: expired,   want: Reject},
{name: "no data left",        data: 0,         want: Reject},
{name: "unlimited data",      data: nil,       want: Accept},
{name: "used at another site", lease: taken,   want: Reject},
```

The test list from your report §51 becomes an automatic test. It runs on every code change.

### What happens on accounting

Every minute, the router sends how much was used.

```
1. The packet arrives.
2. netlink-aaa reads the numbers — BOTH parts:
     Acct-Input-Octets  + Acct-Input-Gigawords
     Acct-Output-Octets + Acct-Output-Gigawords
   (This is the 4 GB bug, fixed.)
3. It calculates the difference since last time.
4. It removes that from the lease allowance, in memory.
5. Every 15 seconds, it writes all the collected numbers to PostgreSQL in one batch.
6. If the allowance is finished, it asks for more from the balance.
7. If the balance is finished → disconnect the customer.
```

### Disconnecting a customer (CoA)

Today nothing can disconnect a customer. Now `netlink-aaa` can:

| When | What we send |
|---|---|
| Data finished | Disconnect |
| Card disabled by admin | Disconnect |
| Customer changes his code | Disconnect |
| Customer buys more while connected | Update the new limits, stay connected |
| Operator suspended | Disconnect everyone on his router |

The router must accept this. `netlink-provision` sets it automatically:

```
/radius incoming set accept=yes port=3799
```

### Dead sessions

If a router loses power, it never says "session ended."

A job checks every minute: any session with no update for 3 minutes is closed, and its lease is released.

**Result: the customer is never locked out of a card he paid for.**

---

## 8. netlink-provision — the router tool

This is the tool you asked for. **We build it. It does not exist.**

### The rule

**Router settings are rows in the database, not files.**

Nobody opens a router by hand. Nobody edits `clients.conf`. Nobody runs `wg set`.

### What it writes

| Thing | What |
|---|---|
| **WireGuard** | Peer, keys, address `10.77.0.x`, pre-shared key |
| **FreeRADIUS clients** | Each router with its own secret |
| **MikroTik RADIUS** | Address, **`timeout=3s`** (mandatory — see §14.4), retries, realm, CoA on |
| **MikroTik hotspot** | Accounting on, interim time, **PAP only** |
| **Walled garden** | The list of addresses reachable before paying |
| **Firewall** | Router cannot reach other routers |
| **NAS-Identifier** | So sessions are counted for the right operator |

### Adding a new router

```
1. You add the router in the website.
   → It gives you ONE line of text.

2. The operator pastes that line into his MikroTik.

3. The router then:
     • makes its own WireGuard key
       (the private key never leaves the router)
     • sends its public key to our server
     • receives all its settings
     • applies them

4. Our tool checks it works.
   If the walled garden test fails → the router is NOT made live.
```

**Five minutes.** The operator does not need to be an engineer.

### The walled garden — your biggest risk

Your `PRD` says the number one risk to launch is this: if a router does not allow the NetLink addresses, **a customer with no data cannot buy data**. And nobody would know.

The tool fixes this:

- It writes the list automatically on every router
- It **tests it from outside** every day, like a real customer with no data
- Red in the dashboard if it breaks
- A router that fails the test **cannot be made live**

Your biggest risk becomes a red or green light on a screen.

### Watching the routers

Checked all the time:

| Check | Means |
|---|---|
| WireGuard handshake age | Tunnel alive |
| RADIUS test | Server answering |
| Accounting arriving | Sessions being counted |
| Settings match | Nobody changed it by hand |
| Walled garden test | Customers can still buy |
| CoA test | We can still disconnect |

This is also how you measure operator quality. Your `PRD` says operator payment depends on availability. This is how you measure it.

### Two ways to use it

**Website** — inside the admin dashboard:

```
  Routers                          [ + Add router ]

  R1  Sana'a — Hadda      ● online   OK
  R2  Sana'a — Sixty Rd   ● online   OK
  R3  Taiz — Jamal St     ● online   ⚠ Walled garden broken
  R4  Aden — Mualla       ○ offline  Old settings
```

**Command line** — for engineers:

```
netlinkctl router add --site taiz-1 --name R7
netlinkctl router apply --all --dry-run
netlinkctl radius add-server 10.77.0.2 --apply-all
netlinkctl secret rotate --router R3
```

---

## 9. The two dashboards

Same code, **two separate websites**. The admin code must never reach an operator's browser.

Both in Arabic first, with full RTL. The operators are in Yemen.

### For the operators — `partner.netlink.cc`

The router owner. Every screen answers: *am I earning, and is my box healthy?*

| Screen | Shows |
|---|---|
| **Overview** | Money today and this month, people online now, router health |
| **Earnings** | Per day, per router. The calculation shown openly, so he trusts it. |
| **My routers** | Status, tunnel, settings OK or not, walled garden test |
| **Sessions** | Sessions on his routers. **Never the customer's code or name.** |
| **Traffic** | Data served by hour and day. Also shows when he needs a bigger uplink. |
| **Alerts** | Router offline, tunnel down, walled garden broken |
| **Add router** | The one-line setup |
| **Documents** | Contract, statements |

Must work well on a phone browser, not only a computer.

### For you — `admin.netlink.cc`

| Screen | Shows |
|---|---|
| **Live** | Everything: routers, sessions, login success, problems. The one screen for the on-call person. |
| **Customers** | Search by phone or code. Full history. Actions: change code, disable, refund. |
| **Cards** | Where did this customer's 3 GB go? This will be your most common question. |
| **Packages** | Prices, regions, on/off switches |
| **Orders** | Payments, stuck orders, refunds, daily money report |
| **Suppliers** | Wallets, stock, sales, margins |
| **Operators** | Onboarding, contracts, quality, payments |
| **Routers** | The `netlink-provision` tool |
| **Fraud** | Code guessing, strange usage, sharing |
| **Support** | Tickets, next to the customer's real situation |
| **Audit** | Who did what, and when |

Every action that changes something is recorded in `audit_log`.

For dangerous actions (refund above a limit, disable an operator) — **two people must approve**.

---

## 10. Security

### Do this week

| # | Action | Why |
|---|---|---|
| 1 | Change the RADIUS secret on all routers. New, different for each. | One is in a plain text file |
| 2 | Check the 4 GB counting | You may be losing money |
| 3 | Close SSH. Install Tailscale. | Robots try your server every day |
| 4 | Firewall the tunnel — routers cannot reach each other | One hacked shop router = all of them |
| 5 | Reduce the database user's permissions | It can delete tables today |

Details and commands: see `WEEK-1-URGENT.md`.

### The code is the credential

There is no password. The code alone connects the customer. So the code is everything.

**Three protections:**

**1. Store an HMAC, not the code.**

We save a one-way number, made with a secret key that lives outside the database.

For this, the hotspot must use **PAP only**, not CHAP. CHAP forces the server to know the real code. PAP does not.

PAP is safe here because the message travels inside WireGuard, and is also protected by the RADIUS secret.

```
  login-by=http-pap        ← only this
```

**2. Long random codes.**

`NL` + a name the customer chooses + **6 random characters** from the server.

Letters that are easy to confuse are removed: no `O` or `0`, no `I` or `1`. People read these codes out loud on the phone.

**3. Limits on guessing.**

| Limit | Value |
|---|---|
| Failures for one code | 5 per hour, then wait longer each time |
| Failures from one router | A maximum |
| Failures everywhere | Alert if it rises |

The real attack is not guessing one code. It is trying many codes from one place. The third limit is what catches that.

### The network

| Port | Open to | For |
|---|---|---|
| 443 | Internet | App and websites |
| 80 | Internet | Redirect to 443 |
| 51820 | Internet | WireGuard |
| 22 | **Closed** | SSH only through Tailscale |
| 1812 / 1813 | **Only inside WireGuard** | RADIUS |
| 5432 | **Nobody** | PostgreSQL, local only |

Two firewalls: the provider's, and `ufw` on the machine.

Inside WireGuard: **routers cannot talk to each other.** They can only reach the RADIUS ports.

### Automatic checks on every code change

| Check | Finds |
|---|---|
| `gitleaks` | A password inside the code |
| `govulncheck` | A hole in a Go library |
| `Trivy` | A hole inside a container |
| `semgrep` | Bad code patterns |
| `npm audit` | Holes in the website libraries |

**If a check fails, the code cannot be deployed.**

`gitleaks` matters most for you. After this, putting a secret in a file becomes impossible — GitHub refuses it.

### Secrets

**SOPS + age.** Secrets are in git, but encrypted. Only the server and your team can open them.

If someone steals the git repository, he gets nothing.

(Later, with many servers, we move to Vault. Not now.)

### Backups

| Level | What | How often |
|---|---|---|
| 1 | PostgreSQL continuous (pgBackRest) | Every few seconds |
| 2 | Server snapshot (the hosting provider) | Every night |
| 3 | Copy to Storage Box | Every night |

Level 1 lets you go back to **any minute**. If data is deleted at 14:32, you restore to 14:31.

**We test a restore every month.** In the calendar. A backup nobody restored is not a backup.

---

## 11. How we deploy

### The path of code

```
  Developer writes code
          ▼
  Push to GitHub
          ▼
  GitHub Actions:
     tests → security checks → build container
          ▼
  Deploy to TEST server  (automatic)
          ▼
  A person presses "approve"
          ▼
  Deploy to PRODUCTION
```

**Deploy: about 40 seconds. Rollback: about 20 seconds.**

Every version is kept. You can always go back.

### Building the server

**Ansible.** Four small files:

```
ansible/
  base.yml        users, SSH, firewall, updates
  docker.yml      install Docker
  postgres.yml    install and tune PostgreSQL, backups
  app.yml         start the containers
```

**The goal: rebuild the server from nothing in 30 minutes, from git, by one person.**

Today you cannot do this. Nobody knows exactly what is installed. After this, you can.

### Monitoring

**Grafana Cloud, free plan.** Not on your server.

Why? If your server dies, monitoring on it dies too. Then you see nothing.

What wakes someone at night:

| Alert | Means |
|---|---|
| Server not answering | Everything down |
| Logins failing a lot | Attack, or a real problem |
| Disk almost full | Hours left |
| Backup did not run | Dangerous |
| Balance numbers do not match | Money problem |

Everything else waits for the morning.

---

## 12. Growing in the future

### Six rules we follow from day one

These cost nothing now. They cost months if added later.

| # | Rule | Why |
|---|---|---|
| 1 | **Rules in Go, never in the database** | Triggers make splitting impossible |
| 2 | **UUIDv7 IDs** | Two databases would both make "5" |
| 3 | **Services keep nothing inside them** | So you can run 10 copies |
| 4 | **Mark every query: read or write** | Later, move all reads to a copy by changing one line |
| 5 | **No address inside the code** | `DB_HOST` in a settings file |
| 6 | **Same request twice = same result** | No double charge. Also allows many workers. |

### The test for any new code

Three questions:

1. If I run two copies of this, does it still work?
2. To move it to another machine, do I change code or only a setting?
3. If the same request comes twice, does something bad happen?

Correct answers: *yes · only a setting · nothing bad.*

### The staircase

| Step | What you do | Serves | Time |
|---|---|---|---|
| **Now** | One server | **500 routers** | — |
| 1 | Database gets its own server | 1,500 | 1 day |
| 2 | Add a copy for reports | 3,000 | 1 day |
| 3 | Buy a bigger database machine | **10,000+** | 1 day |
| 4 | Add a second RADIUS server | any | 2 days |
| 5 | Usage history in its own database | 25,000 | 1 week |
| 6 | Split by city | no limit | — |

Step 3 is the important one. A large the hosting provider machine (48 CPU, 192 GB) reaches over 10,000 routers. Most companies never pass this step.

### Moving things — what customers feel

| Move | Stop time | Customer notices? |
|---|---|---|
| Restart a service | 2 seconds | No |
| Move the database | 30 seconds | Almost no |
| Add a RADIUS server | 0 | No |
| Add an app server | 0 | No |

**Why so easy:** the WiFi session lives **inside the router**, not on our server. The app login lives **inside the phone**. Our server holds nothing about connected people.

So our server can restart, move, or be replaced — and the customer keeps browsing.

### The usage table does not grow forever

| Age | What we keep |
|---|---|
| 0–30 days | Everything |
| 30 days – 1 year | Totals per hour |
| Over 1 year | Totals per day |

Nobody asks what a customer did on a Tuesday two years ago. But they do ask what a router earned last March.

So the database reaches a size and stays there.

---

## 13. What we build, in order

### Week 1 — stop the bleeding

Before any new code.

| Task | Days |
|---|---|
| Change the leaked secret on all routers | 1 |
| Check and fix the 4 GB counting | 1 |
| Close SSH, Tailscale, firewall | 1 |
| Backups + test a restore | 1 |
| Ansible to rebuild the server | 2 |

Details: `WEEK-1-URGENT.md`

### Then

| Phase | Weeks | What | Finished when |
|---|---|---|---|
| **1 · Base** | 2–5 | Repo, OpenAPI, database tables, migrations, GitHub Actions, the rules in Go with all tests | All tests pass |
| **2 · AAA** | 4–9 | `netlink-aaa`, FreeRADIUS with `rlm_rest`, leases, CoA, limits | Running beside the old system, comparing answers |
| **3 · API** | 8–15 | `netlink-api`, `ledger`, `billing`, all of `API.md`, one payment provider | The mobile app uses the real server |
| **4 · Tool** | 12–17 | `netlink-provision`, one-line setup, walled garden test, health | A non-engineer adds a router in 10 minutes |
| **5 · Websites** | 16–23 | Operator dashboard, admin dashboard | Support solves a real ticket in the dashboard |
| **6 · Money** | 20–26 | Operator payments, second payment provider, reports | First operator payment run |

### How we move from the old system

Nothing is switched off suddenly.

1. **Copy mode** — the new system receives every request and decides, but does not answer. We compare with the old answer. **Goal: zero differences for two weeks.**
2. **One router** — move one small router to the new system. Watch for a week.
3. **In groups** — move the rest. Going back is one setting.
4. **Off** — the old system is stopped only after 30 days with no problem.

---

## 14. Decisions — made

Decided on 22 September 2026.

### 1 · One code works everywhere ✅

One code. One balance. Every NetLink hotspot in the country.

The realm (`@free`, `@main`, `@r2`) becomes **only an address label** — it tells the router where to send the question. It does **not** change any rule.

**What this means for the build:**

- `cards` has no scope column. A card is national.
- One realm for all NetLink cards. The old realms stay only while we move over.
- The rules in Go never read the realm.
- The mobile app keeps working as it is already built.

If one day an operator wants exclusive cards, we add an optional scope then. Not now.

### 2 · No password ✅

The code alone connects the customer. There is no password.

**What this means for the build:**

- The server simply **does not send** `cardPassword`. No app change is needed — the field is already optional in the app, so the app shows nothing when it is missing.
- The code is stored as an HMAC, not as text.
- The hotspot must use **PAP only** — `login-by=http-pap`. CHAP would force us to store the real code.
- Code = `NL` + the customer's chosen part + **6 random characters** from the server.
- Guess limits are required, not optional. See §10.

### 3 · Unlimited = empty (NULL) ✅

`data_limit_bytes` can be empty. Empty means unlimited. Zero means zero.

Already in the tables in §6. Fixes the broken monthly package.

### 4 · a European region ✅

One server in Germany. No Gulf server. Nothing in Yemen.

**One thing this makes mandatory.**

Germany is about 150 ms from Yemen. MikroTik's default RADIUS timeout is **300 ms**. That is too close. With normal packet loss the router gives up and asks again, and the customer sees the login page fail even though the server answered.

So on **every** router, `netlink-provision` must set:

```
/radius set [find] timeout=3s
```

This is not optional. It is the price of choosing Germany, and it is one line per router that the tool writes automatically.

It is very possible this is already causing login failures on your 3 live routers today, and nobody knows.

### 5 · Operator dashboard in Phase 5 ✅

We build it. Weeks 16–23.

Operators own the routers. No routers, no product. Showing a router owner what he earns is your strongest argument to make him join — and the Taiz field survey exists to find these people.

### 6 · Rebuild the server side ✅

Keep: `PRD.md`, `SRS.md`, `API.md`, the mobile app, WireGuard, FreeRADIUS.

Rebuild: everything that decides. The rules move out of MariaDB and into Go.

---

### Still open — commercial, not technical

These do not change the design. They change what we build in Phase 3 and Phase 6.

| Question | Blocks |
|---|---|
| Which payment providers are confirmed? And does each one have a real API, or only USSD? | Payments |
| Different prices for Sana'a and Aden, or one price? | Pricing |
| Supplier discount — flat, or by volume? | Supplier build |
| Which SMS company, and at what price per message? | Sending vouchers |
| Refund rules — what if a customer never uses his card? | Refunds |

---

## Appendix — what we keep from the old work

- **`PRD.md`, `SRS.md`, `API.md`** — good documents. They stay.
- **The mobile app** — no change needed, only point it at the real server.
- **The idea that MikroTik enforces and the server decides** — correct.
- **Three separate limits: data, time, validity** — correct, and most systems get this wrong.
- **`require_message_authenticator = true`** — a good decision. Keep it.
- **WireGuard** — keep it.
- **FreeRADIUS** — keep it.
- **The field survey** — this is how you find operators.

The test path from Router 3 to FreeRADIUS to the database works. That was the hard part, and it is done.

What we change is **where the rules live**: out of the database, into code.

---

*End — NetLink Plan, 22 September 2026*
