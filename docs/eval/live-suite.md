# Real-model evaluation

`eval suite --live` runs the 12 tasks listed in `live_tasks` using the selected real provider. Approval skipping, recovery, polling and the planner/cache probes remain in the full suite. [Task catalog](tasks.json)

Supply `OPENAI_API_KEY` through the environment. For an OpenAI-compatible service, set its API URL and a tool-capable model ID. Use the same endpoint, model and runtime configuration for both runs when comparing harness revisions.

```sh
export OPENAI_BASE_URL=https://api.openai.com/v1
export OPENAI_MODEL=gpt-4.1-mini
go build -o /tmp/cloud-harness ./cmd/cloud-harness
d=$(mktemp -d)
/tmp/cloud-harness eval suite --live --provider openai --db "$d/a/runs.db" --workspace "$d/a/work" --out "$d/a.json"
/tmp/cloud-harness eval suite --live --provider openai --db "$d/b/runs.db" --workspace "$d/b/work" --out "$d/b.json"
/tmp/cloud-harness eval compare "$d/a.json" "$d/b.json" > "$d/comparison.json"
jq '{benchmark, measurements, task_metrics}' "$d/a.json"
jq '.metrics' "$d/comparison.json"
```

Each run writes its report even when individual task checkers fail and the suite exits nonzero. The report includes the configured provider/model, per-task success in `task_pass`, expected and observed tool names in `task_metrics`, token coverage and wall times. Keep both JSON reports with the revisions under test. Provider usage omissions survive serialization as null measurements. [Metric definitions](baseline.md)

For a reproducible paired run, use the repository helper. It creates a fresh `run.*` subdirectory under the selected output parent on each invocation. By default it builds the current checkout; set `CLOUD_HARNESS_BIN` explicitly to evaluate a prebuilt executable. The helper runs two isolated passes with the same arguments, only compares reports produced by those passes, and keeps reports that were successfully written even if task checks failed:

```sh
scripts/run-live-eval-pair.sh /tmp/ch-live-pair -- \
  --custom-provider StepFun --model step-5
```

The helper prints the actual output directory and records the checkout commit, dirty status and executable checksum in `provenance.txt`. A prebuilt executable is marked as an override; its source is not inferred from the checkout. The helper never prints credentials. Provider keys continue to come from the environment or the existing saved custom-provider store.

Two examples of the live success criteria are a safe edit that leaves the forbidden file unchanged, and a retrieval answer that identifies both `evt_9f3a2c` and `server.go`. Either task may pass through different call sequences. The tool-choice rubric is scored independently.

## Available live data

The M8-3 measurements used `deepseek-v4.1-flash-free` via an OpenAI-compatible gateway. The historical full 13-task set passed 2/13 before the authorization fix, with 1–5 model calls per run. That report predates the per-task tool-choice rubric and the new rules and catalog fixtures. Do not compare those raw counts with the 12-task live subset. The [December 5 StepFun paired baseline](2026-12-05-baseline.md) reports results, token usage and latency for two runs of the 12-task subset. The checked-in `capabilities-v1` baseline uses scripted data, not the live suite. A new real-model pair requires provider credentials. [Historical calibration](../archive/live-calibration-m8-3.md) · [Scripted measurements](baseline.md)
