# Building the server

Four playbooks. The goal is not automation for its own sake — it is that
**the server can be rebuilt from nothing in about 30 minutes, from git, by
one person.**

Today that is not true of the existing server. Nobody can say exactly what is
installed on it or what was changed by hand. After this, anyone can read
`base.yml` and know.

---

## What runs where

One server, four layers:

```
  nginx            TLS, the public door
  netlink-api      the app's backend          (Docker)
  netlink-aaa      the RADIUS brain           (Docker)
  FreeRADIUS       speaks the protocol        (Docker)
  WireGuard        the tunnel to the routers  (on the host)
  PostgreSQL       everything                 (on the host)
```

**PostgreSQL is not in Docker.** The database is the one thing you cannot
lose. A container layer between it and the disk is one more way to lose it,
and it makes backups, tuning and recovery harder for no gain. If you ever
hire someone to help with the database, they expect a normal installation.

**WireGuard is not in Docker either.** It works with the Linux kernel
directly. Simpler and faster outside a container.

---

## Order

```bash
ansible-playbook -i inventory.ini preflight.yml  # look before touching
ansible-playbook -i inventory.ini base.yml       # users, ssh, firewall
ansible-playbook -i inventory.ini postgres.yml   # database + backups
ansible-playbook -i inventory.ini app.yml        # docker + the services
ansible-playbook -i inventory.ini monitoring.yml # metrics and alerts
```

`preflight.yml` first — it changes nothing and stops if the machine is not
empty. Then `base.yml`, always before the rest. It closes SSH to the internet, and running the
others on an open server means a window where the database exists and the
door is unlocked.

---

## Before the first run

You need three things:

1. **A Hetzner server.** CCX23 or larger — 4 dedicated vCPU, 16 GB. Dedicated
   CPU, not shared: PostgreSQL is on this machine and databases behave badly
   on shared CPU.

2. **Tailscale set up** on your own machine and an auth key ready. `base.yml`
   closes port 22 to the internet, so if Tailscale is not working first you
   lock yourself out. Read `base.yml` before running it.

3. **Secrets decrypted.** See `../secrets/README.md`. The playbooks refuse to
   run without them rather than inventing keys — a server that invents a
   token key signs tokens nobody can verify, and every customer is signed out
   the next time it restarts.

---

## What to check afterwards

```bash
# Ports open to the internet: 80, 443, 51820. Nothing else.
sudo ufw status

# SSH refuses passwords and root.
sudo sshd -T | grep -E 'permitrootlogin|passwordauthentication'

# The database is not reachable from outside.
ss -tlnp | grep 5432      # 127.0.0.1 only

# A backup exists, and can be restored.
sudo -u postgres pgbackrest --stanza=netlink info
```

The last one is the only one that matters on the day something goes wrong.
See `../RESTORE.md` — and run it once before you need it.
