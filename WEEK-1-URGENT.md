# Week 1 — Fix This Now

**Do this before writing any new code.**

These five problems exist today, on your live system. Some are losing you money. Some are security holes.

Every task here is independent. You can do them in any order. But do them.

---

## Task 1 — The leaked password

**Time: 1 day · Priority: Critical**

### The problem

Open this file in your workspace:

```
Secript-Server-FR-clients.txt
```

Line 52 contains a real RADIUS shared secret, in plain text — a 64-character hex string:

```
secret = 5a53…<62 more characters>…c11d
```

**This document does not repeat the full value on purpose.** This file is in git. Open the original file on your machine to see it.

### Why this is dangerous

With this secret, and network access to port 1812, an attacker can:

- Send fake "Access-Accept" answers → free internet for anyone
- Send fake accounting → destroy your usage numbers
- Read the RADIUS traffic

### One more thing

The script tries to be careful. It reads the secret from Router 1 into a variable and prints:

> *"Shared secret was copied internally and was NOT displayed."*

But the script **never uses that variable**. It writes a fixed secret instead. So the careful part does nothing, and the message is not true.

This is not carelessness. It is what happens when config is edited by hand.

### What to do

**1. Make a new secret for every router. A different one for each.**

```bash
# Run this once per router. 32 bytes.
openssl rand -hex 32
```

**2. Change it on the server** — in `/etc/freeradius/3.0/clients.conf`:

```
client mikrotik_client_1 {
    ipaddr = 10.77.0.3
    secret = <the new secret for router 1>
    shortname = R1
    require_message_authenticator = yes
}
```

**3. Change it on each MikroTik:**

```
/radius set [find address=10.77.0.1] secret="<the new secret>"
```

**4. Restart FreeRADIUS and test one login on each router.**

**5. Delete the old file, and clean git history if it was ever committed:**

```bash
# Check first. Put the first 8 characters of the old secret here.
git log --all --oneline -S "<first 8 chars of the old secret>"
```

If it is in history, the history must be rewritten, or the repository replaced.

**Note:** the file is in `.gitignore`, so it will not be pushed to GitHub. But check your other repositories too.

### Also fix the naming

Your file says `# Router 3`, names the client `mikrotik_client_4`, sets `shortname = client-4`, and uses `10.77.0.6`. Your report says Router 3 is `10.77.0.5`.

**Nobody knows what is really on the server.**

While you are there, write down the real list:

| Router | Real IP | Client name | NAS-Identifier |
|---|---|---|---|
| R1 | | | |
| R2 | | | |
| R3 | | | |

---

## Task 2 — The 4 GB counting bug

**Time: 1 day · Priority: Critical — this is money**

### The problem

RADIUS counts data in a number that only reaches 4 GB (4,294,967,296 bytes). After that it goes back to zero.

The number of times it went back is sent in a **second field**:

| Field | What |
|---|---|
| `Acct-Input-Octets` | Bytes, but resets every 4 GB |
| `Acct-Input-Gigawords` | How many times it reset |

The real total is:

```
real total = Gigawords × 4294967296 + Octets
```

If your system reads only `Octets`, then **every session over 4 GB is counted wrong**.

Example: a customer uses 5 GB. You record 0.7 GB. He gets 4.3 GB free.

Your 5 GB and 10 GB packages are the ones you most want to sell. They are the ones counting wrong.

### How to check

Look at your accounting SQL in FreeRADIUS. Find the query that inserts into `radacct`.

**Good** (FreeRADIUS default) — it combines both:

```sql
AcctInputOctets = '%{%{Acct-Input-Gigawords}:-0}' << 32 |
                  '%{%{Acct-Input-Octets}:-0}'
```

**Bad** — only one field:

```sql
AcctInputOctets = '%{Acct-Input-Octets}'
```

Also check any query that adds up usage. And check the `radacct` column type — it must be `BIGINT`, not `INT`.

### How to test

1. Connect a card.
2. Download 5 GB (or set `Mikrotik-Total-Limit` low and watch the numbers).
3. Look at `radacct`. The number must be about 5,000,000,000.

If it shows about 700,000,000 — you found the bug.

### Also: sending the limit to MikroTik

The same problem in the other direction.

`Mikrotik-Total-Limit` also stops at 4 GB. For a 5 GB package you **must** also send:

```
Mikrotik-Total-Limit-Gigawords = 1
Mikrotik-Total-Limit           = 705032704
```

If you only send `Mikrotik-Total-Limit = 5368709120`, the router receives a wrapped, much smaller number, and cuts the customer off early.

### How much money

Check this:

```sql
-- Sessions that look suspiciously close to a 4 GB reset
SELECT COUNT(*), SUM(acctinputoctets + acctoutputoctets)
FROM radacct
WHERE acctinputoctets + acctoutputoctets > 3800000000;
```

If you have many sessions stopping just under 4 GB — that is the bug.

---

## Task 3 — Close SSH

**Time: 1 day · Priority: Critical**

### The problem

Port 22 is open to the whole internet. Robots try passwords on it every day, thousands of times.

### What to do

**1. Install Tailscale on the server and on your team's computers.**

```bash
curl -fsSL https://tailscale.com/install.sh | sh
sudo tailscale up
```

Free for small teams.

**2. Test that SSH works through Tailscale** before closing anything:

```bash
ssh user@<tailscale-ip>
```

**3. Only when that works — close port 22 to the internet.**

In the Hetzner Cloud firewall, remove the rule for port 22.

And on the machine:

```bash
sudo ufw allow in on tailscale0 to any port 22
sudo ufw deny 22
```

**4. Turn off password login:**

In `/etc/ssh/sshd_config`:

```
PermitRootLogin no
PasswordAuthentication no
PubkeyAuthentication yes
```

```bash
sudo systemctl restart sshd
```

⚠ **Keep one SSH session open while you test.** If you lock yourself out, use the Hetzner console to get back in.

### The result

| Port | Before | After |
|---|---|---|
| 22 | Open to the world | Only your team, through Tailscale |

This removes the most common way servers are attacked.

---

## Task 4 — Separate the routers in the tunnel

**Time: half a day · Priority: High**

### The problem

Today, every router in the WireGuard network can reach:

- Every other router
- Every port on your server

The routers are in shops. You do not control who touches them. One stolen or hacked router is a way into all the others, and into your server.

### What to do

On the server, add firewall rules for the WireGuard interface:

```bash
# Routers may reach ONLY the RADIUS ports on the server
sudo iptables -A INPUT -i wg0 -p udp --dport 1812 -j ACCEPT
sudo iptables -A INPUT -i wg0 -p udp --dport 1813 -j ACCEPT
sudo iptables -A INPUT -i wg0 -j DROP

# Routers may NOT reach each other
sudo iptables -A FORWARD -i wg0 -o wg0 -j DROP
```

Make it permanent:

```bash
sudo apt install iptables-persistent
sudo netfilter-persistent save
```

### Test it

From a router, try to reach another router:

```
/ping 10.77.0.4
```

It must fail.

### Also

Check for old WireGuard peers that are no longer used:

```bash
sudo wg show
```

Your report warns that `10.77.0.5` was used before by an older peer. Remove any peer you do not recognise.

---

## Task 5 — Backups

**Time: 1 day · Priority: Critical**

### The problem

If the server disk dies today, what do you lose?

If the answer is "everything" or "I am not sure" — this is the most dangerous item on the list.

### What to do

**1. Buy a Hetzner Storage Box** (BX11, about €4/month).

**2. Install pgBackRest:**

```bash
sudo apt install pgbackrest
```

**3. Configure it** in `/etc/pgbackrest/pgbackrest.conf`:

```ini
[global]
repo1-type=sftp
repo1-path=/backup
repo1-retention-full=7
repo1-cipher-type=aes-256-cbc
repo1-cipher-pass=<a long random password — keep it safe and separate>

[netlink]
pg1-path=/var/lib/postgresql/16/main
```

**4. Turn on continuous archiving** in `postgresql.conf`:

```
archive_mode = on
archive_command = 'pgbackrest --stanza=netlink archive-push %p'
```

**5. First full backup:**

```bash
sudo -u postgres pgbackrest --stanza=netlink --type=full backup
```

**6. Put it on a timer** — full backup weekly, incremental daily.

**7. Also turn on Hetzner server snapshots** — every night.

### The most important part

**Test the restore. This month. Then every month.**

```bash
# Restore to a different folder and check it opens
sudo -u postgres pgbackrest --stanza=netlink \
  --delta --target-timeline=current restore
```

Put it in the calendar. A backup nobody restored is not a backup — it is a hope.

---

## Task 6 — Reduce the database permissions

**Time: half a day · Priority: High**

### The problem

The FreeRADIUS database user can probably do anything — including deleting tables.

### What to do

Give it only what it needs:

```sql
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM radius_user;

GRANT SELECT ON radcheck, radreply, radusergroup, radgroupcheck,
                radgroupreply, nas TO radius_user;
GRANT SELECT, INSERT, UPDATE ON radacct TO radius_user;
GRANT INSERT ON radpostauth TO radius_user;
```

No `DROP`. No `DELETE`. No `CREATE`.

### Also check the triggers

```sql
SHOW TRIGGERS;
SELECT routine_name, definer FROM information_schema.routines;
```

If any trigger or procedure has `DEFINER = root@localhost`, it runs with full power. Change it to a limited user.

---

## Checklist

| # | Task | Done |
|---|---|---|
| 1 | New secret on every router, different for each | ☐ |
| 1b | Real router list written down | ☐ |
| 1c | Old secret file deleted, git history checked | ☐ |
| 2 | 4 GB counting checked | ☐ |
| 2b | `Mikrotik-Total-Limit-Gigawords` being sent | ☐ |
| 3 | Tailscale installed, port 22 closed | ☐ |
| 3b | Password login turned off | ☐ |
| 4 | Routers cannot reach each other | ☐ |
| 4b | Old WireGuard peers removed | ☐ |
| 5 | pgBackRest running to Storage Box | ☐ |
| 5b | **Restore tested** | ☐ |
| 6 | Database user permissions reduced | ☐ |

---

## After this

When all boxes are ticked, the ground is safe.

Then we start building: `PLAN.md`, Phase 1.

---

*If any step is unclear, ask me before you run it. Some of these can lock you out of the server if done in the wrong order.*
