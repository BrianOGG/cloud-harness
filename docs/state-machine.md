# Run and invocation transition tables

The tables below are the ones `internal/domain` enforces. `TransitionRun` and `TransitionInvocation` reject every pair that is not listed. A resume keeps the same run id.

## Run

| Current | Event | Next |
| --- | --- | --- |
| RUNNING | ask_user | WAITING (USER) |
| RUNNING | approval | WAITING (APPROVAL) |
| RUNNING | wait_child | WAITING (CHILD) |
| RUNNING | budget_exhausted | WAITING (BUDGET) |
| RUNNING | needs_reconciliation | WAITING (RECONCILIATION) |
| WAITING (any reason) | resume | RUNNING |
| RUNNING | final_answer | COMPLETED |
| RUNNING | fatal | FAILED |
| WAITING (any reason) | fatal | FAILED |
| RUNNING | cancel | CANCELLED |
| WAITING (any reason) | cancel | CANCELLED |

WAITING without a reason is corrupt. RUNNING, COMPLETED, FAILED, and CANCELLED must not carry a reason. COMPLETED, FAILED, and CANCELLED have no outbound edge. Cancel of an already CANCELLED run is an idempotent API success and does not call the table again.

A final answer is only legal from RUNNING. A waiting run has to resume first. Resume keeps the same run id.

## Invocation

| Current | Event | Next |
| --- | --- | --- |
| PENDING | start | RUNNING |
| PENDING | request_approval | WAITING_APPROVAL |
| PENDING | deny | DENIED |
| PENDING | skip | SKIPPED |
| PENDING | cancel | CANCELLED |
| PENDING | protocol_reject | FAILED |
| WAITING_APPROVAL | approve | RUNNING |
| WAITING_APPROVAL | deny | DENIED |
| WAITING_APPROVAL | cancel | CANCELLED |
| RUNNING | succeed | SUCCEEDED |
| RUNNING | fail | FAILED |
| RUNNING | mark_unknown | UNKNOWN |
| RUNNING | cancel | CANCELLED |
| UNKNOWN | reconcile_success | SUCCEEDED |
| UNKNOWN | reconcile_fail | FAILED |
| UNKNOWN | cancel | CANCELLED |

SUCCEEDED, FAILED, DENIED, SKIPPED, and CANCELLED are terminal. UNKNOWN is not. There is no edge from UNKNOWN back to RUNNING, so an unknown side effect is not replayed.

`protocol_reject` is the extra edge required by the batch rule that a malformed response still produces one paired error per call id and must not enter RUNNING. `Dispatched` stays false. It is not an execution failure.

## Batch rules covered by the scripted contract tests

- Three ordinary calls run in provider order. Each call id gets one result.
- `finish_turn` or `ask_user` mixed with any other call refuses the whole batch. Nothing is dispatched.
- `finish_turn` alone is confirmed in place and is not an external dispatch.
- Approval pauses the blocked call and leaves later calls PENDING. A denial marks that call DENIED and later pending calls SKIPPED.
- After a crash, RUNNING becomes UNKNOWN. SUCCEEDED calls are not dispatched again. Drive will not continue past UNKNOWN.

## Child suspension and completion

A `delegate_task` invocation is dispatched normally (`PENDING → RUNNING`). If
its child enters `WAITING (USER)`, `WAITING (APPROVAL)`, `WAITING (BUDGET)`, or
`WAITING (RECONCILIATION)`, the child keeps its run id, checkpoint, and pending
request. The delegate returns the internal `child_waiting` sentinel instead of a
tool failure, so the parent invocation intentionally remains `RUNNING` with no
result and the parent run enters `WAITING (CHILD)`.

Resuming the child through the existing response, answer, budget, or
reconciliation endpoint continues that same child run. When the child becomes
terminal, one storage transaction writes the judged `{child_run_id, status,
summary, success, unmet}` result to the parent delegate invocation and appends a
`child.done` event with `decision: "child_done"`. The transaction is idempotent:
a repeated completion cannot change a terminal invocation or append a second
event. The normal `resume` edge then moves the parent from `WAITING (CHILD)` to
`RUNNING`; the parent model receives the original batch's tool results and does
not repeat the delegate call.

A child failure or cancellation also produces a terminal parent invocation
result. Cancelling a parent first terminates its delegate invocations and then
cancels all non-terminal children, so neither side is left suspended. A parent
that is already terminal is never woken.

`RecoverExpired` also scans `WAITING (CHILD)` parents. If all linked children are
terminal, it fills any missing parent invocation result and performs the same
`child_done` wake. An expired `RUNNING` child still follows the existing recovery
rule: in-flight calls become `UNKNOWN`, side effects are probed rather than
replayed, and the child waits for reconciliation. The parent remains suspended
until that child reaches a terminal state.

## Controlled delegate concurrency

A model response containing multiple independent `delegate_task` calls may run
concurrently only when every call is valid and auto-authorized. The worker count
is bounded by the parent budget's `max_child_concurrency` (default `4`, configured
through `RuntimeLimits.MaxChildConcurrency`). Parent child/tool/model charges and
nested child charges remain atomic SQLite ledger operations.

The parent enters `WAITING (CHILD)` once for the concurrent group. Completed
children write their own parent invocation results while siblings continue. The
parent resumes only after every child in the group is terminal. If any child
waits, the others are allowed to finish before the parent execution returns to
`WAITING (CHILD)`.

Mixed batches, any approval-gated or invalid delegate, plan-mode restrictions,
and insufficient child budget keep the historical ordered `Drive` path. They do
not fan out. Cancellation and `UNKNOWN` handling use the same broker and recovery
paths as serial execution.

## Continuation rules

- Replay keeps item order and the opaque payload and signature bytes.
- Trace and the history index see text only. Opaque bytes live in `provider_continuations`.
- A different provider does not receive those bytes. The M0 chat-completions client returns `opaque_replay_unsupported` rather than dropping them.
