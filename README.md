# NetLink Backend

The plan for building the NetLink server side.

---

## Read in this order

| # | File | What it is |
|---|---|---|
| 1 | **[WEEK-1-URGENT.md](./WEEK-1-URGENT.md)** | Five problems on your live system today. Fix these first. |
| 2 | **[PLAN.md](./PLAN.md)** | The full plan: architecture, database, security, build order. |
| 3 | **[PROVISION-TOOL.md](./PROVISION-TOOL.md)** | The router tool in detail: WireGuard, FreeRADIUS, MikroTik, walled garden. |
| 4 | [Netlink_MikroTik_Architecture_Report.md](./Netlink_MikroTik_Architecture_Report.md) | The earlier report on the test system (Arabic). |

The product documents live in `D:\workspace\NetLink\docs` — `PRD.md`, `SRS.md`, `API.md`.
Those stay. We build to them.

---

## The plan in one page

### What we build

| Part | Choice |
|---|---|
| Server language | **Go** |
| Websites | **TypeScript + Next.js** |
| Database | **PostgreSQL + TimescaleDB** |
| RADIUS | **Keep FreeRADIUS.** Move the rules into Go. |
| Tunnel | **Keep WireGuard** |
| Where | **the cloud provider. Nothing in Yemen.** |
| How many servers | **One** (+ one small test server) |
| Cost | **~€45 / month** |

### The main change

**Today:** the business rules are inside MariaDB, as triggers and stored procedures.
Nobody can read them, nobody can test them, and they run on every packet.

**New:** the rules move into Go code.

FreeRADIUS still speaks RADIUS. It asks our Go program for the answer, over HTTP.

```
  MikroTik  →  WireGuard  →  FreeRADIUS  →  netlink-aaa (Go)  →  PostgreSQL
                             speaks          decides
                             the protocol
```

That is the whole idea.

### What this fixes

| Problem today | Fixed by |
|---|---|
| Rules hidden in database triggers | Rules in Go, with tests |
| Every login reads all usage history | One ready row |
| Customer locked out when a router loses power | Lease with a time limit |
| Cannot disconnect a customer | CoA |
| Unlimited packages do not work | Empty = unlimited |
| Sessions over 4 GB counted wrong | Read both number fields |
| Cannot store a top-up | Entitlement list |
| Router config edited by hand | `netlink-provision` tool |
| Secret in a plain text file | Encrypted, rotated |

### The tool for the routers

**`netlink-provision`** — we build it. It manages every router from one place:

- WireGuard peers and keys
- FreeRADIUS clients, one secret each
- MikroTik hotspot and RADIUS settings
- The walled garden list — and it **tests** it every day
- Firewall rules
- Health of every router

Adding a router: the operator pastes **one line** into his MikroTik. Five minutes.

### Growing later

One server reaches **500 routers**. That is your Year-1 plan.

After that it is small steps, each 1–2 days:

| Step | Serves |
|---|---|
| Database on its own server | 1,500 |
| Add a copy for reports | 3,000 |
| Bigger database machine | **10,000+** |

This works because of six rules we follow from day one. See `PLAN.md` §12.

---

## Decisions made — 22 September 2026

| # | Decision |
|---|---|
| 1 | **One code works at every hotspot.** One balance for the country. The realm is only an address label, not a rule. |
| 2 | **No password.** The code alone connects the customer. Hotspot uses PAP only. |
| 3 | **Empty means unlimited.** Zero means zero. |
| 4 | **a European region.** One server. → This makes `timeout=3s` on every router mandatory. |
| 5 | **Operator dashboard is built**, in Phase 5. |
| 6 | **Rebuild the server side.** Keep the documents, the API, the app, WireGuard and FreeRADIUS. |

Details in `PLAN.md` §14.

Still open — commercial, not technical: payment providers, Sana'a/Aden prices, supplier discount, SMS company, refund rules.

---

## Status

| | |
|---|---|
| Plan | Written |
| Decisions | 6 of 6 made |
| Week 1 fixes | Not started |
| Code | Not started |

---

## Next step

Read `WEEK-1-URGENT.md` and start Task 1 and Task 2.

Task 2 may be losing you money right now.
