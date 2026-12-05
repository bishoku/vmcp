# Phase 2 journal comparison

The reference is commit `7aa5564` after the fresh-install change. The candidate
uses the second development baseline in the same v3 SQL file. The
[workload definitions](README.md) apply to both. Only the physical table list
for storage and ANALYZE changed. Evidence checks still read the context projection.

## Method

Use one isolated PostgreSQL 17.11 cluster with fsync enabled, two CPUs, 2 GiB
and max_connections set to 200. Both gateway builds ran on Darwin arm64.
Alternate reference and candidate three times on that cluster. Each run uses
three seconds per profile, with a fresh database for each profile. Then run
one 20-second fixed profile per build. From each revision's core directory
with VMCP_TEST_DATABASE_URL pointing at the disposable cluster, run

```sh
VMCP_AUDIT_BENCH_SECONDS=3 go test -tags auditbench -count=1 -v -run '^TestAuditBaseline$' ./internal/e2e
VMCP_AUDIT_BENCH_SECONDS=20 go test -tags auditbench -count=1 -v -run '^TestAuditBaseline$/^fixed$' ./internal/e2e
```

The tables report medians across runs with observed minimum and maximum
when they differ at the displayed precision. SQL, client socket writes,
aggregate pool acquisition time, cluster WAL and allocated table plus index
growth are divided by successful calls. Percentiles are per-run values.
Short runs include noise from checkpoints, scheduling and page allocation.
The injected delay is per socket write. No real remote database, failover,
multi-node load or production traffic was used.

## Results

All 62 profile runs completed without errors, drops or evidence mismatches.
Both 20-second runs completed 24,000 calls. At that load p95 fell from
26.90 to 8.75 ms and p99 from 40.70 to 14.23 ms. WAL fell about 8%.
Pool acquisition time rose from 2.13 to 9.47 microseconds per call in that
single comparison. Track pool pressure separately as batch sizes change.

Serial capture fell from 31 to 5 statements with sessions and from 30 to 4
without sessions. Each independent durability boundary still commits.
The session lookup remains authoritative. Regression tests enforce these
ceilings for direct REST and separately account for MCP initialization work
and justified late session refreshes.

At 64 continuously busy capture workers, median p95 rose slightly from
37.23 to 38.19 ms. The ranges overlap. Median throughput changed little.
Large payload WAL stayed near 430 KB per call. Before increasing concurrency,
profile server execution, batch wait and commit latency under sustained load.
Measure payload storage separately before changing retention or encryption.

## Latency and throughput

| Profile | Build | Calls/s | p50 ms | p95 ms | p99 ms |
|---|---|---:|---:|---:|---:|
| session | base | 300 (285–305) | 2.98 (2.92–3.09) | 4.88 (4.62–5.19) | 5.73 (5.50–6.11) |
| session | journal | 712 (694–753) | 1.28 (1.20–1.33) | 2.29 (2.28–2.33) | 2.79 (2.72–2.95) |
| session-capture | base | 129 (126–130) | 7.57 (7.56–7.75) | 10.38 (10.00–10.83) | 11.84 (11.78–12.16) |
| session-capture | journal | 407 (396–414) | 2.26 (2.19–2.38) | 3.51 (3.47–3.56) | 4.34 (3.99–4.35) |
| stateless | base | 336 (310–337) | 2.62 (2.59–2.90) | 4.36 (4.21–4.85) | 5.38 (5.28–6.12) |
| stateless | journal | 933 (859–959) | 0.99 (0.97–1.07) | 1.69 (1.66–1.84) | 2.39 (2.38–2.43) |
| stateless-capture | base | 132 (124–136) | 7.34 (7.14–7.58) | 10.29 (9.48–10.87) | 11.19 (10.90–18.77) |
| stateless-capture | journal | 456 (449–493) | 2.10 (1.89–2.12) | 3.12 (3.10–3.13) | 3.64 (3.54–3.83) |
| concurrent | base | 4161 (4127–4340) | 14.61 (14.34–15.07) | 18.38 (18.04–19.29) | 26.41 (24.19–41.27) |
| concurrent | journal | 4963 (4947–5130) | 12.43 (12.21–12.59) | 17.20 (16.54–17.25) | 18.96 (18.28–20.44) |
| concurrent-capture | base | 2009 (1954–2019) | 31.21 (30.78–32.06) | 37.23 (35.79–38.64) | 50.77 (47.04–113.15) |
| concurrent-capture | journal | 2041 (1988–2163) | 30.83 (29.32–32.02) | 38.19 (37.49–41.29) | 46.62 (43.24–48.29) |
| large | base | 165 (156–166) | 47.95 (47.79–50.52) | 61.22 (61.05–65.60) | 66.27 (65.72–78.03) |
| large | journal | 201 (194–201) | 39.57 (38.78–40.18) | 50.92 (50.26–53.06) | 58.86 (55.58–59.72) |
| delayed | base | 31 (29–31) | 32.22 (32.10–34.64) | 36.95 (33.72–37.35) | 38.50 (35.24–39.39) |
| delayed | journal | 95 (94–101) | 10.37 (9.89–10.63) | 11.67 (11.05–12.14) | 12.61 (11.77–13.57) |
| delayed-capture | base | 13 (12–13) | 80.36 (78.41–83.63) | 84.24 (84.08–87.12) | 87.03 (86.95–87.42) |
| delayed-capture | journal | 57 (54–59) | 17.55 (16.88–18.54) | 20.18 (18.71–20.36) | 22.08 (20.27–22.28) |
| fixed | base | 1193 (1192–1193) | 20.23 (19.32–22.70) | 31.07 (28.84–38.66) | 48.78 (37.42–50.41) |
| fixed | journal | 1198 (1198–1199) | 5.62 (5.60–6.16) | 9.22 (8.87–10.13) | 11.63 (11.00–16.70) |
| fixed (20 s) | base | 1199 | 18.94 | 26.90 | 40.70 |
| fixed (20 s) | journal | 1200 | 5.45 | 8.75 | 14.23 |

## Database cost per call

| Profile | Build | SQL | Writes | Pool µs | WAL bytes | Allocated bytes |
|---|---|---:|---:|---:|---:|---:|
| session | base | 13.00 | 11.00 | 0.20 (0.16–0.28) | 3738 (3733–3747) | 2227 (2221–2230) |
| session | journal | 3.00 | 3.00 | 0.29 (0.24–0.33) | 3337 (3329–3378) | 1967 (1955–1977) |
| session-capture | base | 31.00 | 27.00 | 0.35 (0.26–0.62) | 9945 (9940–9971) | 5991 (5981–6074) |
| session-capture | journal | 5.00 | 5.00 | 0.46 (0.42–0.47) | 8955 (8922–8957) | 5332 (5264–5344) |
| stateless | base | 12.00 | 10.00 | 0.13 (0.13–0.25) | 3833 (3742–3846) | 2193 (2180–2198) |
| stateless | journal | 2.00 | 2.00 | 0.21 (0.19–0.24) | 3345 (3337–3346) | 1973 (1960–1974) |
| stateless-capture | base | 30.00 | 26.00 | 0.26 (0.24–0.50) | 9976 (9973–9991) | 6067 (6041–6069) |
| stateless-capture | journal | 4.00 | 4.00 | 0.40 (0.34–0.47) | 9023 (8980–9114) | 5366 (5299–5393) |
| concurrent | base | 1.38 | 1.33 (1.33–1.34) | 60.41 (53.19–64.49) | 3591 (3586–3600) | 2112 (2101–2131) |
| concurrent | journal | 1.06 | 1.11 (1.10–1.11) | 47.77 (35.08–56.92) | 3160 (3160–3163) | 1962 (1955–1964) |
| concurrent-capture | base | 1.88 | 1.68 (1.67–1.68) | 108.48 (103.79–529.49) | 9418 (9400–9419) | 5702 (5668–5713) |
| concurrent-capture | journal | 1.13 | 1.26 (1.24–1.27) | 89.98 (80.08–99.19) | 8522 (8516–8532) | 5343 (5327–5353) |
| large | base | 8.85 (8.83–9.07) | 7.21 (7.14–7.34) | 21.81 (19.81–23.92) | 430400 (430385–430437) | 415679 (415533–415692) |
| large | journal | 2.36 (2.33–2.38) | 2.65 (2.63–2.67) | 18.60 (16.69–21.43) | 429600 (429590–431005) | 415309 (415163–415344) |
| delayed | base | 13.00 | 11.00 | 1.26 (1.20–1.30) | 4737 (3436–4829) | 2026 (2004–2166) |
| delayed | journal | 3.00 | 3.00 | 0.83 (0.67–1.00) | 3234 (3218–3239) | 2226 (2149–2237) |
| delayed-capture | base | 31.00 | 27.00 | 2.62 (2.33–2.73) | 9210 (9204–9219) | 6036 (5881–6372) |
| delayed-capture | journal | 5.00 | 5.00 | 1.46 (1.17–1.57) | 8741 (8728–8819) | 5831 (5799–6031) |
| fixed | base | 3.19 (2.96–3.25) | 2.61 (2.47–2.67) | 1.82 (0.16–2.12) | 9403 (9394–9411) | 5630 (5618–5637) |
| fixed | journal | 2.19 (2.09–2.19) | 2.22 (2.13–2.22) | 0.25 (0.24–0.25) | 8659 (8653–8724) | 5236 (5197–5252) |
| fixed (20 s) | base | 3.32 | 2.67 | 2.13 | 9479 | 5677 |
| fixed (20 s) | journal | 2.21 | 2.23 | 9.47 | 8734 | 5299 |
