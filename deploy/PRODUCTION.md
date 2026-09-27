# Going to production

Read this once end to end before running anything. Two of the steps are
irreversible if done in the wrong order.

---

## Before you start

| | |
|---|---|
| A Hetzner server | CCX23 or larger. **Dedicated** CPU — PostgreSQL is on this machine and databases behave badly on shared CPU. |
| Ubuntu 24.04 or 26.04 LTS | Both verified. 26.04 is `resolute`; PGDG and Timescale both publish for it. |
| A Storage Box | BX11, about €4/month. Backups must not live on the disk they protect. |
| DNS | `api.netlinks.dev` pointing at the server |
| Tailscale | working on **your** machine first |
| The six keys | `deploy/secrets/README.md` |

---

## Found on staging: the tunnel MTU, and why it does not look like MTU

Hit on the first real deployment, from Windows/WSL over a Yemeni
connection. It will happen again on production from the same laptop.

**Symptom.** `base.yml` succeeded. Then SSH to the server's Tailscale
address hung and died with `Connection closed by 100.x.y.z port 22`, while
the same key on the same account over the **public** address worked fine.
The server's own log said:

```
sshd[5775]: Timeout before authentication for connection
            from 100.91.217.36 to 100.111.51.51
```

**Why it misleads.** The TCP connection succeeds, so the network looks up.
`ping` succeeds, so the tunnel looks up. `tailscale ping` returns a pong,
so Tailscale looks up. Every small-packet test passes. Only the SSH key
exchange, which needs full-size packets, fails — and it fails as a
*timeout*, which reads like a firewall or a hung service.

**The measurement that settled it.** Not one ping, twenty:

| | Loss |
|---|---|
| 100-byte packets through the tunnel | 5% (background) |
| 1200-byte packets through the tunnel | **100%** |
| 100-byte packets direct, no tunnel | 0% |

Single pings had been giving patchy answers — 1140 failing while 1160
passed — because 5% background loss makes a one-packet test meaningless.
A clean MTU limit is a cliff, not a patch, so the patchiness was the clue
that the *method* was wrong, not the theory.

**Cause.** Tailscale sets `tailscale0` to MTU 1280, assuming the path can
also carry ~60 bytes of WireGuard/UDP/IP on top. This path cannot. Inner
packets of 1208 bytes arrived; 1228 never did.

**Fix**, on the machine running Ansible, not the server:

```bash
sudo mkdir -p /etc/systemd/system/tailscaled.service.d
sudo tee /etc/systemd/system/tailscaled.service.d/mtu.conf <<'EOF'
[Service]
Environment=TS_DEBUG_MTU=1200
EOF
sudo systemctl daemon-reload && sudo systemctl restart tailscaled
```

Lowering it on the client alone is enough for TCP: at MTU 1200 the client
advertises MSS 1160 and the server honours it in both directions. Setting
it by hand with `ip link set` works but is lost on the next restart, which
would break Ansible again later for no visible reason.

**If SSH over a tunnel ever times out after authentication starts, measure
loss at two packet sizes before anything else.**

---

## Order

```bash
cp deploy/ansible/inventory.example.ini deploy/ansible/inventory.ini
# fill it in

cp deploy/secrets/production.example.yaml deploy/secrets/production.yaml
# fill it in, then:
sops -e -i deploy/secrets/production.yaml

# The dashboard, if admin_domain is set in the inventory. app.yml copies these
# files; it does not build them, and it stops with a clear message if they are
# missing. Run this in a shell that has node — on Windows that is PowerShell or
# Git Bash, NOT WSL, which has no node of its own.
cd web && npm install && npm run build && cd ..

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

# 6. The dashboard is served, and the API is reachable from the same origin.
curl -sI https://admin.netlinks.dev/ | head -1
curl -sS https://admin.netlinks.dev/v1/meta/health
# The second one matters more than it looks: the dashboard has no CORS to fall
# back on. If /v1 is not proxied on this host, every page loads and every
# request fails.

# 7. Source maps are not served.
curl -so /dev/null -w '%{http_code}\n' \
  https://admin.netlinks.dev/assets/$(ls web/dist/assets/*.js.map | xargs -n1 basename)
# expect 404. They are built and deliberately not uploaded; this checks that
# nothing put them back.

# 8. The dashboard's security headers are actually on the page.
curl -sI https://admin.netlinks.dev/ | grep -ci "content-security-policy"
# expect 1. This is checked on the live host and not only in CI, because the
# way it failed the first time was invisible in the config file: nginx's
# add_header does not inherit into a location that sets any add_header of its
# own, so every line was correct and no header was sent. The only honest test
# is to ask the running server.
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
| SMS | **built**, against our own httpSMS gateway. Not yet proven with a real message. |
| Router provisioning | the config builder is verified; apply and enrol are not built |
| Dashboards | the team dashboard is built; operator reporting is not |

---

## The SMS gateway is a phone, and that changes the runbook

`SMS_PROVIDER=httpsms` sends through our own gateway at `sms.sstd.cc`. That is a
server **plus an Android phone holding the SIM**. The phone polls for work and
does the sending.

So the failure mode is unlike any other part of this system:

- A successful send means **queued**, not delivered. Nothing in the API knows
  whether the customer got the code.
- If the phone dies, loses data or its app is killed, **registration stops for
  the whole country** and every other signal stays green. The API answers 200.
  Sends "succeed", because the gateway accepted them.

Three alerts exist only because of that, in `monitoring.yml`:

| Alert | Means |
|---|---|
| `SMSGatewayOffline` | the phone has not asked for work in 15 minutes |
| `SMSGatewayUnreachable` | we cannot ask — so `SMSGatewayOffline` is blind and must not be trusted |
| `SMSSendsFailing` | we are reaching the gateway and it is refusing |

**Before going to production, do these two things:**

1. Put the gateway phone on a **charger that is not going to be unplugged**, on
   wifi as well as mobile data. `watchSMSGateway` logs a warning every five
   minutes while it is not charging — that warning is the whole reason it is
   there.
2. Send yourself a real code and check the Arabic renders on a cheap phone.
   The text is 62 of the 70 characters one Arabic SMS allows; a longer one costs
   two messages per registration and nothing else would notice.

Config lives in `deploy/secrets/production.yaml`, never the inventory:
`sms_provider`, `sms_httpsms_base_url`, `sms_httpsms_api_key`,
`sms_httpsms_from`. All four together — `app.yml` refuses a half-configured
gateway, because one that came up half-set would answer every registration with
a 200 and deliver nothing.
