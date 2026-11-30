# Native-Linux performance benchmark

`bench/native-linux.sh` boots the `rp2350-native-linux` image from the sibling
`rp2350-sim-linux` workspace for one virtual second and records cycles, wall
time, cycles/s and a CPU profile. It copies the flash image into
`/tmp/opencode/rp2350-native-linux-bench`; the validation workspace is
read-only.

```sh
./bench/native-linux.sh
VIRTUAL_SECONDS=0.3 WALL_TIMEOUT=2m ./bench/native-linux.sh
go tool pprof -top -nodecount=30 /tmp/opencode/rp2350-native-linux-bench/cpu.prof
```

Current low-risk perf pass (2026-11-30, Ryzen 9 7900X):

| workload | before | after |
|---|---|---|
| 1 virtual second native Linux | 15.24 s wall, 9.85 Mcycles/s | 12.80 s wall, 11.7 Mcycles/s |
| `BenchmarkChipCPU` | 35.2 Mcycles/s | 47.7 Mcycles/s |
| `BenchmarkChipPIO` | 36.5 Mcycles/s | 42.2 Mcycles/s |
| `BenchmarkChipIdle` | 1.56 Gcycles/s | 1.83 Gcycles/s |

The pre-audit 1 s profile was roughly 52% M33 interpreter, 18% PIO, 5% timers,
with `tickPeripherals` 38% cumulative. The Linux guest reaches
`/sbin/overlay-init` but does not reach login in this workload yet.

Reaching 1x wall for this image needs a block/JIT execution path and an
event-driven PIO/scheduler; the combined low-risk work gives about 1.3x over
the pre-pass baseline and is not enough on its own.

PIO fast-path exploration: a generic decoded-instruction cache was prototyped
and reverted because it showed no measurable native gain. Skipping unchanged
side-set drives (`6127c4e`) is a small win (~1.5% native). A machine-code PIO
JIT was not started: the Phase 4 gate (`BenchmarkChipPIO` >3x) is not met, and
PIO is only ~16% of this workload. It remains a possible product optimization
for PIO-heavy firmware (WS2812/DVI), not the native-Linux 1x path.

## 2026-11-30 audit pass

Pinned to one CPU; the 1 s figures are best of three alternating runs, the 5 s
figures are one run. `c6b1078` is the starting point.

| workload | `c6b1078` | after |
|---|---|---|
| 1 virtual second native Linux | 13.10 s wall, 11.45 Mcycles/s | 11.81 s wall, 12.70 Mcycles/s |
| 5 virtual seconds native Linux | 58.51 s wall, 12.82 Mcycles/s | 54.10 s wall, 13.86 Mcycles/s |
| `BenchmarkChipCPU` | 47.7 Mcycles/s | 49.0 Mcycles/s |
| `BenchmarkChipPIO` | 42.2 Mcycles/s | 43.5 Mcycles/s |
| `BenchmarkChipIdle` | 1.83 Gcycles/s | 1.82 Gcycles/s |

Attribution, measured by alternating binaries:

- Trace-register address guard (`fa8b5c0`): ~2.5–3.5% (the narrow trace call
  was made on every fetch and data access).
- 1 MHz timer grid (`715306e`): ~3–4.5% (removed two constant-divisor
  divisions and the alarm loop from the per-cycle path).
- Cached SysTick deadline (`2c7ecdb`): ~2.5–4.5% (removed the per-cycle period
  recomputation).
- PSRAM code-page tracking (`e3a6f65`): wall time neutral in the measured
  windows, but `fetch` sample time dropped from 12.4% to 6.5% and `Read16`
  left the hot list. The fix avoids the every-store predecode flush and will
  matter when the guest executes from PSRAM.
- Deadline call-site guard (`b9a1936`) and the correctness fixes were below
  measurement noise.

The remaining 1 s profile is ~52% M33 interpreter and ~18% PIO; timers and
SysTick are no longer in the top table. Reaching 1x wall still needs a
block/JIT execution path and an event-driven PIO/scheduler.
