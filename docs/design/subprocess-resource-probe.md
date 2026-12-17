# Subprocess resource probe

Set `COVE_PROC_STATS=1` in the desktop environment to enable the probe. It is
independent of frame statistics and Go GC tracing and is off by default.
`COVE_PROC_STATS_INTERVAL_MS` sets the sampling period (default 5000 ms,
minimum 1000 ms). Each tick writes `procstats ` followed by one JSON object per
root to stderr, plus a compact `procstats summary` line. The JSON has
`timestamp`, `tick`, `interval_ms`, `group`, and `sample`; CPU percentage is
an interval delta and can exceed 100% for multiple cores. The initial sample
has no CPU percentage. Memory and I/O counters are cumulative/current, not
rates. A final summary is written at shutdown.

Desktop, resident, agent, worker and terminal roots are labelled separately.
A private session request also enables tracking in an already-running resident
for that lease, without changing its persistent configuration. The endpoint is
not part of the public API. Old or unavailable residents are reported as
unavailable and retried on the next tick. Finished process samples are bounded
and may omit I/O; `io_unavailable` does not mean zero I/O. Linux samples are
best-effort snapshots of a changing process tree and process group. PSS and I/O
are omitted when inaccessible; `partial` indicates an observed collection
race or missing root. Summed group RSS/HWM is not necessarily a physical-memory
high-water mark. Finished entries contain root rusage, not descendant totals.
The detailed per-PID verbose mode is not implemented.

Non-Linux platforms currently return `platform_unsupported`. Terminal final
samples do not contain rusage. Short helper/model/auth commands are not
systematically tracked. No arguments, environment variables, or file contents
are emitted; thread identifiers and provider labels are emitted as supplied by
Cove. Treat the log as diagnostic data.
