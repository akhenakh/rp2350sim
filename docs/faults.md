# Fault injection and the trap oracle

`rp2350sim` has two deterministic, CPU-level test aids for failure-path
testing:

- **Fault injection** deliberately disturbs a chosen instruction execution:
  skip it, corrupt a register or opcode, or skew the PC/fetch address.
- **Trap/sentinel oracle** asserts that a chosen instruction address is never
  reached, such as the end of a NOP sled or a guard placed after protected
  code.

Both are virtual-cycle deterministic and cheap enough to leave out of normal
runs until configured. They work from the CLI, board YAML, scripted scenarios
and the UI/MCP when the selected board declares them or a scenario arms them.

## Choosing the right tool

| Goal | Use |
|---|---|
| Exercise a recovery path after a skipped/corrupted instruction | fault injection |
| Corrupt a value before or after one instruction reaches a register | register fault |
| Test decoder behavior on an invalid instruction | `opcode-bitflip` |
| Test PC-relative or fetch-path behavior | `pc-skew` / `fetch-skew` |
| Assert control never reaches a guard address | trap/sentinel oracle |

## Quick start

Fault a symbol on its second execution, corrupting `r3` after it runs:

```sh
rp2350sim -fw firmware.elf -seconds 1 \
  -fault pc=main.worker,kind=reg-bitflip,reg=r3,bit=7,when=after,nth=2 \
  -summary-file run.json
```

Skip a function call on its first execution:

```sh
rp2350sim -fw firmware.elf -seconds 1 \
  -fault pc=main.verify,kind=skip \
  -summary-file run.json
```

Arm a sentinel and fail the run if execution reaches it:

```sh
rp2350sim -fw app.elf -seconds 1 \
  -trap pc=main.worker_sled_end,label=worker_guard \
  -trap 0x10000200 \
  -summary-file trap.json
```

A trap hit ends the process with exit code **7** (see
[Logs, summary and exit codes](#logs-summary-and-exit-codes)).

## Where faults and traps can be declared

All sources resolve symbols against the loaded ELF when available and accept a
hex address when there are no debug symbols.

| Where | Fault | Trap | Notes |
|---|---|---|---|
| CLI | repeatable `-fault SPEC` | repeatable `-trap SPEC` | installed before the run; invalid spec/symbol exits 2 |
| Board YAML | `faults:` list | `traps:` list | installed on a fresh board boot; combined with CLI triggers; validated by `-check-boards` structurally |
| Scenario step | `fault: {...}` or `fault: pc=...,kind=...` | `trap: {...}` or `trap: pc=...,core=...,label=...` | armed when the step runs; symbol/spec errors fail the scenario with exit 6 |
| `-do` action | `fault:key=value,...` | `trap:key=value,...` | same as a scenario step |
| MCP | board `faults:` only | board `traps:` only | inspect state through `sim_status.trapped`, `sim_status.trap_hit` and `sim_status.faults` |

Board faults and traps use the same field names as the CLI forms. A board
selected with `faults:`/`traps:` installs them before the firmware starts; if a
board is selected before firmware is loaded, symbol resolution waits for the
image. CLI triggers are added on top of board triggers, so the combined plan is
validated as one set.

Scenario `fault:` and `trap:` steps arm at the moment the step executes. Their
`nth` count starts from zero then, so target a PC the firmware reaches **after**
the step. An unresolved symbol, invalid spec or duplicate `(core, pc, nth)` /
overlapping trap address fails the scenario (exit 6) instead of continuing.
The UI Recorder can emit these steps, and the board editor preserves them in
`scenarios:`.

## Fault injection

### Trigger fields

The CLI form is a comma-separated `key=value` list:

```text
-fault pc=ADDR|SYMBOL,kind=KIND[,core=0|1][,nth=N][,reg=rN][,bit=B][,when=before|after][,skew=BYTES][,window=N]
```

| field | required | meaning |
|---|---|---|
| `pc` | yes | instruction address (`0x...` hex) or ELF symbol; must be halfword-aligned |
| `kind` | yes | `skip`, `reg-zero`, `reg-ones`, `reg-bitflip`, `opcode-bitflip`, `pc-skew`, `fetch-skew` |
| `core` | no | `0` (default) or `1` |
| `nth` | no | 1-based executed occurrence of `pc` (default `1`) |
| `reg` | register faults | `r0`..`r14`; required for `reg-zero`, `reg-ones`, `reg-bitflip`; `r15` and FPU registers are not supported |
| `bit` | bit-flip faults | `0`..`31`; required for `reg-bitflip` and `opcode-bitflip` |
| `when` | no | `before` (default) or `after`; only valid for register faults |
| `skew` | skew faults | even nonzero signed byte offset in `-4096..4096`; required for `pc-skew` / `fetch-skew` |
| `window` | no | positive burst length for `skip` / `opcode-bitflip` (default `1`) |

`when=after` is rejected for `skip`, `opcode-bitflip`, `pc-skew` and
`fetch-skew`; `reg`/`bit`/`skew` fields are rejected on kinds that do not use
them, and `window>1` is rejected outside `skip`/`opcode-bitflip`. Repeating
the same trigger fields is an error. For YAML, a fault entry is a mapping of
these fields; `pc` may be a symbol or a string/integer address. The compact
key=value form is also accepted in scenario steps and `-do`.

### Fault kinds and semantics

Faults are evaluated at an executed instruction boundary, after instruction
fetch and after any IT-block condition has passed. `nth` counts only instructions
that actually execute on the targeted core; sleeping/parked cores, idle
fast-forward and fused scanline execution do not advance the count or trigger
faults. All effects are **architectural determinism models**, not electrical
glitches or a pipeline model: there is no in-flight instruction queue,
pipeline-stage correction or sub-cycle jitter.

| kind | effect |
|---|---|
| `skip` | Suppresses the instruction's side effects. PC advances by the original instruction width (2 or 4 bytes), IT state advances normally and one cycle is consumed. |
| `reg-zero` | Writes `0x00000000` to `reg`. |
| `reg-ones` | Writes `0xFFFFFFFF` to `reg`. |
| `reg-bitflip` | XORs `1 << bit` in `reg`. |
| `opcode-bitflip` | XORs one bit of the fetched instruction encoding for this execution only. Does not modify predecode cache or memory; the next execution fetches the intact instruction. |
| `pc-skew` | Fetches the instruction bytes at the real PC but executes the instruction as if it were located at `pc+skew`, shifting PC-relative operands and branch targets by `skew` while keeping the opcode offset. An unchanged sequential fallthrough resumes at the real next instruction; a taken branch whose target happens to equal the sequential address is kept. Call link addresses (`BL`/`BLX`), `SVC` return frames and `StackFault` frames use the real instruction stream so the one-shot skew does not permanently relocate the return path. |
| `fetch-skew` | Fetches and executes from `pc+skew`, adopting that instruction's width and continuing the instruction stream from the fetched address. Target execute permission is checked as an instruction fetch (`IACCVIOL` on denial, never a data-read `DACCVIOL`); instruction tracing reports the skewed target actually executed. |

For register faults, `when=before` corrupts the value the instruction consumes;
`when=after` corrupts the value it produces. A register write to SP keeps the
banked MSP/PSP copy in sync. For `opcode-bitflip`, bits `0..15` select the
first halfword and bits `16..31` select the second halfword of a 32-bit
instruction (bit `16..31` is a no-op on a 16-bit instruction). If a flip changes
the first halfword's width, the decoder follows the corrupted width, fetching a
second halfword when a 16-bit instruction becomes 32-bit. A corrupted opcode
that becomes `UDF`, invalid or unimplemented halts the core with its diagnostic
reason and exit code 3 rather than entering a UsageFault handler; inspect
`halted`/`halt_reason` in the summary. Register and skip faults do not have this
limitation.

### Windows

`window=N` is available only for `skip` and `opcode-bitflip`. It applies the
same skip or bit-flip to the trigger instruction and the next `N-1`
instructions that execute on that core and pass their IT condition. For a
windowed trigger, the trigger instruction is `window_index=1`. Each affected
instruction emits its own `fault injected` event with `window` and
`window_index`; other plan triggers are not evaluated while a window is active.
An exception entry or return cancels the remaining burst, so it never leaks
into a handler or resumed context. A snapshot taken mid-window preserves the
remaining burst.

### Duplicate and collision rules

On one core, two triggers may not share the same `(pc, nth)` pair. Duplicate
literal addresses and duplicate `(core, pc, nth)` specs fail configuration
with exit 2; scenario steps and restored-plan additions also reject a trigger
that would collide on the same execution as an existing pending trigger. Two
cores may have independent triggers at the same address because each core owns
its own plan. Traps use their own duplicate rule: the same PC may be watched
on core 0 and core 1 separately, but a duplicate overlapping `(pc, core-or-both)`
entry is rejected.

### Snapshots

Fault plans are part of the chip snapshot: triggers, `seen` counters, `fired`
bits and an active skip/opcode window burst are saved and restored, so a
resumed run continues the plan exactly where it stopped. Adding `-fault` during
`-snapshot-load` appends the new CLI triggers to the restored plan while
preserving the existing counters/progress; duplicates or future collisions fail
with exit 2. See [snapshot.md](snapshot.md).

### Logs, summary and exit codes

Each configured trigger logs a `fault configured` record with its core, PC,
kind, occurrence (`nth`) and the applicable `reg`/`when`/`bit`/`skew`/`window`
fields. Each firing logs `fault injected` with core, PC, kind, occurrence,
virtual cycle and old/new values; register faults include `reg`, `when`, `from`
and `to`; bit flips include `bit` and old/new opcode fields; skew faults include
`skew` and `exec_pc`; windowed bursts include `window` and `window_index`.
Scenario `fault:` steps log when they arm a trigger.

`-summary-file` always includes a `faults` array when triggers were configured.
Each entry contains:

- `core`, `pc`, `kind`, `nth`
- `seen` (executed occurrences observed), `fired` (whether the trigger fired)
- as applicable: `reg`, `bit`, `when`, `skew`, `window`

The summary is deterministic for the same firmware, specs and input. In JSON,
`pc` and (when present) `reg`/`bit`/`skew`/`window` are numeric. A trap hit
appears separately as `trapped: true` and `traps` entries (below).

| exit code | meaning |
|---|---|
| `2` | invalid CLI/board fault spec or symbol resolution failure |
| `3` | a core halted, including a halt caused by a corrupted opcode |
| `6` | a scenario/`-do` script error, including a bad or colliding fault/trap step |
| `7` | a trap/sentinel address was reached |

## Trap/sentinel oracle

A trap is an instruction address that normal firmware should never reach, such
as the end of a NOP sled after a protected function. Traps are checked at the
instruction boundary **before fetch**, before debugger handling and before any
instruction side effect.

### Trap fields

CLI forms (`-trap` is repeatable):

| form | meaning |
|---|---|
| `-trap ADDR\|SYMBOL` | shorthand for `pc=ADDR\|SYMBOL` watching both cores |
| `-trap pc=ADDR\|SYMBOL[,core=0\|1][,label=NAME]` | explicit sentinel; `core` omitted watches both cores |

YAML and scenario entries use `pc` plus optional `core` and `label`. A board
`traps:` entry may be a bare symbol/address scalar or a mapping:

```yaml
traps:
  - main.worker_sled_end                 # both cores, label defaults to the pc text
  - { pc: 0x10000200, core: 1, label: core1_guard }
```

| field | required | meaning |
|---|---|---|
| `pc` | yes | instruction address or ELF symbol; must be halfword-aligned |
| `core` | no | `0` or `1`; omit (or `any`/`all`/`both`/`*` in key=value form) to watch both cores |
| `label` | no | name reported in logs and summary; defaults to the pc text |

On a board, traps are installed at boot and stay armed across resets of the
board run. In a scenario, a `trap:` step adds its sentinel when the step runs.
An unresolved symbol, invalid address or duplicate overlapping trap fails the
scenario or board load instead of silently continuing.

### Behavior, logs and summary

Reaching an armed trap PC stops both cores immediately and ends the run with
exit code `7`, even when `-allow-halt` or `-continue-after-halt` is set. Each
configured trap logs `trap configured`; a hit logs `trap hit` with core, PC,
label and virtual cycle. `-summary-file` adds:

```json
{
  "trapped": true,
  "traps": [
    {
      "pc": 268435968,
      "label": "worker_guard",
      "hit": true,
      "hit_core": 0,
      "hit_cycle": 1234567
    }
  ]
}
```

`core` is omitted when a trap watches both cores. `trapped` and the matching
`traps` entry are also exposed through MCP `sim_status`/`sim_run_for` as
`trapped` and `trap_hit` (`{core, pc, cycle, label}`), and configured faults
appear there in `faults` with `core`, `pc`, `kind`, `nth`, `seen`, `fired` and
any `reg`/`bit`/`when`/`skew`/`window` fields. See [mcp.md](mcp.md).

Traps are host-side configuration and are not stored in chip snapshots.
Board/CLI traps are reapplied around `-snapshot-load`, and scenario `trap:`
steps re-arm when the scenario replays. A trap hit itself is cleared by reset
and restore.

## Examples

### Scenario: fault a recovery path later in the run

```yaml
boards:
  - id: fault-lab
    name: Fault-recovery lab
    faults:
      - { pc: main.worker, kind: reg-bitflip, reg: r3, bit: 7, when: after, nth: 2 }
    scenarios:
      - name: counter-recovery
        steps:
          - wait_console: "ready"
          - fault: { pc: main.verify, kind: opcode-bitflip, bit: 4, nth: 5 }
          - wait: 100ms
          - assert_console: "recovered"
```

Run it with:

```sh
rp2350sim -boards fault-lab.yaml -board fault-lab -fw build/app.elf \
  -scenario counter-recovery -seconds 2 -summary-file run.json
```

### Scenario: arm a guard after a milestone

```yaml
- wait_console: "ready"
- trap: { pc: main.commit_sled_end, core: 0, label: commit_guard }
- wait: 100ms
```

### Combining CLI and board triggers

```sh
rp2350sim -boards boards.yaml -board fault-lab -fw app.elf \
  -fault pc=main.worker,kind=reg-zero,reg=r0,when=after \
  -fault pc=main.worker,kind=opcode-bitflip,bit=4,nth=5 \
  -trap pc=main.sled_end,label=guard \
  -summary-file run.json
```

`-check-boards` validates board YAML structure (including fault/trap field
syntax); symbol resolution happens when the firmware is loaded.

## Limits and non-goals

- Fault injection is a CPU-level architectural effect model, not electrical or
  cycle-accurate glitch injection. `pc-skew`, `fetch-skew` and `window` are
  explicit synthetic abstractions for wrong-PC/fetch and multi-instruction
  disturbances; they are not a pipeline model.
- Persistent memory/peripheral bit flips, FPU/PC-register corruption, random
  fault campaigns and sub-cycle timing jitter are outside this interface.
- Traps are checked on instruction execution boundaries, not on speculative
  fetches or data reads, and are not serialized in snapshots.
- With no triggers configured, normal runs pay only a nil/empty-plan check on
  the CPU fast path and no trap-list scan.
