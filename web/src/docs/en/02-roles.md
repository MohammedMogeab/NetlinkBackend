# Roles

There are only two roles on the team.

| Role | What it can do |
|---|---|
| **staff** | Sites, routers, settling orders, and reading everything except the audit log |
| **admin** | All of that, plus operators, packages, logins, and the audit log |

---

## The line is money, not seniority

This is not a seniority ladder. There is a reason for each item:

- **An operator's revenue share** decides who gets paid how much.
- **Creating a login** decides who can do any of this at all.
- **The audit log** is the record of everything anybody did — including your own mistakes.

Enrolling a router, by contrast, is field work that happens every week. So it is staff.

In practice: give most of the team **staff**, and two or three people **admin**.

---

## What you see and do not see

The sidebar hides what would be refused anyway. As staff you will not see the operators, packages or audit links.

Hiding is **a courtesy, not a permission**. The server decides on every request, not the browser. If you typed the address by hand you would get the page and a clear refusal from the server. That is the honest outcome: the dashboard did not decide, the server did.

![The sidebar as an admin sees it](/docs/sidebar-admin.webp "An admin sees everything")

---

## Two roles that are not the team

| Role | What it is |
|---|---|
| **customer** | Everybody who registers in the app |
| **supplier** | A reseller. Sees **wholesale prices** on every package |

**A supplier sees what we pay, so it sees our margin.** Nothing else is unlocked by it today — wallets and stock are not built — but that alone is commercially sensitive, which is why the role is **granted and not requested**.

Registering in the app always creates a **customer**. To make somebody a supplier, promote the account they already have:

```
netlinkctl user role -id 8f3c… -role supplier \
  -reason "signed the reseller agreement on 2026-09-26"
```

Admin only, and recorded in the audit log with the role it replaced. To take it back, the same command with `-role customer`.

> If the app has a "register as a reseller" screen, it now produces an ordinary customer. That is intended: they sign up, you check who they are, then you promote them.
