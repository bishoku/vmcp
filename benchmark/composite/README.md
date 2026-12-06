# Composite gateway capacity rehearsal

Run from the repository root on a disposable Docker host with Go, Python 3,
kind, kubectl, OpenSSL, the pinned vmcp-tools CLI, TinyGo and wasm-opt on PATH.
Allow several GiB for Docker. Use only packages generated here. The harness
executes the supplied code and creates a temporary cluster with synthetic keys.

```sh
python3 benchmark/composite/build.py /tmp/new-packages
benchmark/composite/run.sh /tmp/new-packages
```

For a wiring check, copy load000.vmcp into an empty directory and run with
CAPACITY_SMOKE=1 against that directory. CAPACITY_MIB overrides the per-pod
linear reservation budget. The two gateway pods share a kind node with
PostgreSQL 17 and the fixture. This exercises pod networking without modelling
a separate database host. Each composite call uses two parallel GETs with
15 ms synthetic latency. Direct REST uses one. Echo uses an MCP fixture.
Requests are anonymous, stateless and use default relax audit settings.

## Local acceptance criteria

Before the full run, require both pods ready with all 500 tools, no restarts,
correct responses and provider counts, complete admission and outcome metadata,
zero audit drops and no pool rejections. Schedule 250 calls/s **total** for 60 s,
then concentrate 80% on one tool for 20 s. Target p95 below 100 ms and p99
below 250 ms at steady load, measured from scheduled arrival. Report a separate
500/s burst for 10 s and require return to steady targets during 10 s at 250/s.
These are rehearsal criteria. Production sizing needs representative payloads,
authentication, cross-host latency, background work and a longer soak.

RSS high water includes startup. Linear bytes and reservations are gauges at
phase boundaries. Neither measures process RSS. WAL includes background work.
Use the separate audit benchmark for SQL counts, queue pressure and payload loss.

Each gateway has two CPUs, a 2500 MiB container limit, a 1500 MiB Go soft
limit, minIdle zero and a default 2048 MiB reservation budget in this harness.
The small fixture explicitly uses an **8 MiB ceiling per instance**. With the
product default of 64 MiB, the same budget holds at most 32 instances instead
of 256. Measure real plugin high water before changing limits. A successful
run here cannot establish capacity at other settings.

Use `CAPACITY_DEFAULT_MEMORY=1 benchmark/composite/run.sh /tmp/new-packages`
to leave the uploaded plugin memory ceiling at the product default. The test
logs the effective ceiling. Use the same packages and pod budget for comparison.

Repeat with `CAPACITY_DB_DELAY_MS=2` to route gateway database traffic through
a test TCP relay. It waits before forwarding each outbound chunk. This can
split or coalesce writes and cannot reproduce a particular network RTT. The
management fixture still connects directly. Statement totals come from
pg_stat_statements after initialization and include background work, audit
and measurement queries. Subtract successive readings for approximate phase
costs. Keep the independent SQL budget tests as the regression gate.
