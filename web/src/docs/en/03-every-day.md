# Every morning

Open **Overview**. It is built to answer one question: is there anything that needs a person today?

![The overview](/docs/overview.webp "Four numbers, then the list that needs acting on")

---

## The four numbers

| Number | What it means |
|---|---|
| **Live routers** | A key was recorded and they were marked ready |
| **Enrolling** | Started, not finished |
| **Operators** | How many businesses own routers |
| **Packages** | How many are on sale |

If **Enrolling** is above zero it is shown in the warning colour. That is not an error — it is work that has not finished.

---

## The list to read each morning

Below the numbers is **"waiting for a key"**: routers that were enrolled and whose key has not come back.

The usual reason is one thing: **the shop owner has not pasted the script yet.** Nothing is broken, but nobody will chase it for you.

What to do: open the router from the list, check the script really was sent, then call the owner.

---

## A line printed at the bottom of the page

> "Live" here means a key was recorded. Nothing has checked the tunnel, RADIUS or the walled garden.

That sentence is on the page itself rather than in a distant document, because it is the most important caveat in the system. A router that reads as live in the dashboard may not serve a single customer. The real check is somebody actually getting online.

---

## What this page does not tell you

- Whether the tunnel is up.
- Whether RADIUS is answering.
- Whether the walled garden still allows the payment pages.
- Open sessions or live usage.

This is not a monitoring screen. It shows what the database says.
