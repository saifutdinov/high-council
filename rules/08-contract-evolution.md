# HC-X · Execution and consumer contracts

These requirements apply before HC-02 design and to subsequent implementation. They supplement HC-O, HC-I, HC-R, HC-A and HC-V. They describe acceptance criteria, not current simulator capabilities.

| ID | Rule |
|---|---|
| HC-X-001 | MUST use deterministic expansion for known task graphs. Council proposals for ambiguous decomposition MUST pass the same allowlist, ownership, cycle, cost and visibility checks as host plans. Persist the accepted plan version before dispatch. |
| HC-X-002 | MUST scope each operation key by authorized world and operation kind. Bind it to versioned, canonical immutable intent. Atomically persist the binding and receipt with the effect. A matching replay MUST return the original committed receipt without inference. Different intent MUST fail without mutation. Check authorization before revealing a receipt. |
| HC-X-003 | MUST recover from uncertain acknowledgement by looking up the operation before repeating work. A concurrent duplicate MUST join or report in-progress, never acquire a second active owner. Retain the binding through the supported replay horizon. Reject expired replays if safety cannot be established. |
| HC-X-004 | MUST assign retry ownership to one layer per operation. Bound elapsed time and attempts including transport retries. Use capped exponential backoff with jitter for transient provider failures. Cancellation, permission denial and unsupported versions MUST NOT trigger retries. Distinguish provider retry from candidate regeneration. |
| HC-X-005 | MUST separate configured slots, observed server overlap, client concurrency and committed throughput. Record unknowns. Include queue delay and peak context allocation in profiling. Never infer a safe worker count from a model's advertised maximum context. |
| HC-X-006 | MUST check source, serialized and behavioral compatibility where applicable. Changes to defaults, identities, visibility, error meaning or ordering require explicit compatibility review. Breaking changes require a new contract version, migration path and rollback test. |
| HC-X-007 | MUST maintain synthetic consumer cases with preconditions, action, observable result and forbidden effects. Verify both the engine and host adapter against the same revision before enabling integration. Never require real submissions to test compatibility. |
| HC-X-008 | MUST update the integration journal at each stage with decision links, contract impact, verification evidence, unresolved gaps and the next check. Distinguish proposed, implemented, verified and released behavior. Publish only verified capabilities as supported. |

See [the acceptance specification](../docs/integration/contract.md) and [decision sources](../docs/adr/0002-contract.md).
