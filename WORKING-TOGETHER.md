# What happens after you give me the server

You asked what I will actually do, and what you do alongside me. This is
that, honestly — including the parts I expect to go wrong.

---

## The short version

| | |
|---|---|
| You give me | a staging server, a Tailscale key, one DNS record, five lines of detail |
| I spend | about a day, in six stages |
| You do | read four short reports and answer three or four questions |
| At the end | `curl https://api-staging.netlinks.dev/v1/meta/health` answers from a real server — **which needs one DNS record from you, see below** |

---

## Stage 0 — Look before touching (~5 min)

```bash
ansible-playbook -i inventory.ini preflight.yml
```

Changes nothing. Reports what is already on the machine and stops if any of
it would collide.

This exists because you asked the right question: what if the server already
has WireGuard and other things on it? The honest answer was that the other
playbooks were written for an empty machine, and "empty" is an assumption
rather than a fact.

**What it catches:**

| | Why it matters |
|---|---|
| An existing PostgreSQL with data | installing 17 next to it leaves two clusters, one unbacked-up |
| An existing WireGuard interface | a firewall rule aimed at the wrong tunnel stops it passing traffic and logs nothing |
| Services on other ports | the firewall goes deny-by-default; anything not allowed disappears |
| An existing Docker config | a private registry set deliberately is what nobody remembers to mention |
| Tailscale already connected | re-authenticating moves the machine to another tailnet |

**You do:** read the output. If it says CLEAN, we go on. If not, the usual
answer for a €4 staging box is to delete it and make a new one — that is
cheaper than making the playbooks handle every possible prior state.

---

## Stage 1 — Build the server (~30 min)

```bash
ansible-playbook -i inventory.ini base.yml -e @secrets.yaml
```

Creates the accounts, installs Tailscale, closes SSH to the internet, sets the
firewall to deny-by-default, turns on automatic security updates.

**What I expect to go wrong:** this playbook has never run. Ansible is
unforgiving about module names and argument shapes, and I have written about
forty tasks from knowledge without executing one. I would guess **two to five
failures** here, each a small fix.

**The one that would be my fault and expensive:** if Tailscale does not come
up before the firewall closes port 22, the server is unreachable and we
rebuild it. The playbook refuses to start without a Tailscale key for exactly
that reason — but refusing to start is not the same as being certain.

**You do:** nothing. I will tell you when it is done.

---

## Stage 2 — The database (~20 min)

```bash
ansible-playbook -i inventory.ini postgres.yml -e @secrets.yaml
```

PostgreSQL 17 with TimescaleDB, tuned, plus pgBackRest and the backup
schedule. Migrations applied. The application role created — able to read and
write rows, **not** able to create or drop tables.

**What I expect to go wrong:** the TimescaleDB package name, and the
`community.postgresql` module arguments. Both are the kind of thing that is
right in the documentation and different in practice.

**You do:** nothing yet. On staging there is no Storage Box, so backups are
configured but have nowhere to go. That is deliberate — we test the backup
path properly on production, where it matters.

---

## Stage 3 — The services (~20 min)

```bash
ansible-playbook -i inventory.ini app.yml -e @secrets.yaml
```

Docker, the two Go services, FreeRADIUS, nginx, a TLS certificate.

**What I expect to go wrong:**

- The container healthcheck. I added `-health` to both binaries and have
  never watched Docker call it.
- FreeRADIUS starting with the `rlm_rest` config. It has never been loaded
  by a real FreeRADIUS.
- certbot. It needs the DNS record below to exist and to have spread before
  this stage runs.

**You do:** create one DNS record, before this stage.

```
api-staging.netlinks.dev.   A   <staging server IP>
```

Wherever you registered `netlinks.dev`. Thirty seconds, no cost. I cannot do
it — I have no access to your domain.

### Why it is not optional, though I first wrote that it was

An earlier draft of this file said DNS was optional on staging and we could
skip TLS. That was wrong, for a reason I had built in myself: the nginx
config **refuses plain HTTP** rather than redirecting it, so that a token
never crosses the network in the clear.

Without DNS and a certificate, nginx therefore serves nothing at all. We
would be testing the Go service directly on port 4000 over Tailscale, and
**nginx, TLS and certbot would stay completely untested until production** —
where certbot is exactly the kind of thing that fails on the first attempt.

The whole point of staging is to meet those failures on a €4 machine. One DNS
record is what buys that.

---

## Stage 4 — Prove it actually works (~30 min)

Not "the container started". Working.

I will run these and show you the output:

```
register a real account         → does an OTP arrive in the log?
verify it                       → do real tokens come back?
sign in                         → does the password check work?
steal a refresh token, reuse it → do BOTH sessions die?
GET /packages with no token     → does an anonymous caller see prices?
GET /cards/active               → does the balance come back?
plain HTTP                      → is it refused, not redirected?
/metrics                        → are the numbers there?
                                → and is it unreachable from outside?
reconcile.sql                   → does the money add up?
```

**You do:** read the output. If anything looks wrong to you, say so — you know
this business and I do not.

---

## Stage 5 — Write down what actually happened (~20 min)

Every failure from stages 1–3, and the fix, go into `deploy/PRODUCTION.md`.
Then production is the same playbooks run a second time, already debugged,
instead of the same discovery again on the machine that matters.

---

## What I will ask you during it

Three or four things, no more. Probably:

- "Ubuntu 24.04 ships PostgreSQL 16; I wrote 17. Add the PGDG repository, or
  use 16?"
- "FreeRADIUS 3.2 or 4.x? 3.2 is what your current server runs."
- "Do you want the staging server kept, or destroyed after?"

I will ask them one at a time, when they come up, with the answer I would
choose and why.

---

## What I will not do

Worth stating plainly, since you are handing over a server.

**I will not touch your existing server** — the one with FreeRADIUS and
MariaDB serving three real routers. Nothing in this deployment goes near it.

**I will not commit any secret.** Every key is in a gitignored file, and
there is a scan before every commit. It has already caught me once, when I
had used your real WireGuard public key as test data.

**I will not touch the mobile app.** `API.md` is the line between us. The one
change it needs — the base URL — I have written into `SETUP-GUIDE.md` for you
to pass on.

**I will not say something works when I have not seen it work.** That is the
whole reason for stage 4.

---

## What this does not get you

Be clear about this before we start. After a successful staging deployment you
will have a server that runs, and **not** a product you can sell.

| | |
|---|---|
| Sign up, sign in, sessions | ✅ working |
| Packages, cards, balance | ✅ working |
| **Buying anything** | ❌ **not built** — `orders` is where we stopped |
| Payments | ❌ no provider chosen |
| SMS | ❌ no provider chosen — blocks production |
| Adding routers | ⚠️ the config is verified against your CHR; sending it is not built |
| The two dashboards | ❌ not built |

So this stage gets one thing: **the foundation is real and tested rather than
written and hoped for.** Everything after it is built on a server we have
actually seen work.

---

## The order I would choose after this

1. **Staging deployment** ← what we are doing
2. **Orders** — so a customer can buy. The biggest missing piece.
3. **SMS provider** — a commercial decision, and a hard blocker
4. **Production deployment** — same playbooks, already debugged
5. **The provisioning tool's apply step** — needs your CHR again
6. **Dashboards**

Orders before production, because a production server nobody can buy from is
a bill, not a business.

---

## How to stop me

At any point: **"stop"**. I will leave things in a working state and tell you
exactly where we are and what is half-done. Nothing I do is irreversible
except the force-push you already approved, and I will ask again before
anything like that.
