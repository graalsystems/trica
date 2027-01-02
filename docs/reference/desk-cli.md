# `trica desk`

Checks of the [desk definitions](desk-definitions.md), made where they are changed. No
command reads a database or contacts a server. `DIR` is the definitions directory (or one
file holding everything).

All three first run the validator: a definition it refuses prints one `refused:` line per
problem and exits with status 1.

## check

```
trica desk check DIR
```

```
ok: catalogs.yaml, groups.yaml, types.yaml
revision: 1
types: 4
groups: 6
catalogs: 3
providers: 1
```

## plan

Who would approve a request, and what would follow.

```
trica desk plan DIR --type KEY --requester EMAIL [--filer EMAIL] [--answer FIELD=VALUE]...
```

`--filer` is given when somebody files for another person. An answer is a key of a choice
(keys separated by commas for a multiple choice), a whole number (cents for an amount),
`true` or `false`, a date (`YYYY-MM-DD`) or a text. Required fields that the amount or a
condition reads must be answered.

```
$ trica desk plan docs/examples/desk --type standard-hardware \
    --requester buyer.one@example.com \
    --answer item=laptop-a --answer reason=change --answer entity=fr
type: standard-hardware (request)
amount: 1400.00 EUR
approvals:
  stage 1, purchasing: buyer.two@example.com
tasks:
  record-purchase: office-admin
  provider-order: office-admin, sent to it-provider (on_click)
  confirm-delivery: office-admin
```

A line shows the group that holds it, `fallback <group>` when nobody of its own group may
decide, and the people who may. The requester and the filer are never among them. A person
decides one line of a ticket at most, which the lists do not show.

## lock

```
trica desk lock DIR          # write DIR/desk.lock
trica desk lock --check DIR  # fail unless desk.lock records exactly these definitions
```

`desk.lock` holds the revision and a fingerprint of every group, provider, catalog and
type. Comments and the order of keys do not change a fingerprint. Writing is refused when
something changed and the revision did not rise, or when the revision went back.

Commit the lock with the definitions and run `trica desk lock --check` in the repository's
checks: a change then has to raise `revision` and rewrite the lock.

## paths

```
trica desk paths --json
```

Prints what the [portal listener](security.md#the-portal-listener) serves, as `exact`,
`prefix`, `template` (paths with `{name}` segments, the read-only inventory of ADR 0085; a
proxy that does not know the key publishes none of them) and `deny_prefix`. It reads no definition and no configuration: the list is part of
the program. A deployment compares the routes of its public name with it.
