#!/usr/bin/env bash
# Run two isolated real-model evaluation passes with identical arguments and
# compare their reports. Provider credentials stay in the environment and are
# never printed by this script.
set -euo pipefail

if [[ $# -lt 1 ]]; then
  echo "usage: $0 OUTPUT_PARENT [-- EVAL_ARGS...]" >&2
  echo "example: $0 /tmp/ch-live-pair -- --provider openai --model gpt-4.1-mini" >&2
  echo "example: $0 /tmp/ch-live-pair -- --custom-provider StepFun --model step-5" >&2
  exit 2
fi

out_parent=$1
shift
if [[ $# -gt 0 ]]; then
  if [[ $1 != "--" ]]; then
    echo "expected -- before eval arguments" >&2
    exit 2
  fi
  shift
fi
for arg in "$@"; do
  case "$arg" in
    --|-db|--db|-db=*|--db=*|-workspace|--workspace|-workspace=*|--workspace=*|-out|--out|-out=*|--out=*|-live|--live|-live=*|--live=*)
      echo "this helper manages the database, workspace, report paths and live mode" >&2
      exit 2
      ;;
  esac
done

# Every invocation starts with empty storage even when OUTPUT_PARENT is reused.
out_parent=$(mkdir -p -- "$out_parent" && cd -- "$out_parent" && pwd)
out_dir=$(mktemp -d "$out_parent/run.XXXXXX")
printf 'Evaluation output: %s\n' "$out_dir"
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
bin=${CLOUD_HARNESS_BIN:-"$out_dir/cloud-harness"}

if [[ -z ${CLOUD_HARNESS_BIN:-} ]]; then
  (cd "$root" && go build -o "$bin" ./cmd/cloud-harness)
  binary_source=checkout
else
  binary_source=override
  if [[ ! -f "$bin" || ! -x "$bin" ]]; then
    echo "CLOUD_HARNESS_BIN must point to an executable file" >&2
    exit 2
  fi
fi
if command -v sha256sum >/dev/null; then
  binary_digest=$(sha256sum < "$bin")
else
  binary_digest=$(shasum -a 256 < "$bin")
fi
{
  printf 'checkout_commit=%s\n' "$(git -C "$root" rev-parse HEAD 2>/dev/null || echo unknown)"
  if changes=$(git -C "$root" status --porcelain 2>/dev/null); then
    checkout_dirty=false
    [[ -z "$changes" ]] || checkout_dirty=true
  else
    checkout_dirty=unknown
  fi
  printf 'checkout_dirty=%s\n' "$checkout_dirty"
  printf 'binary_source=%s\n' "$binary_source"
  printf 'binary_sha256=%s\n' "${binary_digest%% *}"
} > "$out_dir/provenance.txt"

run_pass() {
  local name=$1
  shift
  local pass_dir="$out_dir/$name"
  mkdir -p "$pass_dir/workspace" || return
  "$bin" eval suite --live \
    --db "$pass_dir/runs.db" \
    --workspace "$pass_dir/workspace" \
    --out "$pass_dir/report.json" \
    "$@"
}

# Failed task checkers may still produce a complete report for comparison.
status=0
run_pass a "$@" || status=$?
run_pass b "$@" || status=$?

if [[ ! -s "$out_dir/a/report.json" || ! -s "$out_dir/b/report.json" ]]; then
  echo "one or both passes did not produce a report; no comparison was written" >&2
  [[ "$status" -ne 0 ]] || status=1
  exit "$status"
fi

compare_status=0
"$bin" eval compare "$out_dir/a/report.json" "$out_dir/b/report.json" > "$out_dir/.comparison.tmp" || compare_status=$?
# A regression still produces useful JSON and exits nonzero. A parse error
# emits no JSON and must not leave an apparent comparison result.
if [[ ! -s "$out_dir/.comparison.tmp" ]]; then
  echo "evaluation reports could not be compared" >&2
  [[ "$compare_status" -ne 0 ]] || compare_status=1
  exit "$compare_status"
fi
mv "$out_dir/.comparison.tmp" "$out_dir/comparison.json"
printf 'Reports written under %s\n' "$out_dir"
printf '  a:        %s/a/report.json\n' "$out_dir"
printf '  b:        %s/b/report.json\n' "$out_dir"
printf '  compare:  %s/comparison.json\n' "$out_dir"
[[ "$compare_status" -eq 0 ]] || exit "$compare_status"
exit "$status"
