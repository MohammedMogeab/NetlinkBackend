# From an empty server to an operator who has been paid

One run, in order, the way it actually happens. Follow it top to bottom.

`ADMIN-GUIDE.md` explains every command in detail and `TEST-GUIDE.md` proves
the customer side works. **This is the story they belong to** — what you do
first, what you do next, and what must be true before you move on.

Do it once on staging with people you know. Then do it again for real.

---

## The cast

Names are used all the way through, so you can follow who is doing what.

| | Who | Does |
|---|---|---|
| **Mohammed** | admin, you | money and logins: operators, prices, packages, statements |
| **Ahmed** | staff, field engineer | shops and routers, and ringing applicants |
| **Salem** | the operator | owns two shops in عتق with Wi-Fi. Not our staff |
| **Fatima** | a customer | buys a code and uses it |

**staff and admin is a line about money, not seniority.** Ahmed can enrol a
router at six in the morning. He cannot set what we pay Salem per gigabyte.

---

## Before you start

| | |
|---|---|
| Server | `ssh -i ~/.ssh/hetzner mohammedmogeab@100.111.51.51` (over Tailscale) |
| Team dashboard | `https://admin.netlinks.dev` |
| Public site | `https://netlinks.dev` |
| Operator portal | `https://netlinks.dev/operator/login` |
| API | `https://api-staging.netlinks.dev` |

Get the command-line tool on your own machine:

```bash
curl -fsSL https://get.netlinks.dev | sh
netlinkctl --version
```

Everything below can be done **either** with `netlinkctl` **or** in the
dashboard. Both call the same API and both are recorded. Use whichever you
like; the commands are shown because they are easier to write down.

---

# Act 1 — The first admin

**Who:** you, once, on the server. **Why on the server:** creating a login
through the API needs a login, and at this moment there are none.

```bash
ssh -i ~/.ssh/hetzner mohammedmogeab@100.111.51.51
netlink-admin staff add -phone +967771234567 -name "Mohammed" \
                        -password '...' -role admin
```

> This is the **only** account that will never appear in the audit log. Every
> other thing anybody does from here on is recorded with their name against it.

**Before moving on:** sign in at `https://admin.netlinks.dev` with that number
and password. If you cannot sign in, nothing below will work.

---

# Act 2 — Your team

From your own machine now. Never on the server again except to look at logs.

```bash
netlinkctl login                       # once, caches a token in ~/.netlink
netlinkctl staff add -phone +967771234568 -name "Ahmed" \
                     -password '...' -role staff \
                     -reason "new field engineer"
```

**Tell Ahmed the password yourself — say it, do not send it.** It is never
printed again and never stored; only its hash is.

**Before moving on:** have Ahmed sign in. Then have him try something admin:

```bash
# as Ahmed
netlinkctl operator add -name "test" -reason "checking"
```

It must be refused. If a staff account can add an operator, stop and tell us.

---

# Act 3 — What customers can buy

Nothing can be sold until a package exists. Admin only, because a package is a
price.

```bash
netlinkctl package add -name-ar "١ غيغا" -name-en "1 GB" \
                       -price 150000 -days 30 -data-gb 1 \
                       -reason "launch pricing"

netlinkctl package add -name-ar "٥ غيغا" -name-en "5 GB" \
                       -price 600000 -days 30 -data-gb 5 \
                       -reason "launch pricing"

netlinkctl package list
```

Two things that have cost money here before:

- **`-price` is in minor units with no decimal point.** `150000` is
  150,000 rials.
- **`-data-gb 1` is 1,000,000,000 bytes**, not 2³⁰. The two differ by 7.4%.

---

# Act 4 — Salem joins

Two roads. They end in the same place, and you will use both.

## Road A — he finds you on the website

This is the one that scales, and the one to test properly.

**Salem does this himself,** on his phone:

1. opens `https://netlinks.dev`
2. presses **انضم إلى نت لينك**
3. fills in three short steps and sends it

He is told we will call him. **Nothing has been created.** No operator, no
login, no access to anything — just a row in a queue. That is deliberate: if
filling in a web form granted access to money, filling in a web form would be
the attack.

**Ahmed picks it up:**

1. `https://admin.netlinks.dev` → **طلبات الانضمام**
2. the list is **oldest first**, and days-waiting turns amber past a week
3. he rings Salem, then presses **اتصلتُ به** so nobody rings him twice

**Mohammed decides.** Press **قبول** and read the dialog — it does more than
the word suggests:

| Field | What to put |
|---|---|
| الاسم القانوني | the **corrected** name. Salem typed it; this goes on every invoice we ever pay him |
| سعر الجيجا | `150.00`, or leave empty if not agreed yet |
| اسم جهة الاتصال / رقم الجوال | Salem's real name and number. **The number becomes his username** |
| كلمة المرور الأولى | you invent it. **Write it down** — never shown again, never sent anywhere |
| السبب | why. Goes in the audit log |

One press creates three things in one transaction: the **operator**, the
**agreed price**, and **one login** that can read this operator's statements
and nothing else.

## Road B — you already know him

No form. Straight in:

```bash
OP=$(netlinkctl operator add -name "شبكة شبوة للإنترنت" \
                             -rate-minor-per-gb 15000 \
                             -reason "signed today")
echo $OP
```

`15000` is **150.00 YER per GB** — what we pay Salem for each gigabyte our
customers use at his routers. Leave the flag out and he has no rate, which is
normal when the paperwork comes before the price. He cannot be invoiced until
one exists, and every screen says so in words rather than showing zero.

Then give him a login:

```
Dashboard → المشغّلون → Salem → حساب الدخول → إنشاء حساب دخول
```

**Before moving on:** `netlinkctl operator list` shows Salem, with his rate.

---

# Act 5 — His shop

Ahmed's job now.

```bash
SITE=$(netlinkctl site add -operator $OP -name "الشارع العام" -city "عتق" \
                           -reason "first branch")
echo $SITE
```

One site per shop, cafe or building. Add the second branch now if he has one.

---

# Act 6 — His router

The only part that touches hardware, and the part where a mistake costs real
money.

**Salem needs two things ready before you start:**

1. **RouterOS 7 or later.** Version 6 has no WireGuard and is refused.
2. **A hotspot that already exists** — `/ip hotspot setup` on his router.
   NetLink configures a hotspot; it does not create one.

```bash
ROUTER=$(netlinkctl router add -site $SITE -name "الكاونتر" \
                               -nas nl-shabwah-01 -version 7.14.3 \
                               -board "hAP ac2" -out router.rsc)
echo $ROUTER
```

> **`-nas` is the one to get right.** A session is credited to an operator by
> the router's NAS-Identifier. Wrong here and **the money goes to the wrong
> person.** It cannot be repointed later — the server refuses, because that is
> either a mistake or an attempt to redirect somebody's income.

> If his hotspot profile is not the default `hsprof1`, add
> `-hotspot-profile <name>`. Get it wrong and the tunnel comes up, the router
> looks enrolled, and the hotspot never uses RADIUS at all.

### Sending him the script

`router.rsc` contains the **RADIUS shared secret and the tunnel preshared key
in the clear**.

**Do not put it in a WhatsApp group. Do not leave it on a shared machine.**
Send it to Salem directly, and delete your copy once it is applied.

He pastes it into Winbox → New Terminal. Watch for:

```
NetLink: configuration revision 1 applied
```

### His key, then live

On his router:

```
/interface/wireguard print
```

He sends you the `public-key`. Then:

```bash
netlinkctl router confirm -id $ROUTER -key "<PUBLIC-KEY>"
```

A timer on the server rewrites the server side **within a minute**. You run
nothing. Wait, then:

```bash
netlinkctl router golive -id $ROUTER
```

### Prove it, because `golive` does not

`golive` today only checks that a key was recorded. It does **not** check the
tunnel, RADIUS, or the walled garden. So check by hand:

```bash
ssh -i ~/.ssh/hetzner mohammedmogeab@100.111.51.51 'sudo wg show wg-netlink'
```

**Look for a `latest handshake` against the new peer, and non-zero transfer.**
That one line proves the endpoint, both keys, the firewall and the MTU at once.

No handshake means stop here. Nothing after this works without it.

---

# Act 7 — Salem signs in

Give him the password from Act 4, by voice.

He opens `https://netlinks.dev/operator/login`.

**What he should see, and what is correct about it:**

| Screen | What is there on day one |
|---|---|
| نظرة عامة | four numbers, all zero. He has earned nothing yet |
| كشوف الحساب | **empty**, with a paragraph saying statements come after a month ends |
| الاستهلاك | flat charts |
| أجهزتي | his router, **يعمل**, last contact a few minutes ago |
| الحساب | his name, his agreed price and the date it applies from, his shops |

An empty dashboard is the **correct** result here. The screens say so in
sentences rather than looking broken.

**The one thing to check carefully:** أجهزتي should show his router as working.
If it says anything else, Act 6 did not finish.

> **There is no "forgot my password" link.** It needs SMS, which is not
> switched on yet. If he loses it, an admin resets it from the dashboard:
> **المشغّلون → Salem → حساب الدخول → إعادة ضبط كلمة المرور**. The old
> password stops working immediately; tell him the new one by voice.

---

# Act 8 — Fatima buys a code and uses it

Now the customer side. `TEST-GUIDE.md` phases 2 and 3 cover this in full; what
matters here is what it does to Salem.

Fatima buys a 1 GB code and connects to the Wi-Fi at Salem's shop. She enters
the code. She is online.

### What to watch, and when

| | When | Where |
|---|---|---|
| her balance drops | within a minute | customer side |
| Salem's **متصلون الآن** shows 1 | within a minute | his portal |
| his **الاستهلاك** chart moves | **up to 15 minutes** | his portal |

**"Her balance dropped but his chart is flat" is normal for up to 15 minutes.**
The balance moves on every accounting packet, about once a minute, because it
decides whether she may keep browsing. The rows behind the charts are written
every fifteen minutes — one row per packet would be 1,440 rows per customer per
day.

After 20 minutes with no movement, that is a bug. Write it down.

---

# Act 9 — The point of the whole product

Fatima walks to a **different operator's** shop and connects there with the
**same code**.

She should get online, and her remaining balance should carry over.

This is roaming, and it is the reason NetLink exists. Until this works with two
real routers in two real shops, nothing else is proven.

Check both sides afterwards:

- Fatima's balance went down once, not twice
- the second operator's usage went up, not Salem's

**One code must never be live in two shops at once.** If she is still connected
at Salem's shop, the system ends that session when she logs in at the second.
That is the lease, and it is checked every minute.

---

# Act 10 — The month ends

The first of the month. Wait until the **second or third** — late accounting
packets are still arriving for the month that just closed.

### Look before you issue

```bash
netlinkctl statement preview -operator $OP
netlinkctl statement preview -operator $OP -period 2026-09 -lines
```

A preview is computed fresh and **stored nowhere**. Run it as often as you
like.

**If it refuses** with *"there is N bytes of usage on <date> but no agreed rate
for that day"* — that is correct behaviour, not a failure. Set a rate covering
that date and run it again. It would rather refuse than invoice at zero.

### Issue it

```bash
netlinkctl statement issue -operator $OP -period 2026-09 \
                           -reason "September, agreed on the call"
```

**This is the moment a number becomes something the company owes.** It is
frozen from here. There is no undo, and a month can only be issued once —
because two statements for one month means paying twice, and the second looks
just as official as the first.

### Salem reads it

He signs in and opens it. Three blocks, in this order and for a reason:

1. **the amount**, with the rate it came from
2. **قبل أن تقارن بعدّاد جهازك** — why his own router says a bigger number
3. **the breakdown**, grouped by shop, one row per day

Block 2 is the one that matters. His router counts its own interface; we count
what sessions reported. **They can never match**, and without that panel every
operator disputes every month.

He can print it. It comes out black on white, with no sidebar and no buttons.

### He agrees, or he does not

| He presses | What happens |
|---|---|
| **الرقم صحيح** | his agreement is recorded with a date. The status stays صادر |
| **رقمي مختلف** | he enters his own figures and a sentence. The status becomes محل اعتراض |

**In both cases the amount does not change.** His figure is recorded *beside*
ours, not instead of it. An invoice that changes when somebody complains is not
a record of anything.

"He agreed" and "he has not looked yet" are different facts and the system
never confuses them.

### You pay him, then say so

```bash
netlinkctl statement list -operator $OP
netlinkctl statement status -id <STATEMENT> -status paid -reason "transfer 4471"
```

Marking it paid records **when**.

---

# Act 11 — The test you must not skip

Before you trust any of this with real money, prove one operator cannot see
another's.

1. Create a **second** operator with his own login (Act 4, Road B)
2. Sign in as **Salem**. Open one of his statements. **Copy the URL**
3. Sign out. Sign in as the **second operator**
4. **Paste Salem's statement URL into the address bar**

| What you see | Verdict |
|---|---|
| "لم نعثر على هذه الصفحة" | **correct** |
| "you do not have permission" | **report it** — that confirms the statement exists |
| Salem's statement | **stop everything and call us** |

And one more, from any machine:

```bash
curl -s -o /dev/null -w '%{http_code}\n' https://netlinks.dev/v1/admin/routers
```

**Must be `404`.** That route hands back a router's configuration with the
RADIUS secret in it. It is deliberately unreachable through the name the whole
country can type.

---

# Act 12 — Every day after

```bash
netlinkctl router list                 # everything, and where it got to
netlinkctl audit tail -limit 20        # who did what
netlinkctl audit verify                # the log has not been tampered with
```

And once a month, before you issue anything:

```bash
netlinkctl statement preview -operator <each one>
```

---

## Where it can go wrong, and what it means

| What you see | What it is |
|---|---|
| No `latest handshake` in `wg show` | the tunnel is not up. Nothing works. Check the endpoint and the firewall before anything else |
| Router shows **يعمل** but served nothing for a day | connected but not working — the failure a green dot would hide. Check his hotspot profile |
| Statement refuses: "no agreed rate for that day" | correct. Set a rate covering those days |
| Statement refuses: "that month has already been invoiced" | correct. Open the one that exists |
| "This account cannot do that" | you are staff on an admin action |
| Operator's dashboard is empty | correct for a new operator. The screens say why |
| Join form says "تعذّر الإرسال" | the API is not deployed. The form itself is fine |
| `مستهلك ولم يُحسب` is not `0.00 GB` | **not normal.** Usage was served for codes we could not match. Tell us — it is our side, not his |

---

## Things that are deliberately not finished

Say these out loud to anyone testing, so they do not report them as bugs.

| | Why |
|---|---|
| Statements are issued by a person, not automatically | money leaving the company should not be a timer. There is no job for it yet |
| No self-service password reset | needs SMS, not switched on |
| An operator cannot edit his own name or phone | those go through your team, and are recorded |
| `golive` only checks a key exists | it does not test the tunnel, RADIUS or the walled garden. You do, by hand, in Act 6 |
| The portal shows `1234`, not `١٢٣٤` | he is comparing these figures with what his MikroTik shows, and it shows `1234` |

---

## Write it down

One line per act. The failures are worth more than the passes, so write those
in full: what you did, what you expected, what happened.

| Act | Pass / Fail | Who | Notes |
|---|---|---|---|
| 1 — first admin | | | |
| 2 — staff, and staff refused an admin action | | | |
| 3 — packages | | | |
| 4 — Salem joins (road A and road B) | | | |
| 5 — his shop | | | |
| 6 — his router, **and the handshake** | | | |
| 7 — he signs in | | | |
| 8 — Fatima buys and uses a code | | | |
| 9 — **roaming: the same code at a second shop** | | | |
| 10 — statement, dispute, paid | | | |
| 11 — **one operator cannot see another's** | | | |

Also report, even if it "worked":

- anything that took more than a few seconds on a phone
- English text in the Arabic interface, or the reverse
- any number that looked wrong, even if you are not sure
- **any screen where you did not know what to do next** — Salem will have
  nobody sitting next to him
