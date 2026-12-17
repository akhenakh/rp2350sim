# Frequently asked questions

## Why write a simulator instead of using QEMU?

Short answer: QEMU would provide a Cortex-M33 CPU, not an RP2350 board. The
CPU is the part we could reuse; the board, peripherals, deterministic timing,
UI and packaging are the product.

### There is no RP2350 machine in QEMU

The closest upstream machine is `mps2-an505`: a Cortex-M33, but a different
board. QEMU has no RP2350/Pico 2 machine, RP2350 bootrom, XIP/QMI interface,
PIO, OTP, PSM/POWMAN, HSTX, RP2350 ADC/PWM/timers, USB device controller,
CYW43439 radio, ST7789/ST7701 panels, GT911 touch, PCF85063 RTC, PCM5102A I2S
audio, nRF24L01+, microSD card or the W5500/W6300/CH9120 Ethernet parts.

Using QEMU would therefore still mean writing an RP2350 machine model and every
one of those devices — only inside QEMU's QOM/C framework instead of this
codebase. The instruction interpreter is the piece QEMU saves; the device
models are the bulk of the work and the reason the simulator exists.

### The contract is deterministic device time

The emulator uses 150 MHz virtual cycles as its master clock. Peripherals are
event-driven register files, nothing in the simulation core reads wall time,
idle fast-forward is clamped by SysTick and already-due events, and a reset can
rewind the clock safely.

QEMU's `-icount` can make instruction execution deterministic, but it does not
supply cycle-exact RP2350 device models. Making PIO, DMA, PWM, ADC, the
watchdog, scope sampling and UI pacing behave the way firmware observes them
would mean auditing and patching QEMU's models. Owning the models makes that
contract explicit and testable; it also keeps headless CI and the live UI on
the same clock.

### The UI needs in-process state, not a debug RPC

The desktop UI shows live pin levels, the LCD framebuffer, scope samples, the
logic-analyzer ring, decoded UART/I2C/SPI, per-core registers, DWARF variables,
exact PC coverage, IRQ latency, stack watermarks, hang explanations, snapshots
and scripted devices.

QEMU's GDB stub exposes registers and memory, but not those views. Building
them over a QMP or GDB RPC would mean a second state model and constant
synchronisation. In-process state is why the headless runner, the desktop UI
and the browser build share one implementation.

### Packaging and licensing

`rp2350sim` ships as one pure-Go, `CGO_ENABLED=0` binary for Linux, macOS and
Windows, plus a WebAssembly build of the UI. The project is Apache-2.0.

QEMU is a large GPLv2 C project with glib/pixman and per-OS packaging, and it
is not a stable embeddable library. Shipping it inside the archives, the
Homebrew formula and the browser demo would change the size, build matrix,
notarisation and licensing story. QEMU as an optional external tool is fine;
QEMU as the engine is a different product.

### Raw CPU speed was not the constraint

QEMU's TCG would likely beat an interpreter on raw instruction throughput. But
firmware is mostly idle, waiting on a peripheral, or I/O-bound. The idle
fast-forward handles those cases at about 1× virtual time, which is the target.
The difficult part was not “execute ARM instructions quickly”; it was “make
every device and every cycle observable and reproducible.”

### QEMU is still part of the verification method

QEMU did not disappear. `qemu-system-arm -M mps2-an505` is the differential
oracle for instruction semantics — about 1,900 cases — alongside
`llvm-mc` encodings, the RP2350 datasheet, TinyGo and the Pico SDK examples.
That is the right role for QEMU here: an independent check on the ISA, not the
shipped engine.

### When would QEMU be the right choice?

For a generic ARM machine, broad board coverage, Linux or another OS with an
MMU, or a mature out-of-the-box debugger, QEMU is the better base. The goals
here are different: a deterministic RP2350 board that runs unmodified TinyGo
and Pico SDK firmware, and a UI and CI harness that expose the board rather
than a generic CPU.

The choice was not “QEMU versus writing a CPU from scratch.” It was “a generic
CPU runner with a bolted-on board” versus “a board simulator that contains a
CPU.” The deliverable is the latter. QEMU remains the reference used to check
that the CPU inside it is right.
