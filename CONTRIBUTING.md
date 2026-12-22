# Contributing

The full guide lives in the documentation:
**[netlinks.dev/docs/contributing](https://netlinks.dev/docs/contributing)**
(or `docs/content/docs/contributing.mdx` in this repository).

This file is the short version, so nobody has to leave GitHub to start.

## Before you open a pull request

```bash
make check      # vet + race + tests. What CI runs.
```

Integration tests need a database:

```bash
make db-up
make migrate
export TEST_DATABASE_URL='postgres://postgres:devonly@localhost:5432/netlink?sslmode=disable'
make test
```

`make test` runs `go test -p 1 ./...`, one package at a time. That is a
correctness setting, not a speed one: the store and provisioning tests share a
database and each truncates the tables it uses. Bare `go test ./...` produces
deadlocks that look like real bugs and are not.

## Two conventions that are not style

**Money is integers.** Minor units — hundredths of a rial — everywhere inside
the system. Convert at the edge, once. A `float64` in a billing path will be
asked to change however well it is tested.

**A gigabyte is 10⁹ bytes**, not 2³⁰, because that is what the operator
agreements say. The 7.4% between them is real money.

## Where logic belongs

```
internal/domain     rules. No database, no network, no clock.
internal/store      every SQL statement in the system
internal/api        parse, authorise, call, render
cmd/                wiring only
```

## Commit messages

This project's history is part of its documentation. The subject says what
was wrong from the user's point of view, not what the patch does:

> **A card sold with seven days was activated with one**

The body explains how it came to be wrong, because that is the part nobody
can reconstruct later. `git log` is worth reading as a worked example.

## Tests

A test that fails before the fix and passes after, whose failure message says
what it costs. Prove it catches the bug: revert the fix, watch it fail,
restore it. A regression test that was never seen to fail is a guess.

## Security

Do not open a public issue for a vulnerability. See [SECURITY.md](SECURITY.md).

## Licence

By contributing you agree your contribution is licensed under the Apache
License 2.0, as in [LICENSE](LICENSE).
