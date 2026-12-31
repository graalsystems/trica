# Contributing to trica

## In five minutes

```bash
git clone https://github.com/graalsystems/trica && cd trica
make tools     # the pinned golangci-lint
make db        # PostgreSQL for the integration tests; export the URL it prints
make ci        # what blocks a PR
```

Read [`AGENTS.md`](../AGENTS.md): it is the short list of rules, for humans and agents alike.

### The restore proof on Spilo

`TestManagedRestore` imitates an operator-created database on the test server. `TestSpiloRestore`
runs the same proof on the real image of the Zalando operator and is **skipped** unless
`TRICA_TEST_SPILO_URL` points at one (CI sets it, with `TRICA_REQUIRE_SPILO=1`). The tests need the
PostgreSQL 18 client tools (`pg_dump`, `pg_restore`) in the `PATH`.

```bash
docker run -d --name trica-spilo -p 127.0.0.1:55433:5432 -e SCOPE=test \
  -e PGPASSWORD_SUPERUSER=local-only -e ALLOW_NOSSL=true ghcr.io/zalando/spilo-18:4.1-p2
# wait for "initialized a new cluster" in `docker logs trica-spilo`
export TRICA_TEST_SPILO_URL='postgres://postgres:local-only@127.0.0.1:55433/postgres?sslmode=disable'
go test ./internal/backup/ -run Spilo -v
```

### Test database without Docker

`make db` needs a Docker daemon. Without one, any PostgreSQL 18 with the `pg_trgm` and
`btree_gist` extensions works (both ship in the contrib package of every distribution; the
first migration creates them, so the role must be allowed to). With a system PostgreSQL:

```bash
sudo apt-get install postgresql-18 postgresql-contrib   # or your distribution's equivalent
sudo -u postgres psql -c "CREATE ROLE trica LOGIN SUPERUSER PASSWORD 'trica'"
sudo -u postgres createdb -O trica trica
export TRICA_TEST_DATABASE_URL='postgres://trica:trica@127.0.0.1:5432/trica?sslmode=disable'
export TRICA_REQUIRE_DB=1   # fail instead of skipping if the database is unreachable
```

`SUPERUSER` is the short path on a throwaway server. `internal/testdb` creates and drops one
database per test from the URL's connection, so the role needs at least `CREATEDB`, and the two
extensions must be creatable in each new database (superuser, or installed in `template1`). Do
not point the tests at a server that holds anything you care about.

`TestSearchLatency` checks the lot 1 criterion (a search under 200 ms on 2,000 servers). On a
loaded machine, `export TRICA_LATENCY_SCALE=2` doubles its budget; the test refuses the variable
when `CI` is set, so CI always holds the 200 ms itself.

## Repository layout

| Path | What |
|---|---|
| `pkg/sdk` | The public collector contract: batches of observations |
| `internal/schema` | The type registry (`builtin.yaml`) |
| `internal/store` | PostgreSQL access and migrations |
| `internal/reconcile` | The only writer: identity, priorities, history, proposals, discrepancies, absence |
| `docs/adr` | Structural decisions |
| `docs/plan` | Roadmap and status |

## Writing a collector

A collector implements `sdk.Collector` and emits `sdk.Batch` values. It never writes to the
device. It ships with a `Fake*` that serves recorded responses from its package's `testdata/`
directory, anonymised before commit (serial numbers, MAC addresses, names, addresses, anything
secret). `testdata/README.md` says, per file, whether it was recorded or synthesised, from which
version, and what was anonymised. Addresses come from the documentation ranges (192.0.2.0/24,
198.51.100.0/24, 203.0.113.0/24, 2001:db8::/32) and MAC addresses are locally administered
(`02:…`).

## Signing off: the DCO

Every commit carries a `Signed-off-by` line matching its author:

```bash
git commit -s -m "fix(reconcile): …"
git config format.signOff true          # once, for this repository
```

It certifies the [Developer Certificate of Origin](../DCO) 1.1: you wrote the change, or you have
the right to submit it under Apache-2.0. **CI refuses a PR whose commits are unsigned.**

The commits of the platform's agents carry no such line: a program cannot certify where a change
comes from. The person who approves their pull request certifies it. `scripts/check-sign-off.sh`
lets them through only in a pull request the platform's GitHub App opened, and only when the App
is both the author and the committer.

## Using the name

See [TRADEMARK.md](TRADEMARK.md).
