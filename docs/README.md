# rp2350sim documentation

`rp2350sim` runs unmodified `tinygo build -target=pico2` and stock Pico SDK C
firmware, including RTOS kernels such as **Zephyr**: a Cortex-M33 interpreter,
the RP2350 chip peripherals, and models for the boards and external chips
(ST7789 LCD, CYW43439 Wi-Fi/BLE, W5500/W6300/CH9120 Ethernet, WS2812B). A
Shirei desktop UI adds board selection, live GPIO, a scope, a logic analyzer,
built-in bus presets, scripted plugins, Bus Pirate terminals and live reload.

![Board picker](images/picker.png)

This directory is the user guide. The same pages are rendered with Hugo and
the [Geekdoc](https://themes.gohugo.io/themes/hugo-geekdoc/) theme at
<https://akhenakh.github.io/rp2350sim/>; preview locally with `task docs:serve`.
The desktop UI also runs in the browser as a
[live demo](https://akhenakh.github.io/rp2350sim/demo/); see the
[browser build notes](wasm.md) for its limits and speed.

## Recent features

- **RTOS support**: preemptive SVC/PendSV/SysTick exceptions, nested IRQs,
  per-core NVIC/SCB, banked MSP/PSP and lazy/eager floating-point frames.
  Zephyr 4.5 is validated on `rpi_pico2/rp2350a/m33` (hello world,
  synchronization, philosophers, blinky, watchdog, mbox, kernel context,
  scheduler API and FPU sharing); the C `rtosctx` fixture covers context
  switching and critical sections. See the [Zephyr guide](zephyr.md).
- **Interactive board controls**: buttons, switches, rotary encoders, ADC pots
  and BOOTSEL declared in `boards.yaml` and scriptable with `--input`.
- **Scripted automation**: named `scenarios:` in `boards.yaml` drive touches,
  swipes, buttons, switches, encoders, console I/O, screenshots and pixel/
  console assertions on the virtual clock. Run them with `-scenario`/`-do`, or
  record and replay them in the LCD/Board tabs. See
  [automation.md](automation.md).
- **Debug variables**: every application global and local is shown in a
  scrollable list with its evaluated value.
- **Profiler and coverage**: an exact instruction/line coverage view, sampled
  cycles per function, LCOV and JSON export, IRQ latency and stack watermarks
  in the Profile tab. See the [profiler guide](profiler.md).
- **USB HID**: descriptor-driven keyboard, mouse, media and gamepad reports in
  the HID tab, with host-to-device output reports. See [USB HID](hid.md).
- **Board configuration**: every `boards.yaml` device, input, bridge and
  validation rule is documented in the [reference](boards-yaml.md). The UI can
  create and edit boards in a YAML linter, and `-check-boards` validates a file
  from CI; `-board-schema` prints the JSON Schema.
- **MCP server**: `rp2350sim -mcp-stdio` or `-mcp-http` exposes the live
  machine to an LLM/agent: load firmware and boards, run, inspect memory and
  registers, read the console/buses, drive touch and controls, take screenshots.
  The UI serves the same tools with `--mcp-http`. See [mcp.md](mcp.md).
- **Scripted device plugins**: a BME280, SPI flash, modem or companion radio
  can be shipped as a `.lua` or `.wasm` file and loaded from a board or the
  Plugins tab. See [device plugins](plugins.md).
- **MPU enforcement**: Cortex-M33 MPU regions are checked on every fetch and
  data access; violations raise MemManage faults, so Zephyr userspace and
  FreeRTOS stack guards work. See [mpu.md](mpu.md).
- **Save/restore snapshots**: the full chip state serializes to a gob file for
  regression tests and rewind debugging. See [snapshot.md](snapshot.md).
- **Distribution**: Homebrew on macOS, AUR on Arch, and release archives with
  verifiable GitHub build provenance.

| Document | Contents |
|---|---|
| [install.md](install.md) | install the CLI and desktop UI on macOS, Arch, Linux or Windows |
| [videos.md](videos.md) | AI-generated video tours of the simulator |
| [workflow_guide.md](workflow_guide.md) | a guided journey: quick CLI flags, then one `boards.yaml` for the CLI and UI, then anchor-based scenario files and a CI matrix |
| [automation.md](automation.md) | scripted touch/input scenarios: `touch.targets`, `scenarios:`, step reference, `-scenario`/`-do`, the UI recorder and pitfalls |
| [mcp.md](mcp.md) | MCP server: stdio/HTTP setup, client config, stdout contract and the complete tool catalog |
| [FAQ.md](FAQ.md) | why a dedicated RP2350 simulator instead of QEMU, and what QEMU is still used for |
| [cli.md](cli.md) | every command-line flag, output contract, exit codes, examples |
| [profiler.md](profiler.md) | Profile tab, exact coverage, LCOV/JSON, IRQ latency and stack watermarks |
| [peripherals.md](peripherals.md) | each peripheral from both the CLI and the UI, with reference firmware and tasks |
| [hid.md](hid.md) | USB HID host: keyboard, mouse, media and gamepad reports, HID tab and flags |
| [plugins.md](plugins.md) | Lua and WASM I2C/SPI/UART device models, ABI, examples and logs |
| [bus-pirate.md](bus-pirate.md) | Bus Pirate tokens, built-in presets and recipes for faking I2C/SPI peripherals |
| [ui.md](ui.md) | the desktop UI: board picker, `boards.yaml`, tabs, scope, logic analyzer, bus presets and live reload |
| [wasm.md](wasm.md) | the same UI compiled to WebAssembly: live demo, build, URL parameters, stripped host devices and browser speed |
| [debug.md](debug.md) | the Debug tab, symbols, breakpoints, watchpoints, memory and variables |
| [mpu.md](mpu.md) | Memory Protection Unit: region enforcement, MemManage faults, limitations |
| [snapshot.md](snapshot.md) | save and restore full machine snapshots for regression and rewind |
| [boards-yaml.md](boards-yaml.md) | complete `boards.yaml` field reference, defaults, validation and examples |
| [boards.md](boards.md) | supported boards, wiring, peripherals and current limitations |
| [ci.md](ci.md) | running firmware in CI, injecting input, asserting output and signals, capturing artifacts |
| [tinygo.md](tinygo.md) | installing, building with TinyGo, drop-in Taskfile/Makefile targets, dev loop |
| [c.md](c.md) | C firmware with the Pico SDK: build, examples, console, current gaps |
| [ble.md](ble.md) | virtual CYW43 BLE controller: stock Pico W BTstack firmware, GATT peer, pcapng capture (see [ble-shim.md](ble-shim.md) for the symbol-hook design) |
| [zephyr.md](zephyr.md) | Zephyr: SDK install, `rpi_pico2/rp2350a/m33` builds, validated samples and tests |
| [release.md](release.md) | release archives, GoReleaser, supported platforms |

## Install

Use Homebrew on macOS, the AUR on Arch, a prebuilt archive on Linux or
Windows, or build from source. See the [installation guide](install.md) for the
commands and release verification.

## Quick start

```sh
# Build firmware for the Pico 2 with TinyGo...
tinygo build -target=pico2 -o firmware.elf .
# ... or build a Pico SDK C project for PICO_BOARD=pico2 (see c.md).

# Run the resulting ELF for three virtual seconds
rp2350sim -fw firmware.elf -seconds 3

# Or inspect it in the UI
rp2350sim-ui --board pico2 firmware.elf
```

Both TinyGo and Pico SDK C images are first-class inputs; the rest of this
guide applies to either unless a section is explicitly about one toolchain.

Firmware console output goes to **stdout**; emulator diagnostics and the final
summary go to **stderr**, so `rp2350sim ... > firmware.log` captures only what
the firmware printed.

A minimal CI assertion:

```sh
printf 'status\n' | rp2350sim -fw firmware.elf -seconds 3 -stdin \
  -expect "status: ok" -stop-on-expect -quiet > firmware.log
```

See [ci.md](ci.md) for the full recipe.

## Supported targets at a glance

- **Raspberry Pi Pico 2** (RP2350A) and **RP2350B** (QFN-80, 48 GPIOs), TinyGo
  and **Pico SDK C**: GPIO, UART, SPI, I2C, PWM, ADC, PIO, USB device (CDC for
  TinyGo and TinyUSB, USB-MIDI, USB HID), audio capture, DMA, timers,
  multicore, OTP, TRNG/SHA-256, the always-on timer, HSTX/DVI output, a GDB
  server and optional QSPI PSRAM on QMI CS1. Raw flash images (`-flash`) may
  use the emulator's `PT25` A/B partition table. See [c.md](c.md) for the C
  path and its current limits.
- **RTOS kernels**: Zephyr 4.5 (`rpi_pico2/rp2350a/m33`) and FreeRTOS-style
  preemptive kernels with SVC/PendSV/SysTick, per-core NVIC, MPU enforcement
  and floating-point context switching. See the [Zephyr guide](zephyr.md).
- **Pico 2 W & RP2350B-Plus-W**: the on-board CYW43439 gSPI radio, firmware
  download, WLC control, join/events, virtual AP (DHCP, DNS, NTP, ARP), gVisor
  NAT data path and shared-bus BLE HCI are emulated (`-cyw43439`, boards
  `pico2w-cyw`, `plusw`, `pico2w-lcd`). The legacy `pico2w` board keeps the
  CH9120 virtual Wi-Fi netdev; stock Pico SDK BTstack firmware uses the
  separate `-ble` symbol-hook controller (`pico2-w-ble`). See
  [boards.md](boards.md).
- **Pico 2 + PSRAM**: optional 1–16 MiB QSPI device on QMI CS1, with a
  configurable access latency; see [boards.md](boards.md#psram).
- **Waveshare RP2350-GEEK**: ST7789 240×135, I2C header and microSD.
- **Waveshare RP2350-Touch-LCD-2**: 240×320 touch LCD, CST816D, QMI8658,
  battery ADC and microSD.
- **Waveshare RP2350-POE-ETH**: W6300 Ethernet on SPI0.
- **Waveshare RP2350-ETH** (non-PoE): CH9120 UART-to-Ethernet on UART1.
- Breadboard and lab variants: W5500 on SPI0, ST7789, WS2812B, UART over TCP,
  Bus Pirate I2C/SPI targets, 10 built-in bus presets (`pico2-devicelab`),
  scripted Lua/WASM devices, and timed sensors (1-Wire, DHT, HC-SR04, GPS, CAN).

## UI highlights

| DVI output | USB-MIDI |
|---|---|
| ![DVI tab decoding the stock HSTX example](images/dvi.png) | ![MIDI tab with the piano and monitor](images/midi.png) |

The [UI guide](ui.md) covers the board picker, every tab, the scope and logic
analyzer, audio, MIDI, DVI and headless snapshots. The same UI also runs in a
browser; see the [browser build](wasm.md). For programmatic control, the machine
is also available over [MCP](mcp.md) from both the CLI and the UI.

## Design notes

- The CPU is Cortex-M33 (`thumbv8m.main`); stock TinyGo firmware is the
  contract, and stock Pico SDK C images boot through the same vector table. The
  full RP2350 mask bootrom is not executed; a synthetic table answers the
  SDK's `rom_func_lookup` calls.
- Time is virtual (150 MHz cycles); the emulator paces live UI runs to 1× real
  time (or runs flat out with `--turbo` and in headless mode), so `-seconds` is
  virtual time and `-wall-timeout` is real time.
- The headless runner is the automation surface; the UI is a separate module.
- ELF debug information drives the Debug tab, Profile symbolization and symbol
  breakpoints; UF2/raw images fall back to address breakpoints and 256-byte PC
  buckets.
- The documents here are the user guide; implementation contracts live with
  the code.
