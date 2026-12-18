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

## Headless server (`cove serve` / `cove-serve`)

The standalone headless daemon can run its own collector:

- Enable with `cove serve --proc-stats` or `COVE_PROC_STATS=1` in the server
  environment.
- Set `--proc-stats-interval-ms <ms>` or
  `COVE_PROC_STATS_INTERVAL_MS=<ms>` to override the 5000 ms default; the
  minimum is 1000 ms. The interval switch requires `--proc-stats` or
  `COVE_PROC_STATS=1`.
- Server output uses `resident` and `resident-child` groups and writes the
  same `procstats <json>` / `procstats summary` lines to stderr, suitable for
  systemd, launchd, or Windows service logs.
- The switch is forwarded by `cove serve --print-launchd` when set before
  generating the plist.
- In desktop-managed `--desktop-dir` mode the desktop collector remains the
  owner while attached; use the standalone/installed `cove-serve` service
  (manual mode) for an always-on server-side probe. An explicit `--proc-stats`
  flag still enables the server collector in that mode.

For local development, `scripts/dev-procstats.sh` builds both the GUI and
`cove-serve`, stops the previous dev process pair, and starts the server with
`--proc-stats` followed by the GUI with `COVE_PROC_STATS=1` (and the same
sampling interval). Logs/PIDs live under `$XDG_RUNTIME_DIR/cove-dev-procstats-<uid>`
or `COVE_DEV_RUNTIME_DIR`; use `--stop` to stop them. Probe collection remains
Linux-only.

Non-Linux platforms currently return `platform_unsupported`. Terminal final
samples do not contain rusage. Short helper/model/auth commands are not
systematically tracked. No arguments, environment variables, or file contents
are emitted; thread identifiers and provider labels are emitted as supplied by
Cove. Treat the log as diagnostic data.
