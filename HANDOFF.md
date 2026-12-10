# Handoff: PIO streaming accuracy & performance (from the navwx app)

Context: `~/dev/rp23504pexp` is a TinyGo receiver app (Waveshare
RP2350-Touch-LCD-4 + nRF24L01+ RX-only) developed against this
simulator and validated on real hardware. The firmware now uses a
plain continuous PIO+DMA streaming design (hsync/vsync SMs on PIO1,
rgb_de/rgb SMs on PIO2, DMA IRQ restart — close to the C demo in
`firmware/c/lcd4`), identical on simulator and hardware. All remaining
issues below are sim-side. **Please fix in the sim, not by asking for
firmware workarounds** — the firmware should behave exactly as it
would on hardware.

Local state: this repo is 1 commit ahead of origin
(`22babf7 pio: execute enabled SMs during idle-skip advance`, see §1).
That commit is ready to push; everything else below is unimplemented
sim work.

## 1. Idle-skip froze PIO SMs (fixed locally, needs push) — commit `22babf7`

`Chip.advancePIO` (idle-skip bulk advance) used to advance only SM
dividers (`advanceClock`), never executing instructions. Any firmware
that sleeps while PIO must run autonomously (display streaming, WS2812
played from a sleep loop, etc.) silently lost PIO execution for the
whole skipped interval; SM phases froze and resumed out of sync with
virtual time.

Fix (in `22babf7`): when any SM is enabled/forced, `advancePIO` steps
all blocks cycle-by-cycle via `tickWithInputs`; the divider-only fast
path is kept when nothing is enabled. Regression test:
`TestAdvancePIOExecutesEnabledSMs` in `internal/rp2350/pio_advance_test.go`.

## 2. Continuous PIO streaming runs at ~0.1× realtime (perf, PIO stepping)

Measured on this workstation (headless CLI, 6s virtual):

| Workload | Wall | Speed |
|---|---|---|
| navwx continuous (this app) | ~73s / 6s | ~0.08–0.11× |
| Reference C demo `firmware/c/lcd4/lcd4.elf` | ~73s / 6s | ~0.08× |

Stack samples (SIGQUIT) consistently land in
`(*pioBlock).tickWithInputs` / `(*pioSM).tick` via
`Chip.tickPeripherals`. The cost is structural: every CPU cycle ticks
every PIO block (syncInputs + per-SM `tick()` calls), and an active
4-SM streaming workload executes ~10^8 SM instructions per virtual
second, each evaluated cycle-by-cycle (waits re-evaluated per cycle,
`pioInputLevels()` recomputed whenever pins changed — which is every
pixel during streaming).

Accuracy-preserving optimisation candidates, roughly in order:

1. Skip `sm.tick()` for SMs stalled on a WAIT whose condition is
   unchanged this cycle (evaluate the wait condition inline in
   `tickWithInputs` before calling `tick()`; divider phase must still
   advance — account skipped cycles via `advanceClock` on resume).
   rgb_de/vsync/color spend most cycles in exactly this state.
2. Skip `syncInputs` + tick loop entirely for blocks with no
   active/clocking/forced SMs (PIO0 in this workload).
3. Maintain PIO input levels incrementally (shadow mask updated in
   `Pins.setOutput/setOE`) instead of recomputing the pad view;
   `pioInputStable()` already caches, but a single pin toggle per
   cycle invalidates it during streaming.
4. Avoid `pioInputLevels()` recomputation per block per cycle when
   the cached levels are stable (already partly done — verify hit
   rate during streaming).

Hard constraints: wait semantics must stay cycle-exact (a wait passes
in the same cycle it would today), determinism must be preserved, and
the divider phase accounting must stay exact for fractional dividers.
The `internal/rp2350` PIO/DMA test suites plus `task ci` smoke must
stay green. Target: continuous LCD-4 streaming ≥0.5× realtime
headless; stretches to ~1×.

## 3. ST7701 `Framebuffer()` converts the whole panel on every call (perf, UI)

`internal/devices/st7701.go`:

- `capturePixel` bumps `visualGen` **per pixel**, so the machine-level
  cache in `internal/sim/machine.go` (`lcdGen` compare) never hits
  during streaming: every status poll reconverts.
- `Framebuffer()` allocates a fresh `image.RGBA` (230k pixels) and
  converts the full frame on every call, including recomputing the
  RGB565 lookup tables.

In the desktop UI this shows up as an extra ~0.1× of wall time on top
of machine execution (full-panel reconversion + allocation churn at
UI refresh rate, even when only a few lines changed).

Suggested fix: bump `visualGen` on frame completion (the existing
`draws` counter at DE-fall wrap) and on sleep/on/COLMOD changes
instead of per pixel; cache the converted image in the device and
reconvert in place (track dirty row range since last conversion).
Check other `Display` implementations (ST7789 has the same per-pixel
gen pattern) and all `Framebuffer()` callers for retention semantics
before reusing the image buffer. The same applies to the UI widget
path if it repaints by rescaling the full image every frame.

## 4. What NOT to do

- Do not chunk/block-execute SMs in bulk advance in a way that delays
  wait-condition evaluation: DE windows are defined by pin-edge
  counting in rgb_de-style programs; deferring waits by even a few
  cycles changes which pixels land where (we measured exactly this
  class of drift while debugging: a few % error per line compounds
  into full-line slips within ~20 lines).
- Do not add firmware-facing hacks (special build tags, gated clocks)
  to compensate sim speed. The firmware is intentionally plain:
  continuous PIO+DMA streaming, CPU sleeps between polls. On hardware
  it runs at full speed by construction.

## 5. Reproduction

```sh
# from ~/dev/rp23504pexp (sibling of this repo)
task sim        # headless weather scenario + PNG (continuous build)
task ui         # live UI, same board/scenario
task ui:png     # headless UI screenshot

# reference point inside this repo
./bin/rp2350sim -board touch-lcd4 \
  -fw firmware/c/lcd4/build/lcd4.elf -seconds 6 -lcd-png /tmp/out.png
```

Wall/virtual from the `run finished` log line
(`virtual_seconds` vs `wall_seconds`) is the speed metric. The
operator perf gate for this repo (~1.0× on this workstation, stated
exceptions for deliberately saturated PIO/SPI/DMA models) applies —
note the exception explicitly in commits if a workload remains below
it after optimisation.

## 6. Acceptance criteria for the follow-up work

- `task sim`, `task sim:lossy`, `task sim:tap`, `task ui:png` in
  `~/dev/rp23504pexp` all pass; UI screenshot shows the clean weather
  screen (not a mid-scan tear at scenario end is acceptable in
  headless PNG exports taken mid-presentation, as long as live UI
  frames are correct).
- C demo (`firmware/c/lcd4`) still renders its pattern correctly in
  sim at 6s+ (no drift/rotation).
- `go test ./internal/rp2350/` (PIO/DMA suites) green, plus the
  pio conformance corpus.
- Measured speed improvement reported per workload (headless
  continuous, UI-paced), with the perf-gate exception noted if
  continuous streaming still cannot reach ~1×.

## Resolution (2026-12-10)

Done in `37788d1` (PIO/DMA fast paths), `2abb5a5` (panel caching) and
`01b6923` (lint), on top of `22babf7`. Local branch is 4 commits ahead
of origin and ready to push; not pushed yet.

§2 implemented candidates 1–4 in cycle-exact form: a stall's condition
is decoded once at stall entry and `tickWithInputs` skips the full tick
while it provably cannot pass (divider still advanced; sticky/autopull
side effects gate the skip; config writes invalidate the decode);
inactive blocks skip settled synchronizers; GPIOBASE and the
side-set/delay decode are cached fields; level writes bulk-update when
all pins route to the block; DMA tick walks active channels by mask;
`aliasTarget` caches per page/address. §3: ST7701 generation moves per
completed scan, ST7789 per CS-rise flush, both with dirty-row cached
conversion. `Framebuffer()` still returns an independent copy —
Shirei's `UseImage` does not detect in-place Pix mutation, so returning
the cached buffer would freeze the UI texture.

Measured on this workstation (headless CLI unless noted):

| Workload | Before | After |
|---|---|---|
| navwx continuous, 3s virtual | 23.6s wall (~0.09× streaming) | 15.2s wall (~0.13× streaming), PNG bit-identical |
| navwx `task sim`, 12s virtual | — | 98.3s wall (0.12×), scenario complete |
| navwx `task sim:lossy`, 12s | — | 104.3s wall (0.12×), scenario complete |
| navwx `task sim:tap`, 8s | — | 60.7s wall (0.13×), scenario complete |
| C demo `lcd4`, 6s virtual | ~73s wall (0.08×) | 50.0s wall (0.12×), pattern clean, no drift |

`task sim`, `task sim:lossy`, `task sim:tap` and `task ui:png` in
`rp23504pexp` all pass; the UI screenshot shows the clean weather
screen. `go test ./...` (including the PIO conformance corpus) and the
simui tests are green.

Continuous streaming remains far below the ~1.0× perf gate and below
the 0.5× stretch target: of the remaining wall time, the bulk is
executing ~10⁸ SM instructions per virtual second cycle-by-cycle plus
per-cycle DMA/peripheral ceremony, which §4 forbids batching (any
deferred WAIT evaluation drifts pixel placement). This is the
deliberately-saturated-PIO exception to the perf gate. Closing the
rest needs exact next-event cycle skipping (bounded to a few cycles
by the hsync metronome, so limited headroom) or a block-translation
effort — both left as future work rather than risking the cycle
exactness the firmware now depends on.
