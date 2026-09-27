# What this does not do yet

This page is written on purpose. Knowing the limits saves hours of hunting for a fault that is not there.

---

## Routers

- **Go-live checks the key only.** No tunnel check, no RADIUS check, no walled garden check.
- **Nothing reads the router.** No drift detection, no re-apply. Changing the configuration means enrolling again and a new script.
- **No self-service.** Somebody on the team sends the script every time.
- **No way to stop one router**, or to turn off a suspended operator's routers. That needs database access.

---

## Deleting

**Nothing can be deleted.** No removing an operator, a site or a router.

That is deliberate for anything a sold card points at. But it does mean a mistyped site stays in the list for ever. Type names carefully.

Retiring a package and suspending an operator are as far as it goes.

---

## Money

- **No payment provider.** Settling an order today is a temporary manual step done by staff.
- **No operator reports.** The data is all there and nothing reads it. This is the biggest gap in the dashboard, and it is why this is a team dashboard rather than an operator one.
- **No supplier wallets or stock.** The supplier role unlocks wholesale prices and nothing else.

---

## Monitoring

- **The alerts are written and do not work yet.** There is nothing on the server collecting the numbers and nothing shipping them. The alert rules sit in the repository waiting to be connected.
- **Nobody is paged at night.** There is no on-call rotation.

---

## The audit log

- **No filtering by date** in the dashboard.
- Chain verification now runs automatically every 24 hours, and you can still run it by hand.

---

## The big one

**Roaming across two routers on one code has never been tested on real hardware.**

That is the whole product idea: one code, any hotspot, one balance. Everything above is infrastructure for that sentence, and the sentence has not been proven yet.
