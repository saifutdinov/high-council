# HC-LC — loud-crowd domain adapter (v0.1)

This file defines first-integration requirements, not the existing database schema. Inspect the repository and map concepts to actual models before coding. High Council core must not import or assume these HR concepts.

## Generation graph

World lore -> company lore and timeline -> department identities and structure -> employee identities/personality -> shared events -> relationship facts and directed perceptions -> survey answers -> final consistency checks. Independent companies, departments, entity batches, pairs and answers may run concurrently as soon as their own prerequisites commit. Generate department hierarchies in dependency order; use a declared plan to reserve names/IDs where feasible. Do not impose unnecessary global stage barriers.

| ID | Rule |
|---|---|
| HC-LC-001 | MUST enforce unique normalized employee full names within a company (synthetic dataset rule), and unique personnel numbers within a company. Repeated first names alone need not be forbidden. |
| HC-LC-002 | MUST enforce unique normalized department names within a company unless explicitly revised by the user; department IDs and parent links must be valid and acyclic. |
| HC-LC-003 | MUST allocate personnel numbers deterministically, not rely on LLM randomness. |
| HC-LC-004 | MUST maintain one canonical relationship per unordered employee pair within the company/scenario. No self-pair. Directed perceptions are represented separately within that relationship. |
| HC-LC-005 | MUST represent shared events and objective relationship facts canonically; contradictory claims about the same objective event cannot both be committed. |
| HC-LC-006 | MUST allow asymmetric feelings, mistaken beliefs, hidden motives, deliberate concealment and public/private divergence when consistent with character and story. |
| HC-LC-007 | MUST generate a survey answer with question, answer choices, respondent, target when applicable, relevant relationship, company/department context and permitted actor memory. |
| HC-LC-008 | MUST return valid option IDs for closed questions; respect single/multiple choice and domain rules. Text responses must satisfy declared constraints. |
| HC-LC-009 | MUST not expose the target's private feelings to the respondent unless there is a canonical disclosure/knowledge event or explicit scenario permission. |
| HC-LC-010 | MUST store response uniqueness/idempotency under the actual survey attempt and question/target identity; legitimate repeated surveys are distinct attempts. |
| HC-LC-011 | MUST keep survey reports separate from canonical objective truth; a respondent's statement does not rewrite company lore or relationships. |
| HC-LC-012 | MUST generate relationships only for declared pairs or domain-defined graph policy. Do not assume an all-to-all graph; estimate pair count and cost first. |

## Shared registry examples

- `UNIQUE(company_id, normalized_full_name)` and `UNIQUE(company_id, personnel_number)` for generated employees.
- `UNIQUE(company_id, normalized_department_name)` for departments.
- `UNIQUE(company_id, employee_low_id, employee_high_id)` with `employee_low_id < employee_high_id` and same-company referential integrity for relationships.
- Define normalization (Unicode normalization, whitespace, case; domain locale) once; decide whether accents, aliases or name variants are equivalent. Do not assume fuzzy similarity means duplication.
- Names generated in parallel are candidates until atomic insertion. If two workers produce the same name, only the winner commits; regenerate the losing item. Reserve planned department names or IDs similarly. Do not hold database locks during inference.

These are example logical constraints. Adapt physical keys to world/tenant/scenario scope and existing schema; document scope decisions before migration.

## Relationship example

Canonical event E-101: A and B finished project P; its recorded outcome was successful. A trusts B (0.85); B distrusts A (0.20) because B believes A claimed credit unfairly. B hides resentment in public. The different feelings are valid; generating a second competing relationship or asserting project P failed as an objective fact is not valid. A's answer context must not contain B's hidden belief unless A knows it. A negative subjective evaluation of the same event remains permitted.

## Survey example

Question: 'How much do you trust this colleague?' Options: `fully`, `rather_yes`, `neutral`, `rather_no`, `not_at_all`. Respondent B, target A, B's perception/trust and known shared history are included. Company and department lore, survey confidentiality and B's perceived anonymity can affect the response. A superficially positive response despite low private trust is plausible if B fears consequences. Store selected option and optional authorized rationale separately; do not alter objective facts. If one survey session has multiple related questions, preserve respondent-local continuity or dependency ordering where necessary; independent respondents can run concurrently.

## Acceptance scenarios

Four concurrent employee workers produce identical name candidates: exactly one commits, others regenerate. No repeated personnel numbers. Two workers attempt A-B and B-A: at most one canonical relationship commits. Contradictory objective event is rejected or escalated; opposite directed feelings pass. A worker answering as A receives no B-private context. Retrying an answer after an acknowledgement loss does not duplicate it. Changing a relevant canonical event invalidates only dependent stale work.
