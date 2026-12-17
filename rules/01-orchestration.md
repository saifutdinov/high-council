# HC-O — Council, task graph and parallel workers

## Control plane and data plane

The Council interprets human-readable domain and scenario rules, constructs a structured plan and resolves decisions requiring semantic reasoning. The engine checks its plan against declared task types, constraints, budgets, permissions and dependency rules before scheduling. Workers generate data, not policy. The Council does not approve each valid object individually.

| ID | Rule |
|---|---|
| HC-O-001 | MUST maintain one logical Council per generation run/world scope, with durable decisions and recoverable context. Concurrent runs sharing a world MUST coordinate canonical writes. |
| HC-O-002 | MUST represent tasks as a DAG or equivalent dependency model, detect cycles, and only dispatch tasks with satisfied committed dependencies. |
| HC-O-003 | MUST dispatch independent ready tasks concurrently within provider and resource budgets; no artificial barrier if a dependency is already satisfied. |
| HC-O-004 | MUST allocate unique work units, entity keys or batches; no two active tasks may own the same exclusive write scope. |
| HC-O-005 | MUST use bounded queues, backpressure, attempt limits and idempotent commit. |
| HC-O-006 | MUST give Council/control requests bounded priority or reserved inference capacity so workers cannot indefinitely starve control. |
| HC-O-007 | MUST isolate failure: retry or block affected work only; independent valid tasks continue. |
| HC-O-008 | MUST support cancellation, pause, graceful draining and resume from committed checkpoints. |
| HC-O-009 | MUST NOT invent successful parallel execution if the backend serializes work; expose actual capability and effective concurrency. |
| HC-O-010 | MUST bound Council decisions, replanning, semantic review and retries; no endless model loops. |

## Task contract

Each task has a stable `task_id`, `run_id`, `world_id`, `type`, `scope`, dependency IDs, expected output schema, required context, write ownership, attempt limit, idempotency key and state/version. A batch has stable item IDs; each independently committable item has its own idempotency key. A task may declare read/write sets or a domain-provided conflict key.

Suggested lifecycle:

`pending -> ready -> leased -> running -> validating -> committed`

Other transitions: `retry_wait -> ready`, `blocked`, `failed`, `cancelled`; expired leases are recovered, with old attempts fenced out. A queued task becomes ready only if required predecessors committed. A committed task is never regenerated on ordinary resume.

Lease acquisition and status transitions must be atomic. Use a fencing token or attempt version to prevent a worker whose lease expired from committing stale work. Use short transactions; never hold database locks throughout LLM inference. At-least-once execution with idempotent writes is acceptable; do not promise exactly-once execution.

## Council session

Persist rule versions, world reference, plan, decisions and reasons, pending conflicts, checkpoints and a bounded summary. Reconstruct prompts from canonical state and decision records. Compact history when necessary without losing rules or references. The Council may suggest updated lore or plan steps but cannot bypass schema, state constraints, privacy or resource policy. Unresolved high-impact contradictions must be blocked or escalated rather than silently rewritten.

## Worker scheduling

Use a common ready queue with dynamic dispatch: an idle Worker receives the next eligible task; avoid static partitions that leave workers idle. Batch size is configurable and measured. Worker-local session reuse is allowed only within compatible scope and visibility; reset on reassignment where needed. A worker can be paused between items or drained after its current request. Cancellation of an active inference request is provider-dependent and must not corrupt state.

Controller calls and Worker calls share the real provider capacity. For a provider with four simultaneous slots, a reserved control slot leaves three active workers; an idle control slot may be borrowed if the provider/scheduler can reclaim capacity within a bounded latency. A persistent logical Council does not require continuous inference.
