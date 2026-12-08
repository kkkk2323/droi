#!/usr/bin/env bash
# Run apps/native/internal/app view tests locally in isolated worker processes,
# mirroring CI's LPT-balanced multi-process sharding (both default and -cpu 1).
set -euo pipefail

cd "$(dirname "$0")/.."

default_workers() {
  local ncpu
  ncpu="$(sysctl -n hw.ncpu 2>/dev/null || nproc 2>/dev/null || echo 4)"
  if ! [[ "$ncpu" =~ ^[0-9]+$ ]] || [ "$ncpu" -lt 1 ]; then
    ncpu=4
  fi
  local w=$((ncpu / 2))
  if [ "$w" -lt 2 ]; then
    w=2
  elif [ "$w" -gt 6 ]; then
    w=6
  fi
  echo "$w"
}

usage() {
  cat <<'EOF'
Usage: scripts/test-native-app.sh [options] [-- <go test flags...>]

Compiles apps/native/internal/app once and runs its view tests across isolated
OS worker processes via .github/scripts/shard-go-tests.py (default + -cpu 1).

Options:
  --workers N     Number of parallel worker processes (default: ncpu/2, clamped 2..6; or DROI_TEST_WORKERS)
  --normal-only   Run only the default multi-CPU pass
  --cpu1-only     Run only the -test.cpu=1 pass
  --timeout DUR   Per-worker -test.timeout value (default: 4m)
  -h, --help      Show this help
EOF
}

workers="${DROI_TEST_WORKERS:-$(default_workers)}"
mode="both"
timeout="4m"
passthrough=()

while [ "$#" -gt 0 ]; do
  case "$1" in
    --workers)
      [ "$#" -ge 2 ] || { echo "error: --workers requires a value" >&2; exit 2; }
      workers="$2"
      shift 2
      ;;
    --normal-only)
      [ "$mode" != "cpu1" ] || { echo "error: --normal-only and --cpu1-only are mutually exclusive" >&2; exit 2; }
      mode="normal"
      shift
      ;;
    --cpu1-only)
      [ "$mode" != "normal" ] || { echo "error: --normal-only and --cpu1-only are mutually exclusive" >&2; exit 2; }
      mode="cpu1"
      shift
      ;;
    --timeout)
      [ "$#" -ge 2 ] || { echo "error: --timeout requires a value" >&2; exit 2; }
      timeout="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    --)
      shift
      passthrough=("$@")
      break
      ;;
    *)
      echo "error: unknown option: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if ! [[ "$workers" =~ ^[0-9]+$ ]] || [ "$workers" -lt 1 ]; then
  echo "error: --workers must be a positive integer (got '$workers')" >&2
  exit 2
fi

tmpdir="$(mktemp -d)"
trap 'rm -rf "$tmpdir"' EXIT

echo "=== Building apps/native/internal/app test binary ==="
go test -c -o "$tmpdir/app.test" ./apps/native/internal/app

run_pass() {
  local label="$1"
  local extra_args="$2"
  echo "=== internal/app view tests ($label, workers=$workers) ==="
  local cmd=(
    python3 .github/scripts/shard-go-tests.py
    --binary "$tmpdir/app.test"
    --cwd apps/native/internal/app
    --shard 1
    --of 1
    --workers "$workers"
    --timeout "$timeout"
  )
  if [ -n "$extra_args" ]; then
    cmd+=(--extra-args="$extra_args")
  fi
  if [ "${#passthrough[@]}" -gt 0 ]; then
    cmd+=(-- "${passthrough[@]}")
  fi
  "${cmd[@]}"
}

if [ "$mode" = "both" ] || [ "$mode" = "normal" ]; then
  run_pass "default" ""
fi

if [ "$mode" = "both" ] || [ "$mode" = "cpu1" ]; then
  run_pass "-cpu 1" "-test.cpu=1"
fi
