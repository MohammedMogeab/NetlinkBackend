# Reporting a vulnerability

**Do not open a public issue.**

NetLink carries prepaid balances and controls internet access for real
customers. A vulnerability report in a public issue is a disclosure to
everyone, including whoever would use it first.

Email **security@netlinks.dev** with:

- what you found, and where in the code
- what an attacker could do with it
- how to reproduce it, as precisely as you can

## What to expect

| | |
|---|---|
| Acknowledgement | within 3 working days |
| First assessment | within 10 working days |
| Fix or a dated plan | agreed with you, before any public disclosure |

If you do not hear back within 3 working days, assume the mail did not
arrive and say so publicly **without the details** — "I sent a security
report on <date> and had no reply" — so we notice.

## What is in scope

The code in this repository and in
[`netlink-app`](https://github.com/MohammedMogeab/netlink-app).

Particularly interesting to us:

- anything that lets one customer spend another's balance
- anything that lets a card be used in two places at once
- anything that reveals a card code, a RADIUS secret or a tunnel key
- anything that lets an operator see another operator's figures
- authentication and token-audience handling

## What is out of scope

- the live `netlinks.dev` hosts — please do not test against them
- denial of service by volume
- findings from automated scanners with no demonstrated impact
- social engineering

## We will

Credit you by name in the fix's commit message and release notes, unless you
would rather we did not. We do not run a paid bounty.

## We already know

These are written down rather than hidden, and a report of them is welcome
but not news:

- **CoA / Disconnect has never succeeded in this deployment.** A live session
  cannot currently be cut off from the server; the next login can be refused.
- **`Mikrotik-Total-Limit` carries the unweighted balance.** At an operator
  costing more than the standard rate, a router is told the customer may use
  more real bytes than their balance covers. Bounded by the five-minute
  interim interval, not unbounded.
- **`Accounting-On` is ignored.** A router announcing a restart does not have
  its orphaned sessions closed immediately; the reaper does it on a timer.
