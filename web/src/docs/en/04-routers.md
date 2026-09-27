# Sites and routers

This is most of what you will do. The order is fixed and cannot be shortened:

**Operator → site → router → script → key → live**

---

## 1. The operator — the business that owns it

Admin only, because the **revenue share** is set here.

The share is in basis points: `1500` means 15%. Always a whole number, never a decimal — a share stored as `0.15` becomes `0.1499999` on some machine, and then a payout does not reconcile.

![Adding an operator](/docs/operator-new.webp "Legal name and revenue share")

---

## 2. The site — one shop or building

One site per physical place. The name and city appear in a lot of lists later, so write them the way people say them, not the way the trade licence does.

---

## 3. The router

What you enter:

| Field | Note |
|---|---|
| **Site** | Where it will be installed |
| **Name** | For humans: "the counter", "second floor" |
| **NAS identifier** | Unique across the whole network, e.g. `nl-sanaa-01` |
| **Version** | RouterOS 7 only. Version 6 is refused |

After saving you are shown a **RouterOS script** — and this is the sensitive part.

> ⚠ **The script contains the RADIUS shared secret and the WireGuard key in the clear.**
>
> Send it to the operator privately. Not in a group, not left in a file on the desktop. It is never written to our logs and not stored after it is shown.

> **There is deliberately no screenshot of this screen.**
> The script contains the RADIUS shared secret and the WireGuard key in the
> clear, and a screenshot would put both in the repository for ever. The
> screen itself carries the warning above the script.

---

## 4. The operator pastes it

The shop owner opens Winbox or the terminal and pastes the whole script.

Before that, **the router must already have a hotspot** (`/ip hotspot setup`). NetLink configures a hotspot; it does not create one.

> ⚠ The script **modifies the existing hotspot profile** to use RADIUS. A router serving customers today with local users will switch over. Removing the NetLink items does not undo it.
>
> Use a spare router or a CHR to try it, never a working one.

---

## 5. The key, then live

After pasting, the router produces a **public key**. The operator sends it to you and you enter it under **confirm**.

Then **go live** — with the same caveat:

> Go-live checks only that a key was recorded. Not the tunnel, not RADIUS, not the walled garden.

---

## 6. The real check

The only way to be sure: go there, or ask the operator, and have somebody sign in with a real code and open a page.

If it does not work, the three usual causes:

1. The script was pasted partially — the copy was cut off.
2. The router has no internet of its own.
3. There was no hotspot configured before the script ran.
