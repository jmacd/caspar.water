# Watershop selfmon: next performance fixes

**December update:** The runner now skips the full-history journal count.
The [initial incremental packing comparison](https://github.com/jmacd/watertown/blob/1c96c995/docs/planning/0109-selfmon-incremental-packing/README.md#watershop-qualification)
kept that benchmark: it took 236 seconds per warm tick (median) and set
the allocation peak in all 20 ticks. The November workload below is a
historical baseline. Start a new whole-tick baseline after retirement.

**Status (2026-11-29, Watershop): all 104 completed ticks succeeded** in the
24 hours ending Nov 30 at 01:38 UTC (Nov 29 at 17:38 Pacific), on native
`pond 0.312.231`. The median tick took **13m42s**, 22% less than the Nov 25
warm median; the 95th percentile was 14m56s. The one-minute timer started the
next tick almost immediately after the previous one finished.

## Live performance

| Median per tick | Nov 25 before runner (9 ticks) | Nov 25 warm (41 ticks) | Nov 29 live (104 ticks) |
|---|---:|---:|---:|
| Wall time | 22m04s | 17m29s | 13m42s |
| CPU time | 27m52s | 22m33s | 15m24s |
| Logical reads (`rchar`) | 36.95 GB | 28.84 GB | 21.19 GB |
| Physical reads / writes | 0.80 / 569 MB | 0.39 / 565 MB | 0.92 / 645 MB |
| Largest logged Pond allocation peak in the tick (not service RSS) | 1,042 MB | 1,053 MB | 1,179 MB |
| Maintenance | 7m34s | 7m04s | 2m09s |
| Pack discovery (part of maintenance) | | 5m19s | 6.4s |
| Twelve measurement ingests | 2m50s | 2m50s | 3m12s |

**Pack discovery is now about 50 times faster on Watershop.** A median pass
surveyed 3,408 series in 45 metadata queries, compared with 3,393 series on
Nov 25. Logical reads fell while physical writes and peak allocation rose.
The 12 feeds added about 10.4 kB per tick in all three windows; other work can
vary. The [service journal](../README.operations.md#selfmon-io-diagnostics)
supplies the tick and maintenance timings and I/O counters.

**November read benchmark.** Before each
tick imports new systemd journal entries, the [runner](../config/scripts/run-selfmon.sh)
runs `SELECT COUNT(*) FROM source` over `jsonlogs:///logs/journal/*.jsonl`
in the pond. It discards the count and records the elapsed time (`read.seconds`)
and success (`read.ok`) in `_self.jsonl`. All 104 reads succeeded; the median
was **3m11s**, about 23% of a typical tick. Journal ingestion is separate and
resumes from its saved cursor. A running total would answer how many entries
are stored, but would no longer measure the cost of querying retained history.

**Next investigation: local commit time for small appends.** Across the 12
feeds, local commits took **1m45s** of the 3m12s median ingest time; opening
the pond took 12s and running the ingest factories took 53s. Profile the local
commit work while preserving one transaction and failure outcome per feed.

## November 25 runner rollout (`pond 0.310.229`)

Milestones 1-4 and the instrumentation for 5-6 were live (jmacd/watertown#229;
runner from jmacd/caspar.water#73). The runner changed at 03:34 UTC. The first
two table columns compare nine completed ticks from 00:00 UTC before deployment
with 41 warm ticks completed by 15:44 UTC, **on the same binary**. They exclude
the first new-runner tick (16m56s, 28.17 GB logical reads) and the still-running
tick. All 42 completed post-deploy ticks succeeded.

The last five warm ticks had a 17m34s median. Across the warm sample, template
sync copied **zero** files (2s median); Azure-access materialization took 12.4s
with **zero** full-history verification warnings. The full-history journal count
is still enabled. Do not attribute the earlier 0.309.228-to-0.310.229 engine
gains to the runner.

**Milestone 5 closed: no session reuse.** All 492 measurement ingests
succeeded. Summed across 12 feeds, pond opens took only 9.6s/tick versus 86.4s
in local commit and 52.4s running factories (medians). Reusing an open pond
while preserving transaction boundaries cannot eliminate the commit work.

**Why milestone 6 targeted discovery.** `pack/discover` was the slowest
maintenance phase in **41/41** ticks:
5m19s median, about 75% of maintenance. A typical pass surveyed 3,393 series;
42 were candidates and 22 were selected. Repacking took 57s and spooling 31s;
the two data-root checks took only about 5s combined.
At the time, the [survey](../watertown/crates/steward/src/pack_maintenance.rs)
loaded version metadata with one Delta query per series. Watertown `e0dbc2be`
batches those reads and orders rows by node and version. As each node finishes,
the survey drops its superseded history and keeps only its live metadata. The
sort uses the pond's spill-capable memory pool. Manifest, pack, and GC checks
still cover **every** series, including those below the repack threshold.

On the local dry-run fixture (194 series, one repack candidate), the point
queries took 2.38s; the streaming version took 0.64s with two metadata queries
(warm medians). The live comparison is in the table above.
`Pack discovery detail` distinguishes
metadata time from manifest/layout time; `max_history_rows` counts the largest
single node history buffered by the fold, not total process memory.

The November goal was less work for the **same tick**, including the full-history benchmark, all measurement feeds, timer, maintenance safeguards, and visible failures.

## Baseline: 2026-11-23, `pond 0.309.228`

The [November 13 investigation](../watertown/docs/selfmon-incremental-work-report.md) recorded roughly an hour and 93 GB of logical reads per tick. Recent successful ticks take about 30 minutes and read about 49 GB. The timer is nominally one minute; a 30-minute tick is not a 30-minute idle interval. Compare elapsed time separately from systemd CPU time, which can exceed elapsed time.

The tick from **15:23:25 to 15:53:55 UTC** took 30m30s, used 37m02s of CPU, and had zero failed steps. Its `rchar` was 48.94 GB; `read_bytes` was only 1.63 MB and `write_bytes` was 532 MB. Most reads were not disk reads.

| Work in that tick | Wall time | What we know |
|---|---:|---|
| Maintenance | 8m07s | 11.72 GB logical reads; 40 candidate series, 25 repacked, 15 already bounded. Recent runs took 6-9 min. No timings yet separate pruning, pack work and Delta compaction. |
| Cursor check, journal listing and benchmark | 6m29s combined | The timed `COUNT(*)` was 3m09s. The remaining 3m20s is **not** a measured listing time. `pond list` collects and sorts the directory before the shell tests for the first `.jsonl`. |
| Azure-access materialization | 5m48s | 6.25 GB logical reads. Repeated `verifying ... lower_us=None` on warm ticks: the engine cannot prove the time bounds of old journal versions. |
| 12 measurement ingests | 4m45s | 6.78 GB logical reads. A 267-byte append finished ingestion about 4s after start, but the command took 21s and peaked at about 1.2 GB. This is ingestion into selfmon, not the cost of probing the 12 files' sources. |
| Four template copies | 1m18s | Four overwrites and four commits, even when no template was edited. |
| Perf, limiters, Sitegen | 55s, 30s, 59s | Earlier fixes are holding. Keep these as regression checks, not first targets. |

These times are not additive savings. In particular, removing a template commit also removes its commit-log work.

## Original November implementation order and completion criteria

1. **Remove the duplicate journal scan (low complexity, outer repo).** In [run-selfmon.sh](../config/scripts/run-selfmon.sh), time cursor bootstrap separately, retain first-run seeding, and run the real count without first listing the directory. Verify the query's no-match behavior: an absent source or failed query must still set `read.ok=0` and count a failure, not publish a fast successful read. If the query cannot distinguish no files from valid empty input, use a stop-at-first-match existence check rather than another full listing. **Done when:** a normal tick does one full-history count, no full preflight listing, and returns the same row count on a fixed fixture.

2. **Copy only changed templates (low complexity, outer repo).** Compare the four small host files with the actual pond destinations before writing; prefer one cheap lookup of destination digests if available. A local “last copied” marker alone would fail after a pond restore. **Done when:** no edits means zero template writes/commits; editing one, deleting its destination, or starting with a fresh pond installs exactly what is missing or different. Read errors must not be treated as equality.

3. **Read only missing transparency-log leaves (moderate, Watertown).** [`materialize_tlog` and `read_log_leaves`](../watertown/crates/steward/src/content_tree.rs) currently select, order and load the entire reserved commit log *before* checking the exported checkpoint size. Watershop had 43,111 exported leaves. The tile writer already appends incrementally. Use the committed tip and a validated export boundary to fetch only the missing suffix in order; do not assume that a transaction sequence or Delta version is a leaf position. Keep the authoritative full-replay path for recovery. **Done when:** a caught-up export reads no historical payloads, one new commit reads one leaf, and a missing export or interrupted multi-leaf catch-up yields the same root and tile contents as full replay. Count payloads read in the regression test; measure post-commit time separately from ingestion. The full scan is proven; its share of the 21s append is not.

4. **Restore bounded Azure-access verification (moderate if legacy metadata can be proven, Watertown).** The [Azure-access query](../config/watershop-selfmon.yaml) uses journal `__REALTIME_TIMESTAMP` in microseconds. Some pre-upgrade versions have bounds but no recorded time column. Do not teach all JSON logs to assume that axis. First look for an unambiguous journal-writer guarantee; otherwise validate the legacy bounds against those immutable versions once. Tie any reusable proof to the exact source version, content and timestamp interpretation. **Done when:** after one verification, warm append-only ticks no longer verify all history; mixed/unknown axes, lost proof and retroactive changes still trigger the existing verification or rejection. Compare exact output, including duplicates, with full verification. If the only route requires a pond reset or rewriting history, retain the safe fallback and stop for design review.

5. **Measure repeated measurement-ingest overhead (complete).** Keep one invocation and transaction per feed, including its failure and retry behavior. The overnight timings above do not justify pursuing session reuse.

6. **Make maintenance cheaper without weakening it (instrument now; optimize the measured phase).** Add elapsed time and work counts around prune, pack discovery/spooling/repacking, reclaim, and Delta compaction/checkpoint/vacuum in [maintain](../watertown/crates/cmd/src/commands/maintain.rs) and [pack maintenance](../watertown/crates/steward/src/pack_maintenance.rs). The example already reports **one shared inline-content scan**, not one scan per candidate. If repacking dominates, test whether a small append causes an unchanged packed prefix to be reread; if compaction dominates, inspect which unchanged files are revisited instead. **Done when:** the measured dominant phase does less work on repeat or small-append ticks at the same thresholds, with identical logical content, recoverable packs, and bounded file counts. A new pack format, retention policy, or GC protocol needs separate review. Keep pre-tick maintenance in place.

## Qualification

Land the small script changes independently. Test engine changes on disposable ponds, including empty, warm and recovery cases. After an approved selfmon rollout, compare at least five completed warm ticks at similar input volumes with the baseline above. Record per-step wall time, whole-tick CPU, `rchar`, physical I/O, peak memory, failures and the work counts specific to the fix. Report the first catch-up tick separately; do not clear caches, reset the live pond, or slow the timer to make the comparison look better. Use the [operations guide](../README.operations.md#selfmon-io-diagnostics) for the journal counters.
