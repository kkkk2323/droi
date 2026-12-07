#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
JAR_PATH="$REPO_ROOT/.cache/tla/tla2tools.jar"
TLA_URL="https://github.com/tlaplus/tlaplus/releases/latest/download/tla2tools.jar"

if [[ -n "${JAVA_BIN:-}" ]]; then
  JAVA="$JAVA_BIN"
elif [[ -x "/opt/homebrew/opt/openjdk/bin/java" ]]; then
  JAVA="/opt/homebrew/opt/openjdk/bin/java"
elif [[ -x "/usr/local/opt/openjdk/bin/java" ]]; then
  JAVA="/usr/local/opt/openjdk/bin/java"
else
  echo "ERROR: OpenJDK binary not found at /opt/homebrew/opt/openjdk/bin/java" >&2
  exit 1
fi

if [[ ! -f "$JAR_PATH" ]]; then
  echo "Downloading tla2tools.jar to $JAR_PATH ..."
  mkdir -p "$(dirname "$JAR_PATH")"
  curl -fsSL -L "$TLA_URL" -o "$JAR_PATH"
fi

MODE="verify"
if [[ "${1:-}" == "--demonstrate-bugs" ]]; then
  MODE="bugs"
elif [[ $# -gt 0 ]]; then
  echo "Usage: $0 [--demonstrate-bugs]" >&2
  exit 2
fi

TMP_META_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/droi-tlc.XXXXXX")"
trap 'rm -rf "$TMP_META_ROOT"' EXIT

shopt -s nullglob

run_single_cfg() {
  local spec_path="$1"
  local cfg_path="$2"
  local spec_name
  spec_name="$(basename "$spec_path" .tla)"
  local cfg_name
  cfg_name="$(basename "$cfg_path")"
  local meta_dir="$TMP_META_ROOT/${cfg_name%.cfg}"
  mkdir -p "$meta_dir"

  # Run TLC from SCRIPT_DIR so module resolution stays cleanly inside docs/tla
  (
    cd "$SCRIPT_DIR"
    "$JAVA" -XX:+UseParallelGC -cp "$JAR_PATH" tlc2.TLC \
      -workers auto \
      -cleanup \
      -metadir "$meta_dir" \
      -config "$cfg_name" \
      "${spec_name}.tla"
  )
}

if [[ "$MODE" == "verify" ]]; then
  cfgs=()
  for f in "$SCRIPT_DIR"/*.cfg; do
    if [[ "$f" != *_buggy.cfg ]]; then
      cfgs+=("$f")
    fi
  done

  if [[ ${#cfgs[@]} -eq 0 ]]; then
    echo "ERROR: No repaired *.cfg files found in $SCRIPT_DIR" >&2
    exit 1
  fi

  failures=0
  for cfg in "${cfgs[@]}"; do
    spec="${cfg%.cfg}.tla"
    if [[ ! -f "$spec" ]]; then
      echo "ERROR: Missing TLA+ module $spec for $cfg" >&2
      failures=$((failures + 1))
      continue
    fi

    echo "=== [VERIFY] $(basename "$spec") ($(basename "$cfg")) ==="
    out_file="$TMP_META_ROOT/$(basename "$cfg").out"
    if run_single_cfg "$spec" "$cfg" >"$out_file" 2>&1; then
      if grep -q "Model checking completed. No error has been found." "$out_file"; then
        grep -E "(states generated|distinct states|depth of the complete state graph|Model checking completed)" "$out_file" || true
      else
        echo "ERROR: TLC exited 0 without expected completion line for $(basename "$cfg")" >&2
        cat "$out_file" >&2
        failures=$((failures + 1))
      fi
    else
      echo "FAILED: $(basename "$cfg") failed verification!" >&2
      cat "$out_file" >&2
      failures=$((failures + 1))
    fi
    echo ""
  done

  if [[ $failures -ne 0 ]]; then
    echo "VERIFY FAILED: $failures spec(s) failed." >&2
    exit 1
  fi
  echo "ALL ${#cfgs[@]} REPAIRED SPECS PASSED TLC WITH 0 VIOLATIONS AND 0 DEADLOCKS."
  exit 0
else
  buggy_cfgs=("$SCRIPT_DIR"/*_buggy.cfg)
  if [[ ${#buggy_cfgs[@]} -eq 0 ]]; then
    echo "ERROR: No *_buggy.cfg files found in $SCRIPT_DIR" >&2
    exit 1
  fi

  failures=0
  for cfg in "${buggy_cfgs[@]}"; do
    spec="${cfg%_buggy.cfg}.tla"
    if [[ ! -f "$spec" ]]; then
      echo "ERROR: Missing TLA+ module $spec for $cfg" >&2
      failures=$((failures + 1))
      continue
    fi

    echo "=== [DEMONSTRATE BUG] $(basename "$spec") ($(basename "$cfg")) ==="
    out_file="$TMP_META_ROOT/$(basename "$cfg").out"
    set +e
    run_single_cfg "$spec" "$cfg" >"$out_file" 2>&1
    rc=$?
    set -e

    if [[ $rc -eq 0 ]]; then
      echo "FAILED: $(basename "$cfg") unexpectedly passed TLC with 0 errors (failed to reproduce bug)!" >&2
      cat "$out_file" >&2
      failures=$((failures + 1))
      continue
    fi

    if grep -Eq "Error: (Invariant .* is violated|Temporal properties were violated|Deadlock reached|Action property .* is violated)" "$out_file"; then
      grep -E "(Error: |states generated|distinct states|State [0-9]+:)" "$out_file" | head -n 35 || true
    else
      echo "FAILED: $(basename "$cfg") exited non-zero ($rc), but NOT due to a model violation (possible parse/config error):" >&2
      cat "$out_file" >&2
      failures=$((failures + 1))
    fi
    echo ""
  done

  if [[ $failures -ne 0 ]]; then
    echo "BUG DEMONSTRATION FAILED: $failures spec(s) did not reproduce a genuine TLC violation." >&2
    exit 1
  fi
  echo "ALL ${#buggy_cfgs[@]} BUGGY SPECS REPRODUCED GENUINE TLC COUNTEREXAMPLES."
  exit 0
fi
