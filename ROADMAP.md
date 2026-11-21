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

**This week. Half a day, not twenty minutes. Costs nothing.**

This phase has now been described wrongly twice, so here is what was
actually checked.

`deploy/ansible/monitoring.yml` has existed since September and contains
**fifteen alert rules, each with a runbook** — the genuinely hard part, and
better than anything that would have replaced it. Its design is right too:
metrics leave the server, because

> *"Monitoring that lives on the machine it watches dies with it, and the
> moment you most need to know what happened is the moment it stops being
> able to tell you."*

All seven custom metrics the rules name exist in the Go code. Verified.

**But the pipeline underneath them does not exist.** All three tasks in that
playbook are inert:

| Task | What it actually does |
|---|---|
| Install the agent | Fetches a `.deb` that 404s — node_exporter ships `.tar.gz` only. `failed_when: false` makes it pass silently |
| Alert rules | Writes `/etc/netlink-alerts.yml`, which nothing reads. Rules belong in Grafana Cloud |
| Ship metrics off | Writes credentials to `/etc/netlink-monitoring.env`, which nothing reads. No agent, no scrape config, no remote_write |

The playbook runs green and monitors nothing. That is worse than no
playbook, because it looks finished.

| # | Task | Done |
|---|---|---|
| 1.1 | Host metrics — Alloy's built-in collector, so no separate exporter | ☑ |
| 1.2 | Grafana Alloy installed from Grafana's apt repo, running | ☑ |
| 1.3 | Scraping host, `netlink-api:4000`, `netlink-aaa:4001` | ☑ |
| 1.4 | remote_write to `prometheus-prod-58-prod-eu-central-0` | ☑ **proven in Explore** |
| 1.5 | Push the rules from a file, no UI — Grafana `/api/convert/` | ☑ |
| 1.6 | Stack `charmingmarsh1009`; URL, instance id and token in `production.yaml` | ☑ |
| 1.7 | **Break something on purpose and watch an alert arrive** | ☑ delivered to Telegram, runbook and all |
| 1.8 | Document both keys in `production.example.yaml` | ☑ |
| 1.9 | **Populate `netlink_backup_last_success_timestamp`** — host textfile, read by the agent | ☐ |
| 1.10 | **Populate `netlink_last_accounting_timestamp`** in the AAA service | ☐ |
| 1.11 | Investigate `SMSGatewayOffline`, which is firing and *has* its guard | ☐ |
| 1.12 | Contact point as a file, pushed by Ansible | ☑ |
| 1.13 | Severity on every rule, and a message that leads with the runbook | ☑ |
| 1.14 | Route by severity — critical immediately, warning batched | ☐ |
| 1.15 | Journal logs to Loki | ☑ |
| 1.16 | **Container logs too** — move Docker to the journald driver | ☐ |

**1.5 took four wrong turns and the fifth was right.** `mimirtool rules
load` against the stack's Mimir ruler works, but a free stack has no Mimir
Alertmanager, so rules pushed there fire into nothing. Importing through the
UI would have worked and would have made the UI the source of truth, which
is the thing worth avoiding. Grafana's `/api/convert/` endpoint takes the
same Prometheus YAML and produces Grafana-MANAGED rules, which notify
through the built-in Alertmanager — the one that reaches Telegram. File in
git, pushed by Ansible, nothing clicked.

It needs a Grafana service account token rather than an access policy token,
and `MIMIR_TENANT_ID=1` always, because against that address mimirtool is
talking to Grafana and not to Mimir.

**1.7 found three real bugs, which is why it is not ceremony.**

The canary fired exactly on time. It also revealed that `BackupStale` and
`AccountingStalled` were firing permanently, because the gauges they read —
`netlink_backup_last_success_timestamp` and `netlink_last_accounting_timestamp`
— are declared in `internal/metrics` and **set by nothing**. `time() - 0` is
fifty-six years. The author had anticipated this exact failure and guarded
the SMS rules against it; these two were missed.

Both now carry the guard, which stops the noise and makes them inert. That
is an improvement and not a fix: an alert that cannot fire is not protection.
1.9 and 1.10 are the real work, and until 1.9 lands the backup alarm that
actually works is `/usr/local/bin/check-backup` in cron at 09:00.

And the third bug: the contact point was named `empty` with no integrations,
so the alert fired correctly and the message went nowhere. Everything
upstream was green.

**1.7 is the whole point.** An alert that has never fired is a hope, exactly
like an untested backup. Stop a container and wait for the message.

**1.16 is the honest gap.** The journal carries systemd units, the Docker
daemon, nginx, certbot, cron and sshd — but not container stdout, because
Docker is on the json-file driver and those logs are in files only root can
read. The clean fix is moving Docker to the journald driver, which needs the
containers recreated. The other option is giving Alloy the Docker socket,
which is effectively root, and that is too much to pay for log collection.

### What it catches that a server check would not

| Alert | Why it matters |
|---|---|
| `SMSGatewayOffline` | The SIM lives in an Android phone. When it stops, registration stops **countrywide** and nothing else looks wrong — the API answers 200 and codes queue silently |
| `LedgerDrift` | *"Money is wrong somewhere. Do not ignore."* |
| `SessionsNotCutOff` | Customers still using data on cards already disabled |
| `OperatorClaimDrift` | An operator's invoice more than 5% from our own count |

These fire while everything looks healthy, which is exactly when nobody is
looking. Keep all fifteen; only the plumbing is missing.

### Two lessons, both learned the hard way today

**Check what exists before building.** Backups were written in September and
never given a Storage Box. The alert rules were written in September and are
better than a replacement would have been.

**But "it exists" is not "it works."** The same instinct that saved the
backup work nearly shipped a monitoring system that installs nothing. The
backups were only believed after a restore returned 23 users, 39 orders and
27 payments. Monitoring gets believed when an alert arrives on a phone, and
not before.

## Phase 2 — Secrets

**Done, 20 November 2026.**

`.sops.yaml` held a placeholder key — `age1exampleexample…` — from September
until today, so nothing was ever encrypted with it. The scheme
`deploy/secrets/README.md` describes existed on paper, and every key in the
system sat in plaintext on one laptop. A dead laptop meant no Ansible, no
rebuild, and no way to read the backups in Helsinki. That was a worse failure
than losing the server.

| # | Task | Done |
|---|---|---|
| 2.1 | Real age keypair; public half in `.sops.yaml` | ☑ |
| 2.2 | `production.sops.yaml` encrypted and committed | ☑ 21 keys verified |
| 2.3 | Four stale plaintext `.bak` copies deleted | ☑ |
| 2.4 | Only `*.sops.yaml` un-ignored; plaintext name still refused | ☑ |
| 2.5 | `deploy/ansible/run` — decrypt, run, shred | ☑ |
| 2.6 | Plaintext `production.yaml` removed entirely | ☑ |
| 2.7 | `gitleaks` in CI | ☑ **already existed since September** |
| 2.8 | Escrow the unrecoverable keys | ☑ |
| 2.9 | Record when each key was made, and a rotation policy | ☐ |

**The trap worth remembering:** a sops-encrypted YAML file is still valid
YAML. Handing it straight to `ansible-playbook` does not fail — Ansible loads
it and gives every service a literal `ENC[AES256_GCM,data:…]`. The deploy
reports success and the system breaks in a way that reads like an application
bug. That is why `./run` exists and why nothing should bypass it.

`./run` itself shipped with the bug it was written to prevent: it ended in
`exec ansible-playbook`, and `exec` replaces the shell, so the cleanup trap
never fired and a plaintext copy of all 21 secrets stayed in `/tmp` after
every run. One test caught it.

**Still true:** the age private key is now the single point of failure. One
small file instead of a whole secrets file, but lose it and none of this can
be read.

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
| 1 | Monitoring — rules exist, the pipeline does not | this week | €0 |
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
