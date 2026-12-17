# HC-V — Validation, metrics and recovery

| ID | Rule |
|---|---|
| HC-V-001 | MUST run deterministic checks for every committed item. Required semantic validation must complete before publication. |
| HC-V-002 | MUST distinguish validator failure, provider failure, conflicting result, user cancellation and resource pause. |
| HC-V-003 | MUST expose useful validated throughput, effective worker concurrency, queue depth, retries, rejection reasons, commit latency and provider usage. |
| HC-V-004 | MUST measure resource pressure and control-plane latency alongside throughput; no optimization that degrades hard invariants. |
| HC-V-005 | MUST retain auditable run/task/attempt IDs, model/provider identity, prompt/rule/schema versions, evidence references, decision IDs and final status. |
| HC-V-006 | MUST make semantic validation independent of the generating session where feasible; using the same model with a fresh context is acceptable but not proof of correctness. |
| HC-V-007 | MUST bound rework and surface quarantined/blocked records. Never report an incomplete run as success. |
| HC-V-008 | MUST test concurrency and restart recovery using controlled/fake providers before real-model benchmarking. |

## Validation pipeline

Parse -> schema -> references/ownership -> deterministic domain constraints -> semantic check where required -> atomic commit with final concurrency checks. If semantic validation is expensive, select it using a domain policy based on risk; do not skip a required semantic check to improve throughput. A semantic review can use a separate worker/slot under the same budget. Council handles unresolved or canonical-changing decisions, not ordinary schema checks.

## Metrics

- `validated_objects_total`, `rejected_objects_total` (bounded reason labels), useful throughput, generation/validation/commit duration.
- requested vs effective concurrency, active workers, control-plane requests, ready/blocked tasks, expired leases, retry count.
- model prompt/output tokens, aggregate tokens/s, provider queue/inference timing where exposed, model/slot memory.
- CPU, memory/VRAM, pressure, swap activity, I/O, thermal signals where exposed, admission decisions and scaling reasons.

Measure successful committed objects per wall-clock second for identical workloads and quality constraints. Avoid high-cardinality metric labels such as entity/task IDs; use logs/traces for those. Use synthetic data for test fixtures and protect actor-private information.

## Recovery requirements

On crash or restart: reload rule/scenario version, canonical state and committed task status; reconcile expired leases and pending tasks; restore Council decisions; resume from durable checkpoints without regenerating committed items. Fault injection must cover crash before commit, after commit before acknowledgement, stale worker return and provider timeout. Emit clear run summary with requested, committed, rejected, blocked and cancelled counts and reasons.
