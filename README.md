# rp2350sim

A Raspberry Pi RP2350 (Pico 2) emulator for developing, testing and debugging
firmware on a desktop. It runs unmodified **TinyGo** and **Pico SDK C**
programs, including RTOS firmware, with a live desktop UI for the board, its
peripherals and its pins.

## Install

**macOS** (Apple Silicon or Intel), with [Homebrew](https://brew.sh):

```sh
brew install akhenakh/tap/rp2350sim
```

**Arch Linux** (AUR), with `yay` or `paru`:

```sh
yay -S rp2350sim
# or
paru -S rp2350sim
```

Prebuilt Linux, macOS and Windows archives are on the
[GitHub Releases page](https://github.com/akhenakh/rp2350sim/releases). On other
Linux distributions, unpack the release archive and put `rp2350sim` and
`rp2350sim-ui` on `PATH`.

From source (Go 1.27.3+, no CGO):

```sh
git clone https://github.com/akhenakh/rp2350sim
cd rp2350sim
go build -o rp2350sim ./cmd/rp2350sim
go build -o rp2350sim-ui ./cmd/simui
```

The desktop UI is a separate module so its GUI dependencies stay out of the
emulator build; the root `go.work` joins the two, so both commands (and
`go run ./cmd/simui`) work from the repository root.

## Logic analyzer

![Logic analyzer](docs/images/logic-readme.png)

UART, I2C and SPI decoded next to the raw pin samples, with triggers and VCD
export. The same desktop UI also has a scope with FFT, an LCD view, a sensor
panel, debugging and profiling.

## Quick start

```sh
rp2350sim -fw firmware.elf -seconds 2        # headless: firmware console on stdout
rp2350sim-ui --board pico2 firmware.elf      # desktop UI, board picker on start
rp2350sim-ui --list-boards
```

Run a bundled demo (needs [Task](https://taskfile.dev) and TinyGo):

```sh
task run:blinky
task ui:logic
```

`-fw` accepts `.uf2`, `.elf` or raw binaries. The content of `println`/`printf`
goes to stdout; emulator diagnostics stay on stderr.

## Try it in the browser

The desktop UI also runs as a WebAssembly demo — the same window, no install.
The default demo boots a mate-in-1 chess game on the Touch-LCD-2:

[Open the web demo](https://akhenakh.github.io/rp2350sim/demo/) · [rp9ux tutorial demo](https://akhenakh.github.io/rp2350sim/demo/?board=touch-lcd2&fw=firmware/rp9ux-tutorial.elf&tab=lcd) · [GEEK LCD demo](https://akhenakh.github.io/rp2350sim/demo/?board=geek&fw=firmware/lcd.elf&tab=lcd)

## Features

- **Cortex-M33 core** — RP2350/Pico 2 at 150 MHz, deterministic virtual time,
  dual-core SIO, NVIC/SysTick and the FPv5 single-precision FPU. Verified
  instruction by instruction against QEMU.
- **Stock firmware** — unmodified `tinygo build -target=pico2` programs and Pico
  SDK C binaries, including RTOS firmware such as Zephyr.
- **Peripherals** — GPIO/SIO, PIO0/1/2, DMA, PWM, paced ADC, UART, SPI, I2C,
  USB device (CDC, MIDI, HID, Mass Storage, NCM/ECM networking), ST7789/ST7701
  RGB LCDs, CST816D/GT911 touch, QMI8658 IMU, PCF85063 RTC, PCM5102A I2S audio,
  microSD with host-backed FAT16/FAT32 directories, an nRF24L01+ radio, OTP
  fuses, QSPI PSRAM, configurable 1–32 MiB flash with XIP cache timing,
  TRNG/SHA-256, AON timer and low-power sleep/dormant/Pstate modes, watchdog,
  HSTX DVI, bootrom flash services and A/B TBYB partitions.
- **Networking** — W5500, W6300 and CH9120 Ethernet models, plus the Pico 2 W's
  **CYW43439** at the gSPI pins: the stock TinyGo Wi-Fi driver, a virtual access
  point (DHCP, DNS, NTP, ARP) and a **gVisor userland TCP/IP stack** with NAT to
  host sockets. Bluetooth HCI runs over the same gSPI bus, and the `-ble`
  symbol-hook virtual controller runs stock Pico W BTstack BLE client/server
  and LE Secure Connections firmware.
- **Desktop UI** — board picker, LCD, sensors, Ethernet/Wi-Fi flows and pcap,
  scope with FFT and 10–90% measurements, logic analyzer, GPS/CAN/nRF24/audio/
  MIDI/HID, OTP, Debug, Profile, Plugins and Console.
- **Debugging** — GDB remote server, breakpoints, watchpoints, registers,
  memory, source lines and DWARF locals/globals; a hang detector explains stuck
  poll loops with the SVD register and source line.
- **Profiling** — exact instruction/line coverage, LCOV export, sampled
  per-function cycles, IRQ latency histogram and stack watermarks.
- **Fault injection** — deterministic, one-shot `-fault`, board `faults:` and
  scenario `fault` steps for instruction skip, register corruption (zero,
  all-ones or one-bit flip), transient opcode bit-flips, PC/fetch address skew
  and multi-instruction skip/flip windows, keyed by PC/symbol and occurrence
  on either core, with event logs, summary entries and snapshot-resumable
  progress. These are architectural effect models without a pipeline or
  sub-cycle timing model. See [the fault and trap guide](docs/faults.md).
- **Trap/sentinel oracle** — opt-in `-trap`, board `traps:` and scenario `trap:`
  addresses (hex or ELF symbol, one or both cores) checked before fetch; hitting
  one stops the run with a `trap hit` log, summary entry and exit code 7, for
  NOP-sled ends and similar never-reached guards. See
  [the fault and trap guide](docs/faults.md#trapsentinel-oracle).
- **Scripted devices** — Lua and compiled-WASM I2C, SPI and UART device models,
  plus 11 built-in presets (BME280, SSD1306, MPU6050, W25Q16, AT24Cxx,
  MCP23017, PCA9685, SHT4x, DS3231, PCF85063, MCP3008), timed
  1-Wire/DHT/HC-SR04/GPS/CAN fixtures and a scripted nRF24L01+ air/peer.
- **Headless and scriptable** — expect-style console assertions, JSON run
  summaries, PNG/WAV/VCD/pcapng artifacts and a full CI smoke suite. Named
  `scenarios:` in `boards.yaml` script touches, swipes, buttons, switches,
  encoders, console I/O and pixel/console assertions on the virtual clock; the
  UI can record the same steps and copy them back as `-do` flags or YAML.
- **MCP server** — `-mcp-stdio`/`-mcp-http` (and `--mcp-*` in the UI) expose
  firmware loading, execution, memory/registers, console/buses, touch/controls,
  screenshots and board management to an MCP client.
- **Cross-platform** — pure Go, no CGO and no external runtime; Linux, macOS and
  Windows binaries, with a browser build of the UI and emulator.

## Documentation

The full user guide is in **[docs/](docs/README.md)** and published at
<https://akhenakh.github.io/rp2350sim/>.

New here? Start with the [workflow guide](docs/workflow_guide.md): it takes
you from one CLI command to a shared board file and scripted CI scenarios.
If you are using an AI coding agent, give it [FOR_AGENTS.md](FOR_AGENTS.md)
so it can load boards, run firmware, inspect the machine and drive
scenarios through the CLI and MCP.

| I want to… | Read |
|---|---|
| **start here:** go from CLI flags to a board file and CI scenarios | [docs/workflow_guide.md](docs/workflow_guide.md) |
| install, build, use TinyGo | [docs/README.md](docs/README.md), [docs/tinygo.md](docs/tinygo.md) |
| have an LLM/agent assist with the simulator | [FOR_AGENTS.md](FOR_AGENTS.md) |
| understand why this is not QEMU-based | [docs/FAQ.md](docs/FAQ.md) |
| use the CLI and its flags | [docs/cli.md](docs/cli.md) |
| tour the desktop UI | [docs/ui.md](docs/ui.md) |
| wire a board or add one | [docs/boards.md](docs/boards.md), [docs/boards-yaml.md](docs/boards-yaml.md) |
| see every peripheral and board | [docs/peripherals.md](docs/peripherals.md) |
| script devices in Lua/WASM | [docs/plugins.md](docs/plugins.md) |
| debug firmware | [docs/debug.md](docs/debug.md) |
| profile and measure coverage | [docs/profiler.md](docs/profiler.md) |
| run Zephyr | [docs/zephyr.md](docs/zephyr.md) |
| understand CI and the smoke suite | [docs/ci.md](docs/ci.md) |
| cut a release | [docs/release.md](docs/release.md) |
| watch the feature tours | [docs/videos.md](docs/videos.md) |

## Testing

```sh
go test ./...
task ci        # lint, unit tests, QEMU corpus, C examples, smoke suite
task ci:full   # the same, then the optional Zephyr smoke (needs west + SDK)
```

`task ci` adapts to the host: all cores locally, a capped, less parallel run on
GitHub Actions. The smoke suite asserts pin waveforms, console output, LCD
pixels, network sockets and UI snapshots, not just "it compiled".

## Status

The Cortex-M33 (thumbv8m.main) is the contract: there is no RISC-V path, and
the USB controller is modelled as a device, not a host. Core 1 is started by the
`cores` scheduler (`tinygo build -scheduler=cores`); the default Pico 2 build
does not launch it. Windows binaries are built, but the bash smoke suite runs on
Linux and macOS. The interpreter is deterministic (one instruction, one cycle);
idle firmware fast-forwards, and a compute-bound loop runs at roughly 90M
instructions/s. The project is built with AI assistance and guarded by unit,
QEMU differential and firmware smoke tests — bug reports are welcome.

Apache-2.0. See [LICENSE](LICENSE).
