# Getting started

**NetLink** joins independent Wi-Fi hotspots across Yemen into one network. The idea is a single sentence: a customer buys one code, and it works at any hotspot in the network, on one shared balance.

This dashboard is the team's tool. From here you add operators, sites, routers and packages, and read the record of everything that happened.

---

## Two ways in

**A browser** — this dashboard.

**The command line** — `netlinkctl` on your laptop.

They are not two systems. Both call the same service, with the same roles, and both write to the same audit log. It does not matter which one a change came from; the log shows both.

Use the **dashboard** for things that are easier to read than to type: the morning list of stuck routers, an operator's details, the audit log.

Use **`netlinkctl`** when you are doing the same thing twenty times, or scripting it.

![The overview page](/docs/overview.webp "The first thing you see after signing in")

---

## Where accounts come from

You cannot create an account for yourself. An admin creates it and hands you the password directly.

If you do not have one yet, ask an admin. They run:

```
netlinkctl staff add -phone +967… -name "Your name" -password "…" -role staff
```

Then they tell you the password in person. It is not sent in a message and not written in a file.

---

## Signing in the first time

1. Open <https://admin.netlinks.dev>
2. Enter your phone number as `+967…` and your password
3. You land on the overview page

If you see **"This is the team dashboard. That account is not a team account"**, your account exists but it is a customer account, not a team one. Ask an admin to promote it.

![The sign-in screen](/docs/login.webp "Phone number and password")

---

## Language

At the bottom of the sidebar is a button that switches between Arabic and English. Arabic is the default, and numbers stay Latin (1234) in both — router identifiers and phone numbers get read aloud and copied.

---

## Before you go further

Read the **Roles** page. What you can do depends on your role, and the line is drawn by money rather than seniority.
