# Packages

Admin only. A package sets the price, the limits and the speed.

![Packages](/docs/packages.webp "What the customer is offered")

---

## The limit

| What you enter | What it means |
|---|---|
| **Data only** | Ends when the volume runs out |
| **Time only** | Ends when the minutes run out |
| **Both** | Ends at whichever comes first |
| **Neither** | **Unlimited** |

Empty means unlimited, and zero is **not** a limit. Do not put zero to mean "none" — the system reads it as unlimited.

---

## Speed

In megabits per second, applied per session.

Watch out: the default is not "no limit". If you leave it empty the package takes the system default, not the speed of the line.

---

## Validity

In days. It starts at the **first successful login**, not at purchase — an unused voucher loses no days.

---

## Region

Decides where the package is offered. Leave it empty to show it everywhere.

---

## Retiring

**A package cannot be deleted.** It can only be retired.

The reason is direct: cards were sold from it and still work, and the customer paid. Retiring stops new sales and does not touch what was sold.

![Retiring a package](/docs/package-retire.webp "Stops sales, not cards")

> The one case that does stop cards already sold is a serious mistake — a package mispriced, or one that granted unlimited because of a bug. That is a separate action and needs work on the server.
