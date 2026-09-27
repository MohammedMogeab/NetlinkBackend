# The audit log

Admin only.

Every change the team makes is written here: who, what, when and why. And it is written **in the same transaction** as the change — so either both happen or neither does. There is no change without a record, and no record of a change that did not happen.

![The audit log](/docs/audit.webp "Newest first")

---

## What is recorded

| Action | When |
|---|---|
| `operator.created` / `operator.updated` | Adding or editing an operator |
| `site.created` | Adding a site |
| `router.enrolled` / `router.confirmed` / `router.went_live` | The three router stages |
| `package.created` / `package.retired` | Packages |
| `staff.created` | A new team login |
| `user.role_changed` | Promoting a customer to supplier, or back |
| `order.settled` | An order that produced a card |
| `config.synced` | Configuration applied on the server |

---

## Before and after

Edits keep both values. "The share changed to 20%" means nothing without the number it replaced — that is the difference between a log and an audit log.

---

## The reason

Most commands take `-reason "why"`, and the text appears here.

Write it. In six months, **"the operator asked for the router to be moved"** is worth far more than knowing only that it was moved.

For a role change the **reason is required**, because there the reason is the whole value of the record.

---

## Verifying the chain

Every row carries a fingerprint of the row before it. Editing or deleting a row breaks the chain and shows.

```
netlinkctl audit verify
```

The answer is either "intact" or the first row that does not follow the one before it.

> **When does this matter?** When you need to prove to somebody else — an operator, an accountant — that the record was not altered. Without the chain, the log is just a table that anyone with the database could change.

As of today a worker verifies the chain automatically every 24 hours, as well as whenever you run it by hand.

---

## What it does not do

- **No filtering by date** in the dashboard. `-limit` is the only way back.
- It records who **changed** something, not who **read** something.
