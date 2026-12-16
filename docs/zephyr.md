# Zephyr

Zephyr v4.5.0 boots and runs on the emulated RP2350A Cortex-M33. Validated
targets and tests:

| Build | Result |
|---|---|
| `samples/hello_world` | boots and prints `Hello World! rpi_pico2/rp2350a/m33_0` |
| `samples/synchronization` | two preemptible threads print alternately |
| `samples/philosophers` | six threads, mutexes, timeslicing |
| `tests/kernel/context` | all suites pass |
| `tests/kernel/sched/schedule_api` | all suites pass |
| `tests/kernel/fpu_sharing/generic` | `test_load_store` and `test_pi` pass (lazy FP + context switch) |
| `samples/basic/blinky` | GP25 toggles |
| `samples/drivers/watchdog` | the `raspberrypi,pico-watchdog` driver feeds five times, then the 1 s window expires and the SoC resets |

The board target is the HWMv2 ARM cluster, `rpi_pico2/rp2350a/m33`. Zephyr
places its vector table at `0x10000000`, so plain `-fw` ELF loading works.
West's generated `.uf2` (absolute family `0xe48bff57`) also loads with `-fw`.
The default configuration is supervisor-only (`CONFIG_FPU` off, no
MPU/userspace).

## Inter-processor mailbox

The `raspberrypi,pico-mbox` driver works over the SIO FIFO. Enable the node
(`&mbox { status = "okay"; };`) and the driver reports a 4-byte MTU and one
channel, accepts a callback, enables IRQ 25 and sends a 32-bit message; the
callback receives it with the right size and data, and an oversized message is
rejected with `-EMSGSIZE`. `WOF`/`ROE` and the FIFO status bits behave as the
driver expects.

The RP2350 Zephyr port builds a single-core image, so core 1 is still parked in
the bootrom during that probe and the reply is the bootrom's FIFO drain/echo.
A Zephyr-to-Zephyr exchange needs a second core image, which the port does not
provide. The underlying SIO FIFO, per-core IRQ and core-1 launch path are
exercised by `firmware/cores`, `firmware/assigncore` and `firmware/c/multicore`.
`firmware/zephyr/mbox` is the probe; `task zephyr:smoke` builds and runs it.

## Install (Arch / CachyOS)

The Zephyr SDK comes from the AUR. The ARM-only split package is enough for the
RP2350's Cortex-M33:

```sh
yay -S zephyr-sdk-gnu-arm-zephyr-eabi-bin ninja
```

Python tooling belongs in a venv; Arch's Python is externally managed and
Zephyr's `requirements-base.txt` needs packages that are not all packaged:

```sh
python -m venv ~/zephyr-venv
~/zephyr-venv/bin/pip install west
mkdir -p ~/zephyrproject && cd ~/zephyrproject
~/zephyr-venv/bin/west init -m https://github.com/zephyrproject-rtos/zephyr --mr v4.5.0 .
~/zephyr-venv/bin/west update
~/zephyr-venv/bin/pip install -r zephyr/scripts/requirements-base.txt
```

## Build and run

```sh
cd ~/zephyrproject
~/zephyr-venv/bin/west build -p always -b rpi_pico2/rp2350a/m33 \
  zephyr/samples/hello_world
./build/rp2350sim -fw ~/zephyrproject/build/zephyr/zephyr.elf -seconds 2 \
  -expect "Hello World! rpi_pico2" -stop-on-expect
```

`task zephyr:smoke` builds and runs hello, threads, blinky, philosophers, the
watchdog sample, the FPU-sharing test and the kernel context/scheduler suites
from `tools/zephyr-smoke.sh`; it expects the workspace at `$ZEPHYR_WORKSPACE`
(default `~/zephyrproject`), the venv at `$ZEPHYR_VENV` (default
`~/zephyr-venv`) and the SDK at `$ZEPHYR_SDK_INSTALL_DIR` (default
`/opt/zephyr-sdk`). It is not part of `task ci` because it needs a full west
workspace; run `task ci:full` to execute the portable `task ci` graph followed
by the Zephyr smoke serially. Each run has a wall timeout so a hung build cannot
block forever. Build directories are kept between runs; set
`ZEPHYR_SMOKE_PRISTINE=1` to force a clean build of every image.

## Limits

- MPU regions are enforced (AP/XN/`PRIVDEFENA`, PPB and vector-fetch bypass)
  and the MPU stack guards used by supervisor threads are modelled.
  SAU/TrustZone partitioning is still stored but not enforced. The smoke set is
  supervisor-only; `tests/kernel/mem_protect/userspace` does not build in this
  Zephyr tree, so `CONFIG_USERSPACE` isolation is not part of the validated
  set.
- MemManage escalates to HardFault; Usage/Bus fault escalation beyond that is
  not generated, and tests that deliberately fault (for example
  `tests/arch/arm/arm_interrupt`'s ESF test) halt instead.
- MSPLIM/PSPLIM are enforced on SP writes and exception entry; a violation
  raises a UsageFault with `UFSR.STKOF`.
- The watchdog counts at a fixed 1 µs tick. Zephyr's RP2350 path programs the
  TICKS watchdog generator to 1 MHz, which matches, but a different TICKS rate
  would not change the emulated period. Any watchdog event is a full chip
  reset (watchdog scratch preserved, `REASON` updated); the PSM/RESETS/POWMAN
  WDSEL reset-level selection is not modelled, so a CPU-core-only reset resets
  the whole chip. `CTRL.PAUSE_DBG0/1` and `PAUSE_JTAG` are accepted but the
  countdown keeps running while a debugger has the core stopped.
