# Native recovery acceptance

Run on a disposable Linux test environment with Go, Python 3, a C compiler, Valkey 8.0.11 and PostgreSQL 17 binaries. The suite creates temporary databases and loopback listeners; it does not require Docker or use an existing service.

As an unprivileged user, point the runner at the binaries and PostgreSQL share directory:

```sh
export VALKEY_TEST_BIN=/path/to/valkey/bin
export POSTGRES_TEST_BIN=/path/to/postgresql/bin
export POSTGRES_TEST_SHARE=/path/to/postgresql/share
tests/recovery/run_native_acceptance.sh
```

For unpacked PostgreSQL distributions, `POSTGRES_TEST_LD_LIBRARY_PATH` can specify the matching shared libraries. `POSTGRES_TEST_NSS_WRAPPER` is available for isolated environments without a passwd entry for the current UID. `NATIVE_TEST_CC` selects the C compiler.

The runner builds the current Control Plane, injects ENOSPC for fixture AOF writes and exercises disk-pressure waiting, normal shutdown/restart, corruption quarantine, interrupted recovery and task reconciliation with PostgreSQL. Disk-pressure tests use controlled fixtures rather than filling the host filesystem.

The optional root-level Compose overlay is not required for these tests. It is for a dedicated rebuildable broker and a single fused server started with `all --recover-valkey` only; see the troubleshooting guide for constraints. The native server suite does not validate container builds.

## Edge protocol integration

Run the optional Go integration test with a locally runnable Edge executable:

```sh
OPENFLARE_TEST_EDGE_BIN=/absolute/path/to/openflare-edge \
  go test ./tests/integration -run '^TestNativeEdgeRecovery$' -v -count=1
```

The test uses production HTTP/WSS handlers, a migrated disposable SQLite
database, a fixture CA, and a real Edge process. It verifies enrollment,
origin proxying, transport loss, offline HTTP recovery, memory-only TLS
key hydration, and node identity preservation. It complements the native
Control Plane/Valkey/PostgreSQL suite; it is not a full deployment or a
substitute for the upstream Rust runtime suite.

For the Linux Edge snapshot disk-pressure regression, run a locally built,
dynamically linked Edge with the C compiler and curl available:

```sh
python3 components/edge/tests/snapshot_disk_pressure.py /absolute/path/to/openflare-edge
```

The fixture injects ENOSPC during temporary snapshot file fsync and verifies
that the previous HTTPS route still works, then that the same valid target
revision activates after the fault is removed. It then cold-starts offline
and verifies that the HTTP route remains available while readiness cannot
be persisted, followed by readiness and HTTPS recovery. It does not fill
the disk or exercise a real systemd startup deadline.

## Full-stack startup and convergence

Set `OPENFLARE_TEST_EDGE_BIN` to an absolute path to a native Rust Edge
executable and run `tests/recovery/run_native_acceptance.sh`. With this
opt-in, the suite also starts two real Edge processes against the actual
Control Plane and PostgreSQL/Valkey fixtures. It covers both dependency
startup orders, a live database outage, a Control Plane crash, offline
Edge restarts from saved snapshots, and eventual convergence after missed
publication notifications. Routes are created and updated through the actual
API; the isolated admin and domain are seeded in the fixture database.

The full-stack test checks HTTP data-plane responses and stable node
identities. The separate TLS/WSS integration test covers the memory-only
key contract. These tests are not a physical replica/failover or continuous
production availability test.
