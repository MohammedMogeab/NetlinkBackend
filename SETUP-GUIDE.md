# Your setup guide

Everything **you** have to do, in order. Nothing here needs me.

Total: about **45 minutes** of clicking, and roughly **€38/month**.

Tick each box as you go.

---

## Before anything — one decision

We are deploying to a **staging server first**, not production.

Two reasons, both honest:

**None of the deployment has ever been run.** I wrote it carefully and I
expect the first two or three attempts to fail. Finding that out on a €4
throwaway is better than on the machine your customers depend on.

**It unblocks you today.** The production server *refuses to start* without
an SMS provider — deliberately, because the alternative is OTP codes sitting
in the log where anyone with log access can read them. Staging is allowed to
print them, so we can prove the whole deployment works while the SMS decision
is still open.

Production is then the same playbooks, run a second time, already debugged.

---

# Step 1 — Buy the staging server

☐ Go to **console.hetzner.cloud** → *Add Server*

| Field | Choose |
|---|---|
| Location | Falkenstein or Nuremberg |
| Image | **Ubuntu 24.04** |
| Type | **CPX11** — shared, 2 vCPU, 2 GB |
| SSH key | add yours, or create one |
| Name | `netlink-staging` |

**Cost: ~€4/month.**

☐ Write down the **IPv4 address** it gives you.

> Only staging uses CPX11. Production needs **CCX23** — dedicated CPU —
> because PostgreSQL will be on it, and databases behave badly on shared vCPU.

---

# Step 2 — Tailscale

This is how I reach the server. Port 22 gets closed to the internet, so
without it there is no way in except the Hetzner console.

☐ Install on **your Windows machine**: https://tailscale.com/download
☐ Open it, sign in (Google or GitHub is fine)
☐ Confirm it says **Connected**

☐ Make an auth key for the server:

1. Go to **login.tailscale.com** → *Settings* → *Keys*
2. **Generate auth key**
3. Turn on **Reusable** and **Ephemeral: off**
4. Copy it — it starts `tskey-auth-...`

☐ Paste it into `deploy/secrets/production.yaml`, on the line:

```yaml
tailscale_auth_key:   ""
```

> You will only see that key once. If you lose it, make another; there is no
> harm in having several.

---

# Step 3 — One DNS record

☐ Wherever you registered **netlinks.dev**, add:

```
api-staging.netlinks.dev.   A   <staging server IP>
```

Thirty seconds, no cost. Then check it:

```bash
nslookup api-staging.netlinks.dev
```

It should answer with the staging IP. DNS can take a few minutes to spread.

**Why staging needs this at all.** The nginx configuration refuses plain
HTTP rather than redirecting it, so that a token never crosses the network in
the clear. Without a name and a certificate, nginx serves nothing — and
nginx, TLS and certbot would then stay untested until production, where
certbot is exactly the kind of thing that fails on the first attempt.

One record buys us meeting that failure on a €4 machine instead.

**I cannot create it.** I have no access to your domain.

---

# Step 4 — The keys are already done

☐ Open `deploy/secrets/production.yaml`

The six keys are already in there. I generated them and deliberately did not
print them in our conversation — a chat transcript is far less protected than
a file on your own disk.

☐ **Copy these three somewhere safe, outside this computer:**

```
code_hmac_key
code_vault_key
backup_repo_password
```

A password manager **and** printed on paper in a safe.

**Why these three specifically:**

| If you lose | What happens |
|---|---|
| `code_hmac_key` | **no card can authenticate.** Every customer is offline. |
| `code_vault_key` | **no customer can ever read their code again** |
| `backup_repo_password` | **every backup is unreadable** |

Those keys are deliberately not in the database — that is exactly what makes
a stolen database dump useless to a thief. And it is exactly what makes
losing them unrecoverable. Not by me, not by Hetzner, not by anyone.

☐ Set a calendar reminder: **every 3 months, open them and check you can
still read them.** People discover a lost key on the day they need it.

---

# Step 5 — Tell me five things

Paste these to me:

☐ **1.** The staging server's IPv4 address
☐ **2.** Its Tailscale name, from login.tailscale.com
☐ **3.** The SSH user — usually `root` on a fresh Hetzner server
☐ **4.** That `nslookup api-staging.netlinks.dev` resolves
☐ **5.** That you copied the three keys somewhere safe

That is everything for staging.

---

# Later — for production

Do these only once staging works.

☐ **CCX23 server** — dedicated CPU, 16 GB. ~€30/month.

☐ **Storage Box BX11** for backups
   Hetzner **Robot** (not Cloud) → *Storage Box* → Order
   Enable SSH/SFTP in its settings
   Note the hostname `uXXXXXX.your-storagebox.de` and username
   ~€4/month

☐ **DNS** — point these at the production server:

```
api.netlinks.dev         A   <production IP>
provision.netlinks.dev   A   <production IP>
cdn.netlinks.dev         A   <production IP>
```

`api-staging.netlinks.dev` stays pointed at staging. Keeping both means the
next change can be tried somewhere before it reaches customers.

☐ **An SMS provider.** This is a hard blocker for production, not a
preference. Until one is chosen, the server will not start with `ENV=production`.

---

# One thing the domain change means for the app

You said the domain is **netlinks.dev**. I have changed it everywhere on the
server side.

But `API.md` says the base URL is `https://api.netlink.cc/v1`, and **your
mobile app is built against that.** Somebody has to change one line in the
app's `app.json`:

```json
"extra": { "apiBaseUrl": "https://api.netlinks.dev/v1" }
```

That is a config value, not code — but it is the app's file, and you told me
not to touch the app. **Please pass it to whoever owns it.**

If it is missed, the app will call `netlink.cc`, which does not exist, and
nothing will work. It will look like a server problem.

There is a second, quieter version of the same problem: the routers' walled
garden will allow `api.netlinks.dev`. If the app asks for a different name, a
customer with no data reaches nothing and cannot buy — and nobody finds out,
because it looks like a bad market rather than a broken setting.

---

# Costs

| | Monthly |
|---|---|
| Staging (CPX11) | €4 |
| Production (CCX23) | €30 |
| Backups (BX11) | €4 |
| Monitoring (Grafana Cloud free tier) | €0 |
| **Total** | **~€38** |

You can start with just the €4.
