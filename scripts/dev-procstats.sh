#!/usr/bin/env bash
# Build and restart Cove desktop + headless server with the process resource
# probe enabled for local development.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT_DIR}"

GO_BIN="${GO:-go}"
RUNTIME_DIR="${COVE_DEV_RUNTIME_DIR:-${XDG_RUNTIME_DIR:-/tmp}/cove-dev-procstats-$(id -u)}"
BIN_DIR="${RUNTIME_DIR}/bin"
GUI_BIN="${BIN_DIR}/cove-gui"
SERVER_BIN="${BIN_DIR}/cove-serve"
GUI_PID="${RUNTIME_DIR}/gui.pid"
SERVER_PID="${RUNTIME_DIR}/server.pid"
GUI_LOG="${RUNTIME_DIR}/gui.log"
SERVER_LOG="${RUNTIME_DIR}/server.log"

NO_BUILD=0
STOP_ONLY=0
INTERVAL_MS="${COVE_PROC_STATS_INTERVAL_MS:-1000}"
SERVE_ADDR="${COVE_DEV_SERVE_ADDR:-127.0.0.1:8420}"
PREFS_PATH="${COVE_PREFS_PATH:-}"

usage() {
  cat <<'USAGE'
Usage: scripts/dev-procstats.sh [options]

Build and restart the Cove GUI and headless server with the opt-in process
resource probe enabled (Linux collection; other platforms report unsupported).

Options:
  --no-build             Skip go build; reuse binaries in the runtime directory
  --stop                 Stop the dev GUI/server processes recorded by this script and exit
  --interval-ms <ms>     Probe sampling interval (default: 1000, minimum: 1000)
  --addr <host:port>     Headless server listen address (default: 127.0.0.1:8420)
  --prefs-path <path>    Isolated COVE_PREFS_PATH shared by GUI and server
  -h, --help             Show this help

Environment:
  GO                     Go executable to use (default: go)
  COVE_DEV_RUNTIME_DIR   Runtime/build/log directory (default: $XDG_RUNTIME_DIR or /tmp)
  COVE_DEV_SERVE_ADDR    Same as --addr
  COVE_PREFS_PATH        Same as --prefs-path
  COVE_PROC_STATS_INTERVAL_MS  Same as --interval-ms
USAGE
}

log() { printf '==> %s\n' "$*"; }
die() { printf 'Error: %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
  case "$1" in
    --no-build) NO_BUILD=1; shift ;;
    --stop) STOP_ONLY=1; shift ;;
    --interval-ms)
      [ $# -ge 2 ] || die "--interval-ms requires a value"
      INTERVAL_MS="$2"; shift 2 ;;
    --interval-ms=*) INTERVAL_MS="${1#*=}"; shift ;;
    --addr)
      [ $# -ge 2 ] || die "--addr requires a value"
      SERVE_ADDR="$2"; shift 2 ;;
    --addr=*) SERVE_ADDR="${1#*=}"; shift ;;
    --prefs-path)
      [ $# -ge 2 ] || die "--prefs-path requires a value"
      PREFS_PATH="$2"; shift 2 ;;
    --prefs-path=*) PREFS_PATH="${1#*=}"; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1 (use --help)" ;;
  esac
done

case "${INTERVAL_MS}" in
  ''|*[!0-9]*) die "--interval-ms must be a positive integer >= 1000" ;;
esac
if [ "${INTERVAL_MS}" -lt 1000 ]; then
  die "--interval-ms must be >= 1000"
fi
if [ -n "${PREFS_PATH}" ]; then
  export COVE_PREFS_PATH="${PREFS_PATH}"
fi

mkdir -p "${BIN_DIR}"

stop_pidfile() {
  local file="$1" label="$2"
  [ -f "$file" ] || return 0
  local pid
  pid="$(tr -dc '0-9' < "$file" || true)"
  rm -f "$file"
  [ -n "$pid" ] || return 0
  if kill -0 "$pid" 2>/dev/null; then
    log "Stopping ${label} (pid ${pid})"
    kill "$pid" 2>/dev/null || true
    for ((i = 0; i < 50; i++)); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.1
    done
    if kill -0 "$pid" 2>/dev/null; then
      kill -9 "$pid" 2>/dev/null || true
    fi
  fi
}

workspace_background_dir() {
  local prefs_dir
  if [ -n "${COVE_PREFS_PATH:-}" ]; then
    prefs_dir="$(dirname "${COVE_PREFS_PATH}")"
  else
    case "$(uname -s)" in
      Darwin) prefs_dir="${HOME}/Library/Application Support/cove" ;;
      *) prefs_dir="${XDG_CONFIG_HOME:-${HOME}/.config}/cove" ;;
    esac
  fi
  printf '%s/background' "${prefs_dir}"
}

stop_existing_service() {
  [ -x "${SERVER_BIN}" ] || return 0
  if ! "${SERVER_BIN}" serve --status >/dev/null 2>&1; then
    return 0
  fi
  log "Stopping existing Cove service on this workspace"
  "${SERVER_BIN}" serve --stop >/dev/null 2>&1 || true
  for ((i = 0; i < 30; i++)); do
    "${SERVER_BIN}" serve --status >/dev/null 2>&1 || return 0
    sleep 0.1
  done

  # The graceful /stop endpoint refuses while a desktop is attached. Stop the
  # matching desktop-managed daemon for this workspace so a local dev restart
  # can proceed; its attached GUI will observe the disconnect and close.
  local bg pids ps_output pid
  bg="$(workspace_background_dir)"
  ps_output="$(ps -eo pid=,args= 2>/dev/null || ps -axo pid=,args= 2>/dev/null || true)"
  pids="$(printf '%s\n' "${ps_output}" | awk -v dir="${bg}" 'index($0, "serve") && index($0, "--desktop-dir") && index($0, dir) {print $1}')"
  if [ -n "${pids}" ]; then
    log "Stopping attached Cove service process(es) for ${bg}"
    for pid in ${pids}; do
      kill "${pid}" 2>/dev/null || true
    done
    for ((i = 0; i < 50; i++)); do
      "${SERVER_BIN}" serve --status >/dev/null 2>&1 || return 0
      sleep 0.1
    done
    for pid in ${pids}; do
      kill -9 "${pid}" 2>/dev/null || true
    done
  fi
  if "${SERVER_BIN}" serve --status >/dev/null 2>&1; then
    die "an existing Cove service is still running for ${bg}; close Cove desktop or stop it manually"
  fi
}

stop_all() {
  # Stop the GUI first so the resident is detached cleanly, then stop the
  # dev server and finally stop any existing service on this workspace.
  stop_pidfile "${GUI_PID}" "GUI"
  stop_pidfile "${SERVER_PID}" "server"
  stop_existing_service
}

if [ "${STOP_ONLY}" -eq 1 ]; then
  stop_all
  log "Stopped Cove dev GUI/server processes"
  exit 0
fi

if [ "${NO_BUILD}" -eq 0 ]; then
  command -v "${GO_BIN}" >/dev/null 2>&1 || die "Go executable not found: ${GO_BIN}"
  log "Building GUI binary (${GUI_BIN})"
  tmp_gui="${GUI_BIN}.tmp.$$"
  CGO_ENABLED=0 "${GO_BIN}" build -o "${tmp_gui}" .
  mv -f "${tmp_gui}" "${GUI_BIN}"

  log "Building headless server binary (${SERVER_BIN})"
  tmp_server="${SERVER_BIN}.tmp.$$"
  CGO_ENABLED=0 "${GO_BIN}" build -o "${tmp_server}" ./cmd/cove-serve
  mv -f "${tmp_server}" "${SERVER_BIN}"
fi

[ -x "${GUI_BIN}" ] || die "GUI binary missing: ${GUI_BIN} (run without --no-build)"
[ -x "${SERVER_BIN}" ] || die "server binary missing: ${SERVER_BIN} (run without --no-build)"

# Stop any previous dev processes and any existing desktop-managed service on
# this workspace so the new server can acquire the private service lock.
stop_all
if "${SERVER_BIN}" serve --status >/dev/null 2>&1; then
  die "an existing Cove service is still running; stop it before starting the dev stack"
fi

: > "${SERVER_LOG}"
: > "${GUI_LOG}"

export COVE_PROC_STATS=1
export COVE_PROC_STATS_INTERVAL_MS="${INTERVAL_MS}"

log "Starting headless server with probe enabled (interval ${INTERVAL_MS}ms, addr ${SERVE_ADDR})"
nohup "${SERVER_BIN}" serve --proc-stats --proc-stats-interval-ms "${INTERVAL_MS}" --addr "${SERVE_ADDR}" \
  >"${SERVER_LOG}" 2>&1 < /dev/null &
SERVER_PID_NUM=$!
echo "${SERVER_PID_NUM}" > "${SERVER_PID}"

server_ready=0
for ((i = 0; i < 120; i++)); do
  if ! kill -0 "${SERVER_PID_NUM}" 2>/dev/null; then
    break
  fi
  if "${SERVER_BIN}" serve --status >/dev/null 2>&1; then
    if kill -0 "${SERVER_PID_NUM}" 2>/dev/null; then
      server_ready=1
      break
    fi
  fi
  sleep 0.1
done
if [ "${server_ready}" -ne 1 ]; then
  printf '%s\n' "--- server log ---" >&2
  tail -n 40 "${SERVER_LOG}" >&2 || true
  stop_all
  die "Cove server did not become ready"
fi

log "Starting GUI with probe enabled"
nohup "${GUI_BIN}" >"${GUI_LOG}" 2>&1 < /dev/null &
GUI_PID_NUM=$!
echo "${GUI_PID_NUM}" > "${GUI_PID}"

gui_alive=1
for ((i = 0; i < 30; i++)); do
  if ! kill -0 "${GUI_PID_NUM}" 2>/dev/null; then
    gui_alive=0
    break
  fi
  sleep 0.1
done
if [ "${gui_alive}" -ne 1 ]; then
  printf '%s\n' "--- GUI log ---" >&2
  tail -n 40 "${GUI_LOG}" >&2 || true
  stop_all
  die "Cove GUI exited during startup"
fi

log "Cove dev stack restarted"
printf '  GUI PID:    %s\n' "${GUI_PID_NUM}"
printf '  Server PID: %s\n' "${SERVER_PID_NUM}"
printf '  Probe:      COVE_PROC_STATS=1 interval=%sms\n' "${INTERVAL_MS}"
printf '  GUI log:    %s\n' "${GUI_LOG}"
printf '  Server log: %s\n' "${SERVER_LOG}"
printf '  Follow:     tail -f "%s" "%s"\n' "${GUI_LOG}" "${SERVER_LOG}"
printf '  Stop:       %s --stop\n' "${BASH_SOURCE[0]}"
