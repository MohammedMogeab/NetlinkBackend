# Going to production

Read this once end to end before running anything. Two of the steps are
irreversible if done in the wrong order.

---

## Before you start

| | |
|---|---|
| A Hetzner server | CCX23 or larger. **Dedicated** CPU — PostgreSQL is on this machine and databases behave badly on shared CPU. |
| Ubuntu 24.04 LTS | |
| A Storage Box | BX11, about €4/month. Backups must not live on the disk they protect. |
| DNS | `api.netlinks.dev` pointing at the server |
| Tailscale | working on **your** machine first |
| The six keys | `deploy/secrets/README.md` |

---

## Order

```bash
cp deploy/ansible/inventory.example.ini deploy/ansible/inventory.ini
# fill it in

cp deploy/secrets/production.example.yaml deploy/secrets/production.yaml
# fill it in, then:
sops -e -i deploy/secrets/production.yaml

sops -d deploy/secrets/production.yaml > /tmp/s.yaml
cd deploy/ansible

ansible-playbook -i inventory.ini preflight.yml  -e @/tmp/s.yaml
ansible-playbook -i inventory.ini base.yml       -e @/tmp/s.yaml
ansible-playbook -i inventory.ini postgres.yml   -e @/tmp/s.yaml
ansible-playbook -i inventory.ini app.yml        -e @/tmp/s.yaml
ansible-playbook -i inventory.ini monitoring.yml -e @/tmp/s.yaml

shred -u /tmp/s.yaml
```

**`base.yml` first, always.** It closes SSH to the internet. Running the
others on an open server leaves a window where the database exists and the
front door is unlocked.

**Test Tailscale before `base.yml`.** If it is not working, that playbook
locks you out and the only way back is the Hetzner console.

---

## Then check, in this order

```bash
# 1. Only three ports are open.
sudo ufw status

# 2. The database is not reachable from outside.
ss -tlnp | grep 5432          # 127.0.0.1 only

# 3. The API answers.
curl -sS https://api.netlinks.dev/v1/meta/health

# 4. Plain HTTP is refused, not redirected.
curl -sS http://api.netlinks.dev/v1/meta/health
# expect 403. A redirect means the first request — carrying a token —
# already crossed the network in the clear.

# 5. A backup exists.
sudo -u postgres pgbackrest --stanza=netlink info
```

---

## And then the one that actually matters

**Restore the backup onto a second machine.** Before you have customers.

`deploy/RESTORE.md`. Until you have done it once, you do not have backups —
you have files you hope are backups.

---

## What is not ready yet

Be honest with yourself about this list before opening to customers.

| | State |
|---|---|
| Sign up, sign in, sessions | done |
| Packages, cards, balance | done |
| **Buying** | **not built.** `orders` is next. |
| Payments | no provider confirmed — `PRD.md` Q-1 |
| SMS | no provider confirmed. The server refuses to start in production without one, so this is a hard blocker. |
| Router provisioning | the config builder is verified; apply and enrol are not built |
| Dashboards | not built |

The SMS one is the immediate blocker: with `SMS_PROVIDER` unset the server
will not start in production, deliberately, because the alternative is OTP
codes going to the log where anyone with log access can read them.
