# What we do next

Written 19 November 2026, after a full scan of both repositories and the
running server.

This is the operations plan. `PLAN.md` says what the system *is*;
this says what is missing from it and in what order to fix that.

**One rule governs the order:** irreversible first. A mistake you can
undo next month is not the same kind of problem as data that is gone
forever. Everything here is sorted by that, not by how interesting it is.

---

## Where we actually are

The code is in good shape. The operations around it are not.

| | State |
|---|---|
| Backend CI, deploy pipeline, SBOM, provenance, Trivy, govulncheck | ✅ working |
| SSH closed to the internet, Tailscale only, ufw, TLS, no source maps | ✅ working |
| App shipped to Play Store, build 16 | ✅ working |
| Backups | ⏳ in progress today |
| Monitoring and alerting | ❌ nothing |
| Secrets encrypted | ❌ plaintext, one laptop |
| Production environment | ❌ does not exist |
| High availability | ❌ one server |

Real customers are being served from a machine called `netlink-staging`.
That is the largest structural problem on this page, and it is also the
one that takes longest to fix, which is why it is not first.

---

## Phase 0 — Backups

**Today. In progress.**

The only item on this page where waiting costs something that cannot be
bought back.

| # | Task | Done |
|---|---|---|
| 0.1 | Storage Box bought — BX11, Helsinki, `u724781` | ☑ |
| 0.2 | `backup_host` / `backup_user` in `inventory.ini` | ☑ |
| 0.3 | SSH key for `postgres`, known_hosts, connection proof | ☑ `58e4bff` |
| 0.4 | SFTP port 23, not 22 — the provider's choice, nothing says so | ☑ `7c1372b` |
| 0.5 | Public key onto the Storage Box | ☑ appended to `authorized_keys`, existing 5 preserved |
| 0.6 | `postgres.yml` — `archive_mode = on`, four crons installed | ☑ |
| 0.7 | `stanza-create`, `check`, first full backup — 49.8MB to 8.8MB | ☑ |
| 0.8 | **Restore proven** — 23/39/27/7/104 live, identical restored | ☑ 2026-11-20 |
| 0.9 | Copy `backup_repo_password` into a password manager **and** paper | ☐ |

**0.9 is not paperwork.** That passphrase exists in exactly one place on
earth — a plaintext file on one laptop. Without it every backup in
Helsinki is permanently unreadable. Nobody at the hosting provider can help. It is the
only unrecoverable mistake available in this system.

**0.8 is not optional either.** A backup nobody has restored is a rumour.
Until rows are counted, the correct sentence is "we believe we have
backups."

---

## Phase 1 — Find out when things break

**This week. Two values. Costs nothing.**

This phase was first written as "set up monitoring", which was wrong, and
wrong in a way worth recording: `deploy/ansible/monitoring.yml` has existed
since September and is better than what would have replaced it. It installs
node_exporter, ships metrics **off** the server to Grafana Cloud, and loads
fifteen alert rules that each carry a runbook.

Its own opening line is the argument for the design:

> *"Monitoring that lives on the machine it watches dies with it, and the
> moment you most need to know what happened is the moment it stops being
> able to tell you."*

All seven custom metrics its rules reference already exist in the Go code —
`netlink_backup_last_success_timestamp`, `netlink_auth_rejected_total`,
`netlink_last_accounting_timestamp`, `netlink_balance_reconciliation_drift`,
`netlink_operator_claim_drift_bps`, `netlink_sessions_undeliverable_disconnect`,
`netlink_sms_gateway_last_seen_timestamp`. Checked, not assumed.

So nothing here is a build. It is an account and two strings.

| # | Task | Done |
|---|---|---|
| 1.1 | Free Grafana Cloud account; take the remote-write URL and a token | ☐ |
| 1.2 | `grafana_cloud_url` + `grafana_cloud_key` into `production.yaml` | ☐ |
| 1.3 | Run `monitoring.yml` | ☐ |
| 1.4 | Confirm an alert actually arrives — break something small on purpose | ☐ |
| 1.5 | Document both keys in `production.example.yaml` | ☑ |

1.5 was the real gap. The playbook refused to run with `grafana_cloud_url
is not set` and nothing anywhere said where that value comes from. A
playbook that stops with an error and no hint is a playbook nobody runs
twice.

**1.4 is not ceremony.** An alert that has never fired is a hope, the same
way an untested backup is. Stop a container and watch for the message.

### What it catches that a server check would not

| Alert | Why it matters |
|---|---|
| `SMSGatewayOffline` | The SIM lives in an Android phone. When it stops, registration stops **countrywide** and nothing else looks wrong — the API answers 200 and codes queue silently |
| `LedgerDrift` | *"Money is wrong somewhere. Do not ignore."* |
| `SessionsNotCutOff` | Customers still using data on cards already disabled |
| `OperatorClaimDrift` | An operator's invoice more than 5% from our own count |

These are business alerts, not server alerts. They fire while everything
looks healthy, which is exactly when nobody is looking.

### The lesson, since it has now happened twice

Backups: built in September, never given a Storage Box. Monitoring: built
in September, never given an account. **Check what exists before building
anything.** Both times the finished work was better than the replacement
would have been, and both times the only thing missing was a credential.

---

## Phase 2 — Secrets

**This week.**

`PLAN.md` chose this in September: *"SOPS + age. Secrets are in git, but
encrypted. If someone steals the git repository, he gets nothing."*
`deploy/secrets/README.md` documents the whole scheme. Neither was ever
executed.

What is true today:

- `.sops.yaml` holds a placeholder: `age1exampleexampleexample…`
- `sops` and `age` are not installed
- `production.yaml` is plaintext
- **five stale plaintext copies** sit beside it from October
- nothing in CI scans for a committed secret — `.gitignore` is the only control

Nothing has leaked. Only `README.md` and `production.example.yaml` were
ever committed, and no commit contains any key. The gitignore held for two
months. It is still only one control.

| # | Task |
|---|---|
| 2.1 | Generate a real age keypair; public half into `.sops.yaml` |
| 2.2 | Encrypt `production.yaml` with sops; commit the encrypted file |
| 2.3 | Delete the five `.bak` files |
| 2.4 | Split `staging.yaml` / `production.yaml` so a staging run cannot reach production keys |
| 2.5 | Escrow `code_hmac_key`, `code_vault_key`, `backup_repo_password` — password manager **and** paper |
| 2.6 | `gitleaks` in CI on both repos |
| 2.7 | De-duplicate the four SMS keys in `production.yaml` (lines 20 and 59–66) |
| 2.8 | Record when each key was created, and a rotation policy |

**2.2 is the one that matters.** Encrypted secrets in git mean a dead
laptop is an inconvenience. Today a dead laptop means you cannot run
Ansible at all — and therefore cannot rebuild the server.

**Do not rotate `code_hmac_key` or `code_vault_key` casually.** Every
card's stored values derive from them. Rotation means re-wrapping every
card in one transaction, and a partial run leaves cards that cannot
authenticate at all.

---

## Phase 3 — Make a rebuild fast

**Next week. About €5/month.**

The server can be rebuilt from Ansible in roughly 40 minutes, or 5 minutes
from a snapshot. Customers are not back in 40 minutes, for two reasons
that have nothing to do with the server.

**DNS holds the old address for four hours.** Measured today:

```
api-staging.netlinks.dev   TTL=14400
admin.netlinks.dev         TTL=14400
get.netlinks.dev           TTL=14400
```

**Seven routers dial a hardcoded IP.** `wg_endpoint=168.119.182.104:51820`
is written into every router's config. A new server means seven MikroTiks
in shops across Taiz pointing at a dead address, and they do not recover
on their own. That is days of field work, and it gets worse with every
router added.

`inventory.ini` predicted this in September: *"Production should use a
name — if the server is ever rebuilt at a new address, a name is one DNS
change instead of re-enrolling every router."*

| # | Task | Cost | Buys |
|---|---|---|---|
| 3.1 | **the hosting provider Floating IP** | ~€3/mo | The address moves to a new server in seconds. Routers never notice. **Fixes both problems at once** |
| 3.2 | Nightly the hosting provider server snapshots | ~€2/mo | Rebuild in 5 minutes instead of 40. `PLAN.md` Level 2, never enabled |
| 3.3 | DNS TTL 14400 → 300 | free | 4 hours → 5 minutes |
| 3.4 | `wg_endpoint` becomes `aaa.netlinks.dev` | free | One DNS change instead of 7 visits |
| 3.5 | Turn on Storage Box auto-snapshots (0/10 used) | free | Protects the backups themselves |
| 3.6 | Walk `RESTORE.md` end to end on a throwaway server | a morning | The only way to know any of this works |

3.1 is the highest-value three euros in the system: it turns "days of
field work in Taiz" into "click a button."

---

## Phase 4 — A production environment

**The big one. A project, not an afternoon.**

Today `netlink_env=staging` serves 7 routers, 23 users and 27 completed
payments. The manual test payment rail is enabled *because* the
environment says it is not production.

Consequences, stated plainly:

- Every deploy is a production deploy
- There is nowhere to test a risky change
- A staging experiment reaches customers
- `archive_mode` was off "because staging" while real orders were taken

| # | Task |
|---|---|
| 4.1 | Decide: promote this box to production, or build a new one and migrate |
| 4.2 | A second, genuinely disposable staging environment |
| 4.3 | `netlink_env=production` on the live one — which forces an SMS provider and refuses to run without backups |
| 4.4 | Separate secrets, separate database, separate Storage Box path |
| 4.5 | Promotion path: staging green → tag → production |

Promoting in place is cheaper and loses the test environment. Building new
is slower and leaves you with both. Phase 3 makes the second option much
easier, which is a reason to do Phase 3 first.

---

## Phase 5 — Hardening and housekeeping

**Whenever there is a gap. None of it is urgent.**

| # | Task | Note |
|---|---|---|
| 5.1 | `fail2ban` jail for nginx | Only `sshd` is jailed today |
| 5.2 | Dependabot — npm on the app; gomod, docker, actions on the backend | Neither repo has it |
| 5.3 | Resolve `npm audit`: 1 critical, 4 high | All build tooling. **None ships in the APK** |
| 5.4 | Remove `zod ^4.6.5` | A direct dependency imported nowhere in `src/` |
| 5.5 | pgbouncer | `max_connections=59` on 3.8 GB. Not a problem yet |
| 5.6 | Warm standby + failover | Only once downtime is measurably costing money |

---

## Phase 6 — The app

**Parallel to everything above. Independent work.**

### Dead controls — five buttons that do nothing

| Where | What |
|---|---|
| `SignInScreen.tsx:127` | Google, Apple, phone icons — no `onPress` |
| `EditProfileScreen.tsx:56` | تغيير الصورة — no handler |
| `ContactSupportScreen.tsx:114` | إرفاق صورة — no handler |

**Recommendation: delete the three social icons.** `users.phone_e164` is
`NOT NULL UNIQUE` and `password_hash` is `NOT NULL`, so a Google user would
still need a phone and a password — a *longer* journey than the form they
already have. There is no OAuth code in the backend and no iOS build job.
A control that does nothing is worse than no control.

If it is ever built: verify Google ID tokens server-side with
`google.golang.org/api/idtoken` and issue our own JWT. **Not Firebase
Auth** — that creates a second user store to keep in sync forever.

### Profile photos

Decision stands: **local disk under the API domain, not S3.** The MikroTik
walled garden defines what a customer can reach before paying, and
`api-staging.netlinks.dev` is already in every garden. An external bucket
would need allowlisting on all 7 routers and every future one, and would
fail silently when missed.

**But:** photos on local disk are *not in the database* and therefore
**not in the pgBackRest backup.** That gap needs an answer before the first
photo is uploaded. No upload code exists yet, so nothing is at risk today.

### Push notifications

Only **5 of 37 devices** have a push token. Either registration is failing
or permission is being refused. Worth one investigation — a notification
system reaching 13% of devices is not a notification system.

---

## Phase 7 — Data corrections

**Your own dashboard. Half an hour.**

### Two packages, two prices, same name

| Name | Price | Per GiB |
|---|---|---|
| `1 غيغا` (Western digit) | 20 000 minor / 1 000 000 000 bytes | ≈ 215 YER |
| `١ غيغا` (Arabic digit) | 150 000 minor / 1 GiB | 1 500 YER |

Both active. They differ only by which numeral was typed. One of them is
seven times the other and a customer cannot tell which they are buying.

Also: three inactive `dryrun-1002-*` test packages to remove.

### Two operators with no rate at all

Two rows named `Test Operator`, both active, `cost_weight_bps=10000`, and
**no rate**. Every other operator has one:

| Operator | minor/GB | weight |
|---|---|---|
| Friend's Shop, mohammed, osama gawed, مجيب نت | 15 000 | 10 000 |
| الشائف نت | 20 000 | 13 333 |
| منصور نت | 34 000 | 22 666 |
| **Test Operator ×2** | **none** | 10 000 |

A session credited to an operator with no rate is a session we cannot cost.

---

## Phase 8 — Payment

**Last. Explicitly, by instruction.**

Four wallets — Jawali, Jaib, Floosak, ONE Cash — all returned `enabled:
false` with "not available yet", which is true. `manual` is enabled on
staging only and is settled by staff.

Nothing here moves until everything above is done. This is not a technical
sequencing argument; it is the instruction, and it is recorded so that no
future session proposes payment work as a next step.

---

## The short version

| Phase | What | When | Cost |
|---|---|---|---|
| 0 | Backups + a proven restore | today | €4/mo |
| 1 | Monitoring — configure what September built | this week | €0 |
| 2 | Secrets into sops, gitleaks in CI | this week | €0 |
| 3 | Floating IP, snapshots, TTL, DNS name | next week | €5/mo |
| 4 | A real production environment | a project | — |
| 5 | Hardening, Dependabot, audit | ongoing | €0 |
| 6 | Dead UI, photos, push tokens | parallel | €0 |
| 7 | Package prices, operator rates | half an hour | €0 |
| 8 | Payment | last | — |

Phases 0 to 3 cost about **€9 a month** in total and close every
irreversible risk in the system.

---

*A plan nobody checks off is a wish. Tick the boxes.*
