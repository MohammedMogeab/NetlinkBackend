# Testing the whole thing, end to end

Five phases. Each one proves something the next depends on, so do them in order
and stop at the first thing that does not match.

Phases 1–4 need no hardware. Phase 5 is the MikroTik.

| | What it proves | Needs |
|---|---|---|
| 0 | the new code is on the server | 3 min |
| 1 | there is something to sell | 1 min |
| 2 | a customer can buy and gets a real code | 10 min |
| 3 | that code actually authenticates | 5 min |
| 4 | *(optional)* a top-up keeps the remainder | 5 min |
| 5 | a real router lets a real phone online | a CHR or spare router |

Throughout: `SERVER` is the tailnet address `100.111.51.51`, and the public API
is `https://api-staging.netlinks.dev`.

---

## Phase 0 — Deploy

From WSL on your laptop:

```bash
cd /mnt/d/workspace/netlinkbackend/deploy/ansible
ansible-playbook -i inventory.ini app.yml -e @../secrets/production.yaml
```

**Look for** `failed=0`, and this line:

```
They must all be the same build → All three images are from <sha>
```

If that assert fails, one image did not pull. Nothing else is worth debugging
until it passes.

Then get onto the server — everything from here runs there:

```bash
ssh -i ~/.ssh/hetzner mohammedmogeab@100.111.51.51
```

---

## Phase 1 — Something to sell

First an **admin** account. This is the only one that has to be made on the
server — creating a login through the API needs a login.

```bash
netlink-admin staff add \
  -phone +967771000001 -name "Mohammed" -password "choose-something-long" \
  -role admin
```

Then the package. You can do this on the server:

```bash
netlink-admin package add \
  -name-ar "١ غيغا" -name-en "1 GB" \
  -price 150000 -data-gb 1 -days 30

netlink-admin package list
```

…or from your laptop, which is how the team will actually do it — see
`ADMIN-GUIDE.md`:

```bash
export NETLINK_API=https://api-staging.netlinks.dev
netlinkctl login -phone +967771000001 -password "choose-something-long"
netlinkctl package add -name-ar "١ غيغا" -name-en "1 GB" \
                       -price 150000 -data-gb 1 -days 30
netlinkctl package list
```

**Keep the package id it prints.** Call it `PKG`.

> An admin account can also settle orders, so one account covers this whole
> guide. In real use most of the team gets `staff` instead: it can run sites,
> routers and orders, and cannot change an operator's revenue share or create
> logins.

> **Why staff at all.** No payment provider is chosen, so nothing can mark an
> order paid. `POST /v1/orders/{id}/settle` stands in for it and is staff-only —
> if a customer could call it, anyone reading the route list would have free
> internet. It is the first thing to delete when a real provider is wired in.

Check the package is visible to the app, from your laptop:

```bash
curl -s https://api-staging.netlinks.dev/v1/packages | head -20
```

That needs no token — the price list is public.

---

## Phase 2 — A customer buys, and gets a real code

### 2.1 Register

```bash
curl -s -X POST https://api-staging.netlinks.dev/v1/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"fullName":"Test Customer","phone":"+967771000002",
       "password":"customer-password-1","role":"customer"}'
```

You get a **challengeId**, not tokens. Registration sends an OTP.

### 2.2 Read the OTP out of the log

There is no SMS provider, so the code is printed. **On the server:**

```bash
sudo docker compose -f /opt/netlink/docker-compose.yml logs api \
  | grep -i '"code"' | tail -3
```

> This is exactly why the server **refuses to start** with `ENV=production` and
> no SMS provider. Anyone who can read the log can sign in as any customer. It is
> acceptable on staging and nowhere else.

### 2.3 Verify

```bash
curl -s -X POST https://api-staging.netlinks.dev/v1/auth/otp/verify \
  -H 'Content-Type: application/json' \
  -d '{"challengeId":"<CHALLENGE>","code":"<OTP>"}'
```

Now you have an `accessToken`. Call it `CUST`.

### 2.4 Buy

```bash
curl -s -X POST https://api-staging.netlinks.dev/v1/orders \
  -H "Authorization: Bearer $CUST" \
  -H 'Content-Type: application/json' \
  -d '{"packageId":"<PKG>","paymentMethod":"manual"}'
```

Note the `totalMinor` that comes back: **150000**, from the catalog. Try sending
`"totalMinor":1` as well — it is ignored, which is the point.

Keep the order id as `ORDER`.

### 2.5 Settle, as staff

Sign in as the staff account:

```bash
curl -s -X POST https://api-staging.netlinks.dev/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"phone":"+967771000001","password":"choose-something-long","audience":"console"}'
```

`"audience":"console"` is required for a staff or admin account. Leaving it out
asks for an app session, and the server answers `WRONG_CLIENT` — a team account
does not sign in to the phone app. Use `operator` for an operator account and
`app` (or nothing) for a customer. See `internal/auth/audience.go`.

Take that `accessToken` as `STAFF`, then:

```bash
curl -s -X POST https://api-staging.netlinks.dev/v1/orders/$ORDER/settle \
  -H "Authorization: Bearer $STAFF"
```

**A `cardId` comes back.** That is a real card with a real code.

Worth one extra check — a customer must not be able to do this:

```bash
curl -s -X POST https://api-staging.netlinks.dev/v1/orders/$ORDER/settle \
  -H "Authorization: Bearer $CUST"
```

Expect **403 FORBIDDEN**.

### 2.6 Read the code

```bash
curl -s https://api-staging.netlinks.dev/v1/cards/active \
  -H "Authorization: Bearer $CUST"
```

`loginId` is what a customer types at a hotspot — something like
`NLK7M2PQ@nl`. **Keep the part before the `@` as `CODE`.**

---

## Phase 3 — Does that code actually authenticate?

This is the step that matters, and it needs no router.

Yesterday the same test answered `unknown_code`, because no card existed. Now one
does.

**On the server**, using the already-enrolled test router `nl-test-01`:

```bash
# The router's real secret, from the file RADIUS actually reads
SECRET=$(sudo awk '/^client r10-77-0-2/,/^}/{ if ($1=="secret") print $3 }' \
  /opt/netlink/freeradius/clients.conf)

# FreeRADIUS picks a client by source address, and 10.77.0.2 belongs to a router
# that does not exist. Allow the same secret from the server's own tunnel address
# for this test; sync puts the file back afterwards.
sudo tee -a /opt/netlink/freeradius/clients.conf >/dev/null <<EOF

client testsource {
	ipaddr = 10.77.0.1
	secret = $SECRET
	shortname = testsource
	nas_type = other
}
EOF
sudo docker compose -f /opt/netlink/docker-compose.yml restart freeradius
sleep 6

# The real code, through the real path
sudo docker compose -f /opt/netlink/docker-compose.yml exec -T freeradius \
  sh -c "echo 'User-Name=<CODE>,User-Password=<CODE>,NAS-Identifier=nl-test-01' \
         | /opt/bin/radclient -x 10.77.0.1:1812 auth $SECRET"
```

**Expect `Access-Accept`**, with `Mikrotik-Rate-Limit` and a data limit in the
reply.

Then see what the server thought:

```bash
sudo docker compose -f /opt/netlink/docker-compose.yml logs --tail=5 aaa
```

And put the file back:

```bash
netlink-provision sync
```

### What each answer means

| Answer | Meaning |
|---|---|
| `Access-Accept` | **the whole chain works** |
| `unknown_code` | the code was typed wrong, or it is from a different card |
| `router_not_live` | the router is not `live` — run `netlink-provision golive` |
| `packet from a router we do not know` | `NAS-Identifier` did not match |
| no reply at all | the secret is wrong, or the client block is missing |

---

## Phase 4 — Optional: prove a top-up keeps the remainder

The rule most likely to cause a complaint. Buy again with `topUp: true`:

```bash
curl -s -X POST https://api-staging.netlinks.dev/v1/orders \
  -H "Authorization: Bearer $CUST" -H 'Content-Type: application/json' \
  -d '{"packageId":"<PKG>","paymentMethod":"manual","topUp":true}'
```

Settle it as staff, then:

```bash
curl -s https://api-staging.netlinks.dev/v1/cards/active \
  -H "Authorization: Bearer $CUST"
```

Check three things:

- the balance is **2 GB**, not 1 — the remainder carried over
- the `loginId` is **different** — a top-up issues a new code
- `replacesLoginId` names the old one, which is how a customer who types the old
  code learns why it stopped

---

## Phase 5 — A real MikroTik

### Before you start — read this

The script **modifies an existing hotspot profile** to use RADIUS. If the router
is currently serving customers with local hotspot users, **they stop working**,
and that part is not undone by deleting NetLink-tagged items.

So: a **CHR** or a **spare router**. Not a router earning money today.

Two requirements:

1. **RouterOS 7 or later.** Version 6 has no WireGuard and is refused.
2. **A hotspot must already exist** — run `/ip hotspot setup` first. NetLink
   configures a hotspot; it does not create one. Without one the script tells you
   so instead of half-failing.

### 5.1 Enrol it

On the server:

```bash
netlink-provision operator -name "Friend's Shop"
netlink-provision site -operator <OPERATOR> -name "Branch 1" -city Sanaa

netlink-provision enrol -site <SITE> -name "Counter" \
  -nas nl-sanaa-01 -version 7.14.2 -board "hAP ac2" > /tmp/router.rsc
```

It prints the router id and its tunnel address. The config goes to the file.

> If the hotspot profile on the router is not the default `hsprof1`, add
> `-hotspot-profile <name>`.

### 5.2 Put it on the router

Copy `/tmp/router.rsc` off the server and paste it into the router's terminal
(Winbox → New Terminal, or SSH).

**Watch for** `NetLink: configuration revision 1 applied` at the end. If you
instead see `no hotspot profile hsprof1`, go back and run `/ip hotspot setup`.

### 5.3 Tell us its key

On the router:

```
/interface/wireguard print
```

Copy the `public-key`. Back on the server:

```bash
netlink-provision confirm -router <ROUTER> -key "<PUBLIC-KEY>"
netlink-provision sync
netlink-provision golive -router <ROUTER>
netlink-provision list
```

> **From a laptop instead**, with no server login at all:
>
> ```bash
> netlinkctl router confirm -id <ROUTER> -key "<PUBLIC-KEY>"
> # wait a minute — a timer on the server rewrites the two config files
> netlinkctl router golive -id <ROUTER>
> netlinkctl router list
> ```
>
> There is no `sync` step. `netlink-sync.timer` runs every minute and applies
> the change only if the rendered files actually differ. Check it with
> `systemctl list-timers netlink-sync.timer`.

### 5.4 Is the tunnel really up?

This is the first thing only real hardware can prove:

```bash
sudo wg show wg-netlink
```

**Look for a `latest handshake`** against the new peer, and non-zero transfer.
That one line proves the endpoint, both keys, the firewall and the MTU are all
correct.

If there is no handshake, on the router:

```
/ping 10.77.0.1
/interface/wireguard/peers print detail
```

### 5.5 A real customer

Connect a phone to the hotspot's WiFi, open the login page, and enter:

- **username:** `CODE` from Phase 2 (or a fresh one)
- **password:** the same code

**It should let you online.** Then, on the server:

```bash
sudo docker compose -f /opt/netlink/docker-compose.yml logs --tail=20 aaa
netlink-provision list
```

And check the balance moved — which proves accounting, not just authentication:

```bash
curl -s https://api-staging.netlinks.dev/v1/cards/active \
  -H "Authorization: Bearer $CUST"
```

`dataUsedBytes` should be above zero, and climbing while the phone is browsing.

---

## When something fails

Ask in this order. Each answer rules out everything below it.

```bash
# Is the tunnel up?
sudo wg show wg-netlink

# Is RADIUS listening where our config says?  (expect 10.77.0.1:1812)
sudo ss -ulnp | grep 181

# Is the router known, and live?
netlink-provision list

# What did the brain think?
sudo docker compose -f /opt/netlink/docker-compose.yml logs --tail=30 aaa

# What did FreeRADIUS think?
sudo docker compose -f /opt/netlink/docker-compose.yml logs --tail=30 freeradius
```

The `aaa` log is the most useful of these. It says the code, the NAS and the
reason, which is usually the whole answer.

---

## What this does not test

Being clear, so nothing is assumed:

- **Real payment.** `settle` is a stand-in. No provider is chosen.
- **Real SMS.** OTPs are read from the log. This blocks production.
- **Backups.** Staging deliberately has none — no Storage Box, and
  `archive_mode` is off on purpose.
- **Two routers at once.** Roaming between hotspots on one code is the point of
  the product and needs a second router.
- **The dashboards.** Not built.
- **That `golive` means working.** It checks only that a public key was
  recorded — not the tunnel, not RADIUS, not the walled garden. Phase 5 above
  is still the only thing that proves a router works.
