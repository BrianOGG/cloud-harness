#!/usr/bin/env bash
# Run two isolated real-model evaluation passes with identical arguments and
# compare their reports. Provider credentials stay in the environment and are
# never printed by this script.
set -euo pipefail

if [[ $# -lt 1 ]]; then
  echo "usage: $0 OUTPUT_DIR [-- EVAL_ARGS...]" >&2
  echo "example: $0 /tmp/ch-live-pair -- --provider openai --model gpt-4.1-mini" >&2
  echo "example: $0 /tmp/ch-live-pair -- --custom-provider StepFun --model step-5" >&2
  exit 2
fi

out_dir=$(mkdir -p "$1" && cd "$1" && pwd)
shift
if [[ $# -gt 0 ]]; then
  if [[ $1 != "--" ]]; then
    echo "expected -- before eval arguments" >&2
    exit 2
  fi
  shift
fi

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
bin=${CLOUD_HARNESS_BIN:-"$out_dir/cloud-harness"}

if [[ ! -x "$bin" ]]; then
  (cd "$root" && go build -o "$bin" ./cmd/cloud-harness)
fi

run_pass() {
  local name=$1
  shift
  local pass_dir="$out_dir/$name"
  mkdir -p "$pass_dir/workspace"
  "$bin" eval suite --live \
    --db "$pass_dir/runs.db" \
    --workspace "$pass_dir/workspace" \
    --out "$pass_dir/report.json" \
    "$@"
}

# Both passes use the same provider/model/runtime arguments but independent
# workspaces and databases. A failing task still writes its report; preserve
# that report and continue so the comparison remains available.
status=0
run_pass a "$@" || status=$?
run_pass b "$@" || status=$?

if [[ ! -f "$out_dir/a/report.json" || ! -f "$out_dir/b/report.json" ]]; then
  echo "one or both evaluation reports are missing; see pass output above" >&2
  exit 1
fi

"$bin" eval compare "$out_dir/a/report.json" "$out_dir/b/report.json" > "$out_dir/comparison.json"

printf 'Reports written under %s\n' "$out_dir"
printf '  a:        %s/a/report.json\n' "$out_dir"
printf '  b:        %s/b/report.json\n' "$out_dir"
printf '  compare:  %s/comparison.json\n' "$out_dir"
exit "$status"
