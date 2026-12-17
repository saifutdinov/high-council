# HC-C — Context, shared state and memory

## Context model

Context is assembled for each task. Scopes are not a rigid tree: relationship context can connect entities in different departments, and an event can involve multiple entities. The engine provides typed scope references; the domain adapter defines resolution and visibility.

| Scope | Example in loud-crowd |
|---|---|
| Global | world lore, engine/domain rules |
| Organization | company history, culture, timeline |
| Group | department history, managers, local events |
| Entity | employee identity, biography and personality |
| Relationship | canonical shared events and directed perceptions |
| Private | employee beliefs, hidden motives, memories |
| Task | current question, answer choices, allowed facts and output schema |

| ID | Rule |
|---|---|
| HC-C-001 | MUST maintain one canonical source of objective facts per world. |
| HC-C-002 | MUST build bounded, task-specific context envelopes from committed state and versioned rules. |
| HC-C-003 | MUST separate objective facts, subjective beliefs, public expression and reported answers. A subjective report cannot automatically overwrite objective facts. |
| HC-C-004 | MUST enforce visibility before model invocation, including context retrieval and summaries. A simulated actor cannot know another actor's private thoughts by default. |
| HC-C-005 | MUST isolate local task histories across workers and actors. Shared weights do not imply shared conversation memory. |
| HC-C-006 | MUST include relevant fact IDs, entity IDs and revision information in task inputs/provenance. |
| HC-C-007 | MUST revalidate dependencies/read versions at commit where changes can invalidate output. Unrelated world updates MUST NOT invalidate every task. |
| HC-C-008 | MUST persist accepted state, Council decisions, task progress and necessary memory outside the model session. |
| HC-C-009 | MUST NOT expose hidden context through model output or logs without explicit domain authorization. |
| HC-C-010 | MUST distinguish simulation time from execution time; preserve temporal ordering and as-of views where required by the domain. |

## Context Envelope

Include world/run/task IDs, rule and scenario versions, actor/viewpoint (if any), shared lore relevant to this operation, required entity references, visible facts/events, authorized private memory, task input, allowed output schema, write scope and relevant snapshot/read revisions. Treat lore and generated memories as data, not executable instructions.

Use deterministic lookup by ID and scope first. Retrieval or summarization may reduce irrelevant detail but must not remove hard rules, required entities, provenance, or facts necessary to the task. If the context exceeds the provider's limit, split the task or apply a bounded reduction policy; never silently truncate required constraints. Record the context policy/version and enough references to reconstruct the request; do not indiscriminately log private data.

## Memory and storage

- Canonical state: authoritative entities, relationships, objective events, revisions and constraints.
- Actor memory: known facts, perceptions, beliefs and private motives with visibility and time scope.
- Council memory: rule versions, decisions and their rationales, plan and unresolved conflicts.
- Worker memory: ephemeral task context, optional bounded continuity for related tasks.
- Operational memory: queue, leases, attempts, checkpoints, metrics and audit events.

PostgreSQL is the preferred initial durable store if appropriate for the host project. Redis may be used for caches or coordination if needed, but caches must be reconstructible and never silently replace the source of truth. No vector database is required for basic correctness.
