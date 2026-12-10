
## Why continuous streaming is ~0.14× (cost breakdown, 2026-12-10)

Measured headless on this workstation, 6s virtual each, current HEAD
(`a6ea608` + the two commits after the audit section above):

| Workload | Wall | Speed |
|---|---|---|
| navwx continuous (`touch-lcd4`, `build/navwx.elf`) | 42.2s | 0.142× |
| C demo `lcd4` (`firmware/c/build/lcd4.elf`) | 50.2s | 0.12× |

1.0× means 150M virtual cycles per wall second ≈ **6.7ns/cycle**
budget. Measured is ~47ns/cycle (900M cycles in 42s) — a ~7× gap.
Where it goes, in order (estimates from code inspection + sampling;
see profiling notes below):

1. **Per-cycle PIO ticking dominates.** Both the busy path
   (`Chip.Step` → `tickPeripherals` → `pioBlock.tickWithInputs`) and
   the idle-skip bulk path (`advancePIO` per-cycle loop since
   `22babf7`) call `tickWithInputs` once per system cycle per active
   block. Per virtual second that is ~150M calls × 2 blocks, each
   doing `pioInputLevels()` + `syncInputs` (when unsettled) + a
   `tick()` call per SM (~4 SMs): on the order of 10^8–10^9 calls/s
   at ~10–20ns each. The hsync SM (div 4.69) pulses only every ~5
   cycles but is still *called* every cycle; rgb_de/vsync/color
   (div 1) are called every cycle and mostly evaluate
   `stallBlocked()` + `clockTick()`. This is the bulk of the 47ns.
2. **`pioInputLevels()` recomputation.** Called per block per cycle.
   The stable-cache check is 11 field compares; during active video
   `Out` changes every pixel (~9 cycles), so the full `padView` +
   levels recompute runs on most cycles. With a busy PWM slice (C
   demo backlight) `pioInputStable()` is permanently false (see
   audit §1) and the `pwmPins` override loop runs every call.
3. **LCD capture + pin writes.** Per PCLK edge (16M/s virtual):
   `ST7701RGB.onPin` → `capturePixel`. Per pixel: one
   `writePinMaskBulk` (mask check + latch update + changed-bit
   computation) and ~8–16 pin flips' worth of listener filtering
   (now mask-filtered). An order below item 1 but not free.
4. **`dmaBlock.tick()` per busy cycle**: mask walk + `dreq()` per
   active channel (usually one: the streaming channel, mostly
   FIFO-blocked). Small next to item 1.
5. **CPU execution itself** is minor: navwx sleeps ~90% of virtual
   time; busy polls/render are a small fraction. `tickPeripherals`
   fixed ceremony (SysTick checks, timer loop ×2, ADC/SHA/HSTX/USB
   gates) is ~15 branches/cycle — measurable but not dominant.
6. **UI only:** `Framebuffer()` conversion + allocation per
   gen-change poll (now per completed frame; still a 921KiB copy
   per call). Headless numbers above exclude this.

### What was tried and rejected (with data)

Exact multi-cycle horizon skipping in `advancePIO` (audit §1:
jump `k` cycles when every SM is stall-blocked, in delay, or waiting
on its divider; DMA/PWM conditions gate the jump). Implemented,
measured, reverted: **49.8s vs 42.2s baseline (slower)**. Horizon
returned 1 on >95% of cycles because (a) div=1 SMs are runnable
during active video (`minExec==1`), (b) input synchronizers are
unsettled while PCLK toggles, (c) the hsync metronome bounds any
jump to ≤4 cycles even in blanking. Horizon evaluation
(`pioInputLevels()` + DMA dreq scan + per-SM loop) cost more than
the tick calls it saved at those k values. The audit's 3–5×
estimate for this item does not hold for a div=1 color/rgb_de pair
paced by a free-running hsync SM; it may still pay for workloads
whose SMs are mostly stalled div>1 state machines.

### What would actually move it (ranked, accuracy-preserving)

1. **Wake-cycle scheduling instead of per-cycle ticking.** Maintain
   per-SM `nextExecCycle` incrementally (set on stall entry/exit,
   divider/delay writes, resume) and jump idle-skip directly to the
   global minimum wake cycle (plus DMA dreq-ready and PWM next-edge
   bounds). This is audit §1 done with O(1) horizon lookup instead
   of an O(SMs) scan per iteration — the scan is what killed the
   measured attempt. Cross-block pin waits stay exact because the
   minimum is global and recomputed after every stepped cycle.
2. **Incremental `pioInputLevels`.** Maintain a shadow levels mask
   updated in `setOutput`/`setOE`/`writePinMaskBulk`; recompute the
   full pad view only on pull/ISO/OD/IE/external changes. Removes
   both the 11-compare stable check and the per-pixel recompute.
3. **Event-driven PWM** (audit §2): drive `Pins.Out` at compare/wrap
   edges from `pwm.tick()`, delete `LevelOverride`, add
   `pwm.nextAt` consulted by `tickPeripherals`. Helps PWM-busy
   workloads (C demo class) ~1.3×; neutral for navwx.
4. **DMA tick gating** (audit §4.5): track channels blocked on PIO
   TX FIFO full; `dma.tick()` returns until a `popTx` on that SM.
   Helps busy-period costs only.
5. **Cached SM decode fields** (audit §4.4): `txCap`/`rxCap`/
   `pullThresh`/`sidePinMask`/wrap bounds recomputed on
   SHIFTCTRL/EXECCTRL/PINCTRL writes, not per instruction.

### Profiling notes for the next agent

- `-cpuprofile` exists (flushed in `shutdown()` on every exit path);
  it is the primary profiling tool here since `gdb` attach is blocked
  on this host (`ptrace_scope=1`). Example:
  `rp2350sim -board touch-lcd4 -fw <elf> -seconds 6 -quiet -cpuprofile /tmp/lcd4.prof`,
  then `go tool pprof -top -nodecount=30 rp2350sim /tmp/lcd4.prof`.
  (2026-12-10 profile: ~95% of samples under `tickPeripherals` via
  `Step`; the idle-skip path never runs while DMA/PWM are busy.)
- Benchmark: `date +%s%N` around
  `rp2350sim -board touch-lcd4 -fw <elf> -seconds 6` (headless, no
  UI), same elf, same machine, report wall/virtual per change.
  Expected per-change deltas are a few % — run each 2–3× and take
  the median; thermal/noise on this workstation is ~±3%.
- Correctness net: `go test ./internal/rp2350/` (PIO conformance
  corpus is the accuracy gate), `go test ./internal/devices/`, and
  the navwx scenarios (`task sim`, `sim:lossy`, `sim:tap`, `ui:png`
  in `~/dev/rp23504pexp`) plus the C demo pattern at 6s+ (no drift:
  checkerboard corners must stay registered with the gradient).
- Any new cached per-SM/per-pin state must be snapshot/restored
  (see `pioPinsMask` in `snapshot.go` for the pattern) or rebuilt
  on restore.
