
## External audit verification (2026-12-10)

An external review of `22babf7`/`37788d1`/`2abb5a5`/`01b6923` raised
correctness notes (§1–4) and a performance plan (§1–4). Verified
against the tree; outcomes:

- §1 `pioInputStable()`/PWM: accurate for PWM-using firmware (C demo
  backlight: `pwm.busy()` true → cache never hits). Not applicable to
  navwx (GP40 is a plain GPIO there; `pwmPins` clear, no slice busy).
  The proposed `LevelOverride` removal + event-driven PWM remains
  valid sim work for PWM workloads; not done here (no measured gain
  for the GPIO-backlight workload, and it touches `PinBrightness`
  consumers).
- §2 ST7701 `visualGen`/allocation: accurate. Generation now moves
  per completed scan; a snapshot before frame 1 completes returns the
  initial blank image (reasonable). `Framebuffer()` still copies the
  cached image per call (Shirei mutation limitation) — accepted.
- §3 `stallBlocked()` invariants: verified as described (config
  writes and restarts invalidate the decode; IRQ flag is only cleared
  by `execWait` on resume; pin waits use `inputSync2` with bypass
  bail-out). No change.
- §4 `Chip.Run` budgets steps, not cycles: accurate and minor
  (XIP/PSRAM latency stretches virtual time slightly past `-seconds`).
  Left as-is (callers budget in cycles via `sim_run_for`).

Performance items implemented with before/after measurement
(headless, 6s virtual, this workstation):

| Change | navwx before | after |
|---|---|---|
| `tickWithInputs`: clockTick before stallBlocked | 44.9s | (within noise, kept — matches `tick()` order) |
| Masked pin listeners + ST7701 capture fast path + cached `pioPinsMask` | 42.2s baseline | 43.4s (noise; no regression, image bit-identical) |
| §1 exact multi-cycle horizon skipping in `advancePIO` + engine idle-skip | 42.2s | 49.8s — **rejected** |

§1 was implemented, measured, and reverted: the horizon returns 1 on
>95% of cycles for this workload (div=1 SMs are runnable, PCLK
metronome bounds jumps to ≤4 cycles, synchronizers are unsettled
while PCLK toggles), so horizon overhead exceeded savings. The
remaining cost is per-cycle `Step()` + `tickPeripherals()` ceremony
while cores are busy-polling, and per-instruction SM execution while
streaming — both structural, not removable by skipping. C demo
(PWM busy) is unaffected either way at ~50s/6s.

Final measured state: navwx continuous ~0.14×, C demo ~0.12×
headless. The deliberately-saturated-PIO perf-gate exception stands;
closing the rest needs the `LevelOverride` removal (PWM workloads)
and/or a rethink of per-cycle peripheral ticking, both left as
future work with the measurements above as the baseline to beat.
