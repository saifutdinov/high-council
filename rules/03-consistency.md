# HC-I — Integrity, uniqueness, concurrency and conflicts

| ID | Rule |
|---|---|
| HC-I-001 | MUST enforce deterministic invariants in code and durable storage, not merely in prompts. |
| HC-I-002 | MUST declare uniqueness scopes and normalization policy per entity type; use atomic constraints or equivalent transactional checks. |
| HC-I-003 | MUST allocate identifiers or reserve exclusive keys before inference where possible. Model-generated candidates remain provisional until committed. |
| HC-I-004 | MUST atomically validate and commit candidates together with idempotency/task status updates. |
| HC-I-005 | MUST validate schema, references, ownership, permissions, business constraints, revision freshness and required semantic consistency. |
| HC-I-006 | MUST distinguish deterministic duplicate/staleness failures from semantic ambiguity and retry only affected work. |
| HC-I-007 | MUST never silently rewrite a committed fact because a newer model output contradicts it. Corrections require explicit versioned decisions and dependent revalidation. |
| HC-I-008 | MUST ensure any semantic validator or Council decision remains subject to hard constraints; model approval cannot override them. |
| HC-I-009 | MUST classify intentional viewpoint differences separately from contradictions in canonical facts. |
| HC-I-010 | MUST quarantine or block unresolved conflicts after bounded retries; never publish them as validated output. |

## Commit path

1. Scheduler reserves work ownership, not necessarily the final candidate value. Numeric identifiers can be allocated deterministically in advance.
2. Context Manager reads relevant committed state/revisions. Worker generates a structured proposal outside a transaction.
3. Validate output schema and scope; perform deterministic checks, then required semantic validation against canonical facts.
4. Begin short transaction; verify lease/fencing token, idempotency key, relevant revisions and storage constraints. Commit candidate and task/item status atomically; publish any corresponding event reliably (e.g. transactional outbox if external delivery is needed).
5. On duplicate candidate, generate replacement for only the failed item. On stale dependency, refresh context and retry. On semantic conflict, send bounded evidence to the Council or quarantine.

Avoid a global lock on world state; use per-entity/pair keys and transaction constraints. A revision token is not a substitute for unique indexes or foreign keys. A stale snapshot may be valid if changed facts are outside the relevant read set.

## Relationship integrity pattern

For an undirected relationship pair, use ordered canonical IDs `(min(a,b), max(a,b))` as a unique key within the declared scope. Different relationship kinds/time periods may be separate only when the domain explicitly defines them. Directed perceptions are separate properties/records keyed by pair, direction and relevant version/time. Objective events should reference stable event IDs rather than competing prose descriptions.

## Conflict classification

| Class | Default behavior |
|---|---|
| Schema / missing required fields | Repair or regenerate bounded times |
| Duplicate / reserved key | Allocate a new allowed key or regenerate the conflicting item |
| Stale facts / lost lease | Discard stale attempt, rebuild context if eligible |
| Missing dependency | Wait or block, do not fabricate entity references |
| Canonical fact contradiction | Reject; Council if a legitimate correction is requested |
| Subjective difference / intentional concealment | Accept if domain visibility and consistency checks pass |
| Unresolved semantic ambiguity | Escalate, then quarantine/block on exhaustion |

Semantic checks improve consistency but cannot guarantee absence of all contradictions. Prefer typed facts and explicit domain invariants. Log validator version, evidence references, outcome and any override decision, without leaking private content.
