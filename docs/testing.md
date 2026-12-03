# Testing

The connector tests run in one of two modes.

## Modes

- **Fake mode (default).** The tests use an in-memory Teleport gRPC server from `pkg/teleportfake`. The real client connects to it over mTLS. No network and no secrets are needed. Use this mode for daily work and in CI.
- **Live mode (opt-in).** The same tests run against a real Teleport cluster. Use this mode to check that the fake behaves like Teleport. CI never sets the variables for this mode.

## Run the fake suite

```
go test -race ./...
```

Tests that need a real cluster skip in fake mode. They cover apps, databases, nodes, access requests, the current user, locks and audit events.

## Run the live suite

Set these variables:

| Variable | Value |
|---|---|
| `BATON_TELEPORT_CONFORMANCE_LIVE` | `1` |
| `BATON_TELEPORT_CONFORMANCE_PROXY` | The cluster address, for example `host:443` |
| `BATON_TELEPORT_CONFORMANCE_IDENTITY_FILE` | Path to an identity file |

If a variable is missing, the tests fail at once with a message that names it.

Run:

```
go test ./pkg/... -count=1 -v 2>&1 | grep -E 'CONFORMANCE|^(---|ok|FAIL)'
```

The run takes about two minutes. The tests wait for cache lag and for audit events.

Rules for the live run:

- Use a non-production trial cluster.
- The identity needs create, read, update, delete and list on `user`, `role` and `lock`.
- The identity needs list and read on `app`, `db`, `node`, `event` and `access_request`.
- The identity needs label access on `app`, `db` and `node`, so those resources are visible. A role that allows all labels works.
- If a right is missing, the probe logs `result=access_denied` with the verb and the resource. It does not fail.
- Every test resource uses the name prefix `baton-conformance-<random>-`. The random part is eight hex characters. Cleanup deletes only names with the current run's prefix.
- Do not give your own setup users or roles names that start with `baton-conformance-<hex>-`. Use a different name for the runner identity, for example `conformance-runner`.
- If a run is killed, its cleanup does not run. Remove its leftover users, roles and locks by hand. Use the exact prefix of that run.
- `CreateAccount` creates a reset-password token. The token may outlive the deleted user. This is unverified.

The tests log each observation as `CONFORMANCE behavior=<name> result=<value>`. They log only counts, field presence and key shapes for resources that the tests did not create.

## Confirmed by a live run

A live run against a Teleport 18 trial cluster confirmed these points. The fake follows them.

| Behavior | Result |
|---|---|
| `UpdateUser` | Replaces the whole user. A trait that the request omits is removed. |
| Error codes | `NotFound` and `AlreadyExists` match the fake. The messages differ. |
| Stale revision | `UpdateUser` with a stale revision fails with `CompareFailed`. |
| Role logins | Stored as sent. `{{internal.logins}}` is not changed. |
| List and get after a write | The cluster serves reads from a cache. A new item can be missing from `ListUsers` and `ListRoles` for about one second. `GetUser` can return old data for up to about one second. The tests wait for the expected state. The fake is immediate. |
| Audit events | An event appears about 45 to 50 seconds after the write. |

## Not confirmed, or not in the fake

- Apps, databases, nodes, access requests, the current user, locks and audit events exist only in live mode. The fake does not implement them.
- The trial cluster had no apps, databases, nodes or access requests. Their real response shapes are unverified.
- Trait-to-login resolution is a client-side approximation in the probe. The client has no server API that returns resolved logins, and the probe did not use one.
- The reset-password token lifetime after a user is deleted is unverified.
