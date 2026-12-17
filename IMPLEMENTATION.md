# Initial implementation roadmap

These phases are suggestions. Existing repository conventions and actual capabilities must be inspected first. Keep each phase small, runnable and testable; prefer Go and standard-library concurrency if starting a new engine. Do not copy illustrative APIs blindly.

## Phase 0 — Discovery

- Inspect high-council and available loud-crowd sources, instructions, storage, inference backend, schemas, tests and OS.
- Record verified facts versus assumptions, capability gaps and proposed decisions. If loud-crowd is unavailable, build a fake domain adapter rather than inventing its schema.
- Identify model/runtime versions, actual parallel capacity and safe hardware monitoring approach.

## Phase 1 — Minimal deterministic engine

Implement run/task state, dependency scheduler, worker pool, cancellation, bounded retries, lease fencing/idempotency and an in-memory test store. Add fake provider with controllable latency/concurrency and candidate collisions. Demonstrate multiple overlapping independent tasks and dependent dispatch. Define the durable store contract; an in-memory store is not production recovery.

Apply [HC-X](rules/08-contract-evolution.md) before storage design. Track [consumer cases](docs/integration/contract.md) and [handoff evidence](docs/integration/journal.md) after each stage.

## Phase 2 — Shared state and durable generation

Implement transactional store, context scopes and visibility, reservations, candidate validation and commit, recovery and Council decision persistence. Add a domain adapter for employees/departments and canonical pairs; reuse existing storage where feasible. Make migration proposals non-destructive and reviewable.

## Phase 3 — Real provider and resource adaptation

Implement one local provider adapter for the actual runtime; verify model/slot limits and cancellation. Add resource monitor, admission and scaling with mock telemetry, bounded control priority and profile persistence. Benchmark concurrency 1, 2, 3, 4 and higher only while safe. Measure validated objects/s, quality, latency and resource pressure. No invented measurements.

## Phase 4 — Council and full loud-crowd pipeline

Use persistent logical Council to interpret versioned scenario rules and produce validated structured plans. Implement canonical events, asymmetric perceptions, privacy-aware survey context and semantic escalation. Ensure provider capacity includes both Council and semantic validation calls. Integrate with loud-crowd via adapter, keeping core domain-neutral.

## Mandatory acceptance tests

| Test | Expected outcome |
|---|---|
| Independent tasks with fake provider | Observed overlapping execution, within admission limit |
| Dependency chain and cycle | Child waits for committed parent; cycle rejected |
| Parallel duplicate full names/departments | One canonical commit; affected candidates retried only |
| Parallel personnel numbers | No collisions within company |
| Reversed relationship pair | One canonical record |
| Opposite directed feelings | Accepted if consistent with facts/visibility |
| Contradictory canonical event | Rejected, or explicit correction flow |
| Actor-private memory | Hidden from unauthorized actor prompts and logs |
| Context overflow | Split or safe reduction; hard rules never silently lost |
| Stale read or expired lease | Old attempt cannot commit; unrelated revisions do not invalidate task |
| Crash after commit / before ack | No duplicate commit on retry |
| Restart | Completed items retained, eligible unfinished work resumed |
| Provider timeout or invalid JSON | Bounded retry, unrelated work continues |
| Resource pressure or zero budget | New worker admission decreases/stops; user workload protected |
| Stable headroom with throughput gain | Safe incremental scale-up; no oscillation |
| Provider fixed slot limit | Effective concurrent inference requests stay within limit |
| Council starvation | Control requests serviced within configured bound where provider permits |
| Unknown telemetry | Conservative fallback and explicit warning |
| Run cancellation | Stops new work, preserves committed items and reports status |

## Required deliverables from coding agent

Report inspected architecture, files changed, decisions/deviations, tests executed and results, verified provider capabilities, benchmark methodology/results (if performed), and unresolved blockers. Do not label drafts or fake-provider tests as verified real-model throughput. Do not deploy or push automatically.
