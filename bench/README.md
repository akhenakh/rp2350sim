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
| 1 virtual second native Linux | 15.24 s wall, 9.85 Mcycles/s | 12.93 s wall, 11.6 Mcycles/s |
| `BenchmarkChipCPU` | 35.2 Mcycles/s | 47.7 Mcycles/s |
| `BenchmarkChipPIO` | 36.5 Mcycles/s | 42.0 Mcycles/s |
| `BenchmarkChipIdle` | 1.56 Gcycles/s | 1.83 Gcycles/s |

The remaining 1 s profile is roughly 52% M33 interpreter, 18% PIO, 5% timers,
with `tickPeripherals` still 38% cumulative. The Linux guest reaches
`/sbin/overlay-init` but does not reach login in this workload yet.

Reaching 1x wall for this image needs a block/JIT execution path and an
event-driven PIO/scheduler; the low-risk scheduler and interpreter trims above
give about 1.18x overall and are not enough on their own.
