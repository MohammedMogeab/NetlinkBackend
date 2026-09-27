# When something is refused

A refusal is not a fault. Here is what the common messages mean and what to do.

---

## Signing in and permissions

| Message | What it means | What to do |
|---|---|---|
| "This is the team dashboard. That account is not a team account" | Your account is a customer, not staff | Ask an admin to promote it |
| Refused after signing in fine | The action needs the **admin** role | Ask an admin to do it |
| Suddenly signed out | The session ended | Sign in again |

A session lasts 15 minutes and renews itself while you are working. Closing the tab ends it.

---

## Data

| Message | What it means |
|---|---|
| "We cannot find that operator / site / package / account" | Wrong id, or the item is gone |
| "The phone number must start with + and a country code" | Write the full `+967…` |
| "Revenue share is not between 0 and 10000" | The value is basis points: 15% is `1500` |
| "An account with that phone number already exists" | The number is taken |
| "That request does not change anything" | You sent an empty edit |
| "That account is staff, not a customer or supplier" | Team accounts are not changed from the roles screen |

The messages here are sentences written for a person, not codes. If you see **"something went wrong"** with no detail, that is a problem on our side rather than yours — report it.

---

## Retrying safely

Connections in Yemen drop constantly, and the browser retries on its own.

Every change carries an **idempotency key**. Sending the same request again does not create a second operator or issue a second card — you get the first answer back.

| Case | What it means |
|---|---|
| "That request is still being processed" | Your first attempt has not finished. Wait a few seconds and retry |
| "That key was used for a different request" | A bug on our side. Report it |

The practical rule: **if you are not sure whether it worked, retry.** Retrying is safe by design; guessing is not.

---

## When the dashboard will not load at all

1. Try <https://admin.netlinks.dev/v1/meta/health> — if it answers `ok`, the service is fine and the problem is your browser or your session.
2. If it does not answer, the service itself is down. Tell whoever runs the server.
