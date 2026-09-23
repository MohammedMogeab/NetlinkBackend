# Restoring the database

## What you actually have to do

Almost nothing. Read this box, then ignore the rest of the file until you
need it.

### Automatic — you do nothing

| | When |
|---|---|
| WAL archive, the 5-minute safety net | every 5 minutes |
| Incremental backup | nightly, 02:00 |
| Full backup | Sundays, 02:00 |
| Freshness check — shouts if backups stopped | daily, 09:00 |

### Monthly — one command, about five minutes

```bash
sudo /opt/netlink/scripts/practice-restore.sh
```

On a spare machine. First Monday of the month. Put it in the calendar.

**That is the whole routine.** Everything below this point is for a day when
something has already gone wrong.

### Why the monthly one is not optional

A backup nobody has restored is not a backup, it is a hope. Plenty of
companies have had backups running for years, tried to restore after a disk
failure, and found the backup had been broken for eight months. Nobody
checked, because nothing said it was broken.

---

# Emergencies

Everything from here down is read when it happens, not practised.

---

## Is there a backup at all?

```bash
sudo -u postgres pgbackrest --stanza=netlink info
```

You are looking for a `full` backup within the last week and `incr` within
the last day. If `status: error` appears anywhere, stop and fix that first.

```bash
/usr/local/bin/check-backup
```

Fails if the newest backup is more than 48 hours old. It runs daily on its
own; run it by hand when you want to be sure.

---

## The monthly practice restore, in detail

The routine is the one command at the top of this file. This section is
what it does and why, for when you want to know — or when you have to do it
by hand because the script is unavailable.

Run it on a **spare server or a local VM**, never on production.

### Read this before you type anything

The restore empties PostgreSQL's data folder before refilling it. On the
wrong machine, that one command deletes the live database.

A comment saying "spare server only" is not a safeguard, so use the script
below instead of typing the commands by hand. It refuses to run on a machine
that looks like production.

```bash
sudo /opt/netlink/scripts/practice-restore.sh
```

The script checks three things and stops if any of them is true:

| Check | Why |
|---|---|
| Is there a `/opt/netlink/PRODUCTION` file? | `app.yml` writes it on every real server — the deliberate tripwire |
| Are the NetLink containers running here? | only production runs the services |
| Is anything serving HTTPS on 443? | only production terminates TLS |

It also asks you to type this machine's hostname before it does anything, so
a pasted command in the wrong terminal stops at the prompt.

### What it does, step by step

```bash
systemctl stop postgresql                       # cannot replace files under a running database
rm -rf /var/lib/postgresql/17/main/*            # the restore needs an empty folder
pgbackrest --stanza=netlink restore             # pull it back from the Storage Box
systemctl start postgresql                      # starts, then replays the 5-minute WAL files
```

The PostgreSQL major version must match. A backup from 17 will not restore
into 16 — the on-disk format is different.

### Then look at the data

```sql
SELECT (SELECT count(*) FROM users)             AS users,
       (SELECT count(*) FROM cards)             AS cards,
       (SELECT count(*) FROM orders)            AS orders,
       (SELECT max(created_at) FROM users)      AS newest_account;
```

**The last column is the one that matters.**

The counts tell you rows exist. They do not tell you when they are from.
This looks healthy:

```
 users | cards | orders | newest_account
-------+-------+--------+---------------------
  8420 |  9100 |  11200 | 2026-06-30 14:02:11
```

Thousands of rows, nothing obviously wrong — and if today is September, the
backup stopped working in June. Three months of customers, cards and sales
are gone, and the counts would never have shown it.

Checking that a backup *exists* is not the test. Checking that it is **from
today** is.

---

## Going back to a moment in time

Somebody ran a bad `UPDATE` at 14:32. You want 14:31.

This is why `archive_mode` is on: without continuous archiving you can only
go back to the last full backup, and everything after it is gone.

```bash
sudo systemctl stop postgresql

sudo -u postgres pgbackrest --stanza=netlink \
  --type=time --target="2026-09-23 14:31:00+03" \
  --target-action=promote \
  restore

sudo systemctl start postgresql
```

The timezone matters. `+03` is Yemen. Getting it wrong puts you three hours
off, which is long enough to lose the thing you were trying to save.

---

## The disk is gone — a real recovery

```bash
# 1. New server, same PostgreSQL version. Check it first:
psql --version

# 2. Build it. This installs PostgreSQL and the backup config, nothing else.
ansible-playbook -i inventory.ini base.yml postgres.yml

# 3. Stop the empty database it just started.
sudo systemctl stop postgresql
sudo -u postgres rm -rf /var/lib/postgresql/17/main/*

# 4. Pull everything back.
sudo -u postgres pgbackrest --stanza=netlink restore

# 5. Start it, and watch it replay the log.
sudo systemctl start postgresql
sudo tail -f /var/log/postgresql/postgresql-17-main.log

# 6. Only when the database is up.
ansible-playbook -i inventory.ini app.yml
```

**Order matters at step 6.** Starting the application against a database that
is still replaying will fail in ways that look like an application bug.

---

## What you cannot restore

Be clear about this before you need to be.

| | Where it is | If you lose it |
|---|---|---|
| Customer data | in the backup | recoverable |
| `TOKEN_KEY` | secrets store, **not** the backup | everyone is signed out |
| `CODE_VAULT_KEY` | secrets store, **not** the backup | **no customer can read their code again** |
| `OTP_KEY` | secrets store | codes in flight stop working |
| RADIUS secrets | secrets store | every router has to be re-enrolled |
| WireGuard private keys | on the routers | those routers re-enrol |

The second row is the dangerous one. `CODE_VAULT_KEY` is deliberately not in
the database, which is what makes a stolen dump useless — and it is also
what makes losing that key unrecoverable. Every customer would have to
rotate their code.

**Keep it somewhere other than this server, and check you still have it.**

---

## After any real restore

```bash
# Does the ledger still agree with the balances?
sudo -u postgres psql -d netlink -f /opt/netlink/scripts/reconcile.sql

# Any session stuck open from before the failure?
sudo -u postgres psql -d netlink -c "
  SELECT count(*) FROM sessions WHERE ended_at IS NULL;"
```

Sessions open at the moment of failure are closed by the reaper within a few
minutes. Customers may have to reconnect once. Nobody loses balance — usage
is only charged when accounting arrives, so a session lost mid-flight is
charged for what was reported, not for what it might have used.
