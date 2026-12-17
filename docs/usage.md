# Usage notes

Per-feature contracts, in the order they were added.

### Durable cancellation and schema 4

**Before opening a schema 1, 2 or 3 file, stop writers and back up the closed database.** Opening it upgrades it to schema 4 in place. Older clients require the original backup. For durable runs, cancelling the context passed to `Execute` or letting its deadline expire permanently cancels unfinished work. Keep this context independent of short-lived HTTP requests. Use zero admission to pause. Use `Run.Cancel` for explicit cancellation, `Database.Resume` for a fresh snapshot and `Run.AttemptHistory` for recorded outcomes. See [ADR 0005](adr/0005-outcomes.md).

### Actor visibility (Plan.Version 2)

Use keyed Task literals. Set Actor on every task and use At for the simulation tick. Only direct dependencies at or before that tick with the same actor or explicitly marked Public reach Domain.Context. All dependencies must still commit first. Check required inputs and safe publication in the domain adapter. Version 1 retains adapter-defined visibility. Back up the closed database before switching. See [ADR 0006](adr/0006-visibility.md).

### Council decision log

Use OpenDatabaseWithCouncil with explicit run-wide read and write permissions. OpenDatabase keeps the log disabled. Save a host-approved Decision with Run.RecordDecision. After Database.Resume call Run.Decisions to recover the records in commit order. Reuse the same decision ID and content after an uncertain acknowledgement. The log does not modify the plan or enter worker prompts. See [ADR 0007](adr/0007-decisions.md).

### Result provenance (Plan.Version 3)

Use keyed Plan literals with Database.Create. Set Validator to your stable VersionedDomain.ValidatorVersion() and optionally map task IDs to Council decision IDs in DecisionIDs. Version 2 visibility still applies. If Execute returns ErrDecisionMissing, record the required decision and retry. Run.Provenance returns the committed evidence after Resume. It requires access to the task, referenced facts and any linked Council log. Back up the closed database before upgrading. See [ADR 0008](adr/0008-provenance.md).

### Bounded retries (Plan.Version 4)

Use the version 3 requirements and set Retry.Initial, Retry.MaxDelay and Retry.MaxElapsed. The last duration starts at the first lease of each task and includes downtime. Each Generate call must make one attempt and honor cancellation. Wrap temporary provider errors with ErrTransient. Other provider errors are terminal unless the call times out. Execute owns retries. Do not retry at the host or transport layer. See [ADR 0009](adr/0009-retries.md).

### World-wide keys and roster adapter (Plan.Version 5)

Version 5 requires a KeyedDomain and all v4 settings. Its keys replace full-value uniqueness. Schema 4 adds unique_keys. **Existing facts do not receive keys automatically.** Use a fresh world for v5 guarantees. Do not mix unkeyed writers with keyed ones in the same namespace.

The local [loudcrowd adapter](../adapter/loudcrowd/adapter.go) builds a roster from trusted department IDs, stable positive personnel positions and explicit pairs. Call loudcrowd.Build with a base plan (empty Tasks, Version and Validator), then Database.Create and Run.Execute with the returned domain. MaxTasks bounds input rows before pair deduplication. Rebuild the same adapter when resuming. Use a distinct company ID for each company. New runs in the same world must use free scopes. This adapter does not import historical employees or connect to a live host. See [ADR 0010](adr/0010-unique-keys.md).

The roster may also declare events, directed views and survey attempts. Respondents then act under their own identity, views and answers stay private, and the plan uses validator `loudcrowd/roster/v2/<roster hash>`. See [ADR 0026](adr/0026-survey-roster.md).

### Monitored admission

Use Run.ExecuteMonitored with a trusted Monitor. Set Required to the union of critical signals, for example CPU | Memory | Thermal. Populate Available only for current measurements. Report unsafe readings through PressureSignals. Keep providing numeric constraints in Sample.Resources and a measured Rates profile. The signal masks do not replace either. Increasing Window identifies a new observation interval. Mark Stable only after cooldown. Following a safety pause, resume the same Run with a fresh stable window. A newly opened Run has no prior monitor history.

Read Run.Admission concurrently for the last local decision. A zero worker limit can report missing_signal, pressure, stale_window, recovery, control, slots, context, telemetry, profile, resource or policy. Missing and Pressure identify affected signals. The limit is not an inference measurement. With a single shared slot, set Control to zero and assert ControlPending while a control request needs priority. The host still executes control calls. See [ADR 0011](adr/0011-admission.md).

### Memory admission from host readings

Require Memory in Monitor.Required. Start each observation without old memory resources and call WithDarwinMemory or WithLinuxMemory on it. Use bytes throughout. Set Known only for measured samples. On unified memory pass a single combined peak profile. On Linux supply all finite cgroup limits, including ancestors. A nil slice means unknown quotas. An empty non-nil slice means confirmed absence of finite limits. The host supplies readings and peak profiles. See [ADR 0012](adr/0012-memory.md).

### Native memory sources

Read memory outside the dispatcher. On macOS call ReadDarwinMemory(ctx) and pass its result to WithDarwinMemory. It uses fixed sysctl and vm_stat commands with a shared two-second timeout. Available counts only free pages. To check a Mac that permits those commands, run `HC_TEST_DARWIN_MEMORY=1 go test -count=1 -run '^TestDarwinNative$' .`.

On Linux pass the trusted local inference PID to ReadLinuxMemory(pid), then pass both results to WithLinuxMemory. Run from a host with a fully visible cgroup v2 hierarchy at /sys/fs/cgroup. Nonstandard mounts, mixed hierarchies and missing files are unsupported. The host must verify PID identity and freshness. These readers leave Engine at zero and do not estimate reclaimable Darwin caches or the model's resident share.

Handle errors and publish the returned unknown reading immediately. Require Memory in ExecuteMonitored. Do not retain a previous successful reading on failure. See [ADR 0013](adr/0013-memory-sources.md).

### CPU budget

Call Observation.WithCPU once per fresh sample and require CPU in ExecuteMonitored. The trusted monitor supplies the number of logical CPUs accessible to inference after affinity and cpuset restrictions. Supply every finite cgroup quota and period in matching units. Pass an empty non-nil slice if no quotas apply and nil if the hierarchy is unknown.

Use millicores (1000 per logical CPU) for Used, Reserve and Peak. Measure other work separately on the accessible CPUs and within each quota. Mark Known only with current capacity and load data. Include Council and validators in the measured engine peaks. WithCPU does not poll the OS. See [ADR 0014](adr/0014-cpu.md).

### Native CPU sources

Call ReadDarwinCPU(ctx) or ReadLinuxCPU(ctx, pid) outside the dispatcher. Both report total busy time as an upper estimate of competing work. Passing this directly to WithCPU can count running engine work twice and reduce throughput. Pass an empty non-nil quota slice on a verified unrestricted Mac. On Linux pass the returned slice unchanged. On error publish the unknown reading immediately and require CPU in the monitor.

Darwin uses sysctl and the second top report with no process list. Run `HC_TEST_DARWIN_CPU=1 go test -count=1 -run '^TestDarwinCPUNative$' .` on a Mac with permission. Linux requires a trusted local inference PID, a fully visible cgroup v2 CPU hierarchy and a stable set of threads with identical CPU masks and group membership. The host verifies process identity and discards stale readings. Neither source starts inference. See [ADR 0015](adr/0015-cpu-sources.md).

### Swap activity

Poll ReadSwap(ctx) outside the dispatcher on Darwin or Linux. Require Swap in ExecuteMonitored. On a fresh observation call WithSwap(previous, current), then keep current as the next baseline even on error. Report errors to the host. Use consecutive readings from the same host boot and discard stale windows. The first reading alone cannot establish activity.

Any increase in either counter pauses new dispatch. A reset makes that window unknown. Recovery requires a fresh stable window without transfers. No swap space is added to memory capacity. Run `HC_TEST_SWAP=1 go test -count=1 -run '^TestSwapNative$' .` for a native check. See [ADR 0016](adr/0016-swap.md).

### Disk capacity

Require Disk in ExecuteMonitored and call WithDisk once per fresh observation with every applicable storage constraint. Use bytes available to the writing process. Combine concurrent writes to the same volume, including temporary files, database journals and control work. Peak is additional growth from the current snapshot. Set a positive absolute reserve for each volume. The default ceiling is 90%.

An empty or incomplete set of readings leaves Disk unknown. Report IO pressure independently. The host supplies readings and must account for quotas. See [ADR 0017](adr/0017-disk.md).

### Native disk capacity

On Darwin and Linux, call ReadDisk(path) outside the dispatcher for an existing path selected by the trusted host. For a future file, use its existing parent on the target filesystem. Set Reserve, Ceiling and Peak on the returned DiskBudget. On error report the failure and include the returned unknown budget in WithDisk. Require Disk in ExecuteMonitored.

The result describes filesystem capacity at sampling time. The host checks write access, accounts for additional quotas and refreshes the sample. A read-only mount reports zero available bytes. Run `go test -count=1 -run '^TestDisk' .` for the native tests. See [ADR 0018](adr/0018-disk-source.md).

### I/O pressure

Require IO in ExecuteMonitored and pass two consecutive IOCounters from the same scope to WithIO on a fresh observation. StallMicros counts cumulative microseconds during which at least one task was waiting for I/O. Count overlapping waits once. The host chooses a threshold in parts per thousand and supplies fresh samples. For example, 100 pauses dispatch at 100 ms of waiting per second. There is no default threshold.

Use a zero timestamp for unavailable readings. Discard the baseline when the source changes. Disk capacity is independent. See [ADR 0019](adr/0019-io.md).

### Native I/O pressure

On Linux with PSI, call ReadIO outside the dispatcher for system-wide readings from /proc/pressure/io. Feed consecutive results to WithIO. Report errors and replace the previous baseline even on failure. Run `HC_TEST_IO=1 go test -count=1 -run '^TestIONative$' .` to check availability.

Darwin returns errors.ErrUnsupported and an unknown reading. If IO is required, provide a compatible external monitor or expect admission to pause. See [ADR 0020](adr/0020-io-source.md).

### Thermal pressure

Require Thermal in ExecuteMonitored. Call WithThermal once per fresh observation with a state for every required sensor. The trusted host maps device-specific warnings to ThermalHot, safe readings to ThermalNormal and stale or missing readings to ThermalUnknown. A warning pauses dispatch even with incomplete data. Resume with a new stable window after all sources return to normal. See [ADR 0021](adr/0021-thermal.md).

### Native thermal state

On macOS call ReadThermal(ctx) outside the dispatcher and pass the result to WithThermal, including ThermalUnknown on error. Serious and critical states pause dispatch. Other platforms return errors.ErrUnsupported. Run `HC_TEST_THERMAL=1 go test -count=1 -run '^TestThermalNative$' .` for a native check. See [ADR 0022](adr/0022-thermal-source.md).

### Ollama provider

Create `ollama.New(ollama.Config{URL: "http://127.0.0.1:11434", Model: ..., NumCtx: ..., NumPredict: ...})` and pass it to Run.Execute. Only loopback servers and locally served models are accepted. Choose NumCtx deliberately: a value different from the loaded model reloads it for every client. Covered by fake-server tests, not yet by live inference. See [ADR 0023](adr/0023-ollama-provider.md).
