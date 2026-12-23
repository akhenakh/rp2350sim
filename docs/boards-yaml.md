# `boards.yaml` reference

The desktop UI and the headless runner build their board list from
`internal/board/boards.yaml`. Each board describes the RP2350 package and the
external devices wired to it; the UI adds a tab for every device that exists.
This page is the complete field reference. For the built-in boards and their
wiring, see [boards.md](boards.md); for the guided workflow, see
[workflow_guide.md](workflow_guide.md).

## Two ways to describe the hardware

- **Flags, no board file.** Omit `-boards`/`-board`: every existing device flag
  works as before (`-lcd`, `-sd`, `-eth`, `-i2c-preset`, `-i2c-plugin`, …).
  This is the quick, one-off path.
- **A board file.** Pass `-boards PATH` and `-board ID` (or rely on the
  embedded list). The board is the only hardware description for that run:
  device-selection flags are rejected with exit code 2, while run, assert and
  output flags (`-seconds`, `-expect`, `-lcd-png`, `-sensors`, …) still apply.
  Runtime/fixture overrides such as `-xip-latency`, `-sd-dir`, `-sd-image`,
  `-sd-format`, `-bootsel` and `-otp` may be used for one run.

The rule exists so one run never mixes two descriptions of the same pin, chip
select or I2C address.

## Validating and editing

The CLI validates a file without booting firmware and reports the failing line
and a suggested fix:

```sh
rp2350sim -check-boards ./my-boards.yaml
rp2350sim -check-boards -                 # the embedded list
# my-boards.yaml:12:1: boards: bad: wifi kind "nope" ...
#   fix: use kind "ch9120" or "cyw43439"
```

It exits 2 on any error. The check combines the JSON Schema's structural pass
(unknown fields and wrong object/list shapes) with the loader's semantic rules
(pins, buses, addresses, transports), and reports the source line. The same
checks run from the desktop UI's board editor.

The JSON Schema for this file lives at `internal/board/boards.schema.json` and
is printed by `rp2350sim -board-schema`. Add it to an editor for completion and
inline diagnostics:

```sh
rp2350sim -board-schema > boards.schema.json
# VS Code / yaml-language-server:
# yaml-language-server: $schema=./boards.schema.json
```

## Editing in the UI

The board picker starts with **Create a new board**, which opens a YAML editor
with syntax highlighting and a linter. Every board loaded from a writable file
also gets an **Edit** button; the embedded list stays read-only. **Save** asks
for a path (prefilled with the current file, or `boards.yaml`) and writes the
board atomically after re-validating the whole file. Saving a new board to a
new file seeds it with the built-in list, so the picker keeps every board.

For scripted screenshots, `rp2350sim-ui --new-board --png picker.png` opens the
template and `--edit-board ID` opens an existing board.

## Loading and overriding

```text
internal/board/boards.yaml            embedded in both binaries
RP2350SIM_BOARDS=/path/boards.yaml     replaces the embedded list
-boards /path/boards.yaml              CLI: explicit file
-board ID                              CLI: board to select
```

The UI reads `RP2350SIM_BOARDS` (or the picker). The CLI reads `-boards`, or
the same environment variable when `-boards` is omitted. `-list-boards` works
in both:

```sh
RP2350SIM_BOARDS=./my-boards.yaml rp2350sim-ui --list-boards
rp2350sim -boards ./my-boards.yaml -list-boards
rp2350sim -boards ./my-boards.yaml -board my-node -fw build/app.elf -seconds 5
```

If the file has one board, `-board` may be omitted; with several boards the CLI
asks for an id. Paths such as `sd.dir`, preset `file`, plugin `file` and OTP
`file` are expanded for `~` and environment variables and, when relative,
resolved against the directory of the board file.

The file has one `boards:` list. `id` is required and must be unique; `name`
defaults to the id.

```yaml
boards:
  - id: pico2
    name: Raspberry Pi Pico 2
    description: RP2350A · USB CDC console · on-board LED on GP25
```

## Board-level fields

| field | type | default | meaning |
|---|---|---|---|
| `id` | string | required | picker id, unique |
| `name` | string | `id` | display name |
| `description` | string | empty | picker/toolbar subtitle |
| `package` | `qfn60` \| `qfn80` | `qfn60` | RP2350A (30 GPIOs) or RP2350B (48 GPIOs) |
| `flash_size_mb` | 1, 2, 4, 8, 16, 32 | `16` | external QSPI flash size |
| `hstx` | bool | `false` | enable the DVI/HSTX tab |
| `scope` | list of GPIOs | `[0, 1]` | default scope channels, at most 16 |
| `inputs` | list | empty | interactive Board-tab controls |
| `faults` | list | empty | deterministic CPU fault triggers installed at boot (see below) |
| `traps` | list | empty | sentinel/trap addresses that stop the run if reached (see below) |
| `scenarios` | list | empty | named scripted touch/input runs (see below) |
| `analog` | list | empty | generated analog signals |
| `logic` | mapping | empty | logic-analyzer protocol hints |

Everything else is a device mapping; every key is optional and an absent device
has no tab.

| device key | tab | peripheral |
|---|---|---|
| `lcd` | LCD | ST7789 over SPI (default) or ST7701 RGB parallel panel (`kind: st7701rgb`) |
| `touch` | LCD + Sensors | CST816D (default) or GT911 touch on I2C, optional named tap targets |
| `imu` | Sensors | QMI8658 on I2C |
| `battery` | Sensors | resistor-divider battery ADC |
| `sd` | Sensors | microSD over SPI, FAT16 or FAT32 backing |
| `ethernet` | Ethernet | W5500, W6300 or CH9120 |
| `wifi` | Wi-Fi | CYW43439 gSPI radio (Wi-Fi + BLE) or CH9120 virtual serial netdev |
| `ble` | BLE | virtual CYW43 BLE controller (symbol hooks for BTstack) |
| `ws2812` | LEDs | WS2812B pin decoder |
| `audio` | Audio | I2S (PCM5102A-compatible), PDM or PWM input |
| `midi` | MIDI | USB or UART MIDI |
| `psram` | Board status | QSPI PSRAM on QMI CS1 |
| `serial` | Console | UART TCP bridge |
| `i2c_tcp` / `spi_tcp` | Bus | Bus Pirate token bridge |
| `i2c_presets` / `spi_presets` | Bus | built-in device models |
| `i2c_plugins` / `spi_plugins` | Plugins | Lua or WASM device files |
| `serial_plugins` | Plugins + UART | Lua or WASM UART device files |
| `onewire` | Bus (Device logs) | Timed 1-Wire devices (DS18B20) |
| `dht` | Bus (Device logs) | Timed DHT11/DHT22 sensors |
| `ultrasonic` | Bus (Device logs) | Timed HC-SR04 sensors |
| `gps` | GPS | NMEA 0183 source on a UART |
| `can` | CAN | MCP2515 CAN controller and peer |
| `nrf24` | nRF24 | nRF24L01+ transceiver and scripted peer |
| `otp` | OTP | pre-burnt fuses and optional persistence |

The **Board**, **Scope**, **Logic**, **OTP**, **Debug**, **Profile**, **Trace**,
**Bus** and **Console** tabs always exist. **HID** appears once the firmware
enumerates a HID interface, **UART** appears when a UART plugin, logic-analyzer
UART, or UART traffic is active, and **BOOTSEL** appears when BOOTSEL is held
or no firmware is loaded.

## Flash size

`flash_size_mb` sizes the external QSPI flash array. It defaults to 16 MiB;
1, 2, 4 and 8 MiB parts work like smaller variants of the Pico's flash. The
RP2350 QMI has two 16 MiB chip-select windows, so the maximum is 32 MiB: a
32 MiB board maps the lower 16 MiB on CS0 at `0x10000000` and the upper
16 MiB on CS1 at `0x11000000`. CS1 is shared with PSRAM, so `flash_size_mb: 32`
cannot be combined with `psram`. The configured size bounds XIP reads, firmware
loading, snapshots, flash erase/program and the `FLASH_DEVINFO` / JEDEC
responses.

## `lcd`

An ST7789 SPI panel (default), or an ST7701 RGB parallel panel with
`kind: st7701rgb`. The ST7789 is drawn into a full GRAM and exported as a
framebuffer; `width`/`height` are the logical panel size after rotation.
The ST7701 has no GRAM: firmware streams RGB565 pixels over sixteen data
pins while DE marks the active area, so the model captures the pin stream
into a framebuffer. Its register bank is configured over a bit-banged
9-bit init link on `cs`/`sck`/`sda`, which may share pins with another
device's SPI bus (the panel claims no SPI bus).

| field | type | default | meaning |
|---|---|---|---|
| `kind` | `st7789` \| `st7701rgb` | `st7789` | panel transport |
| `spi` | 0 \| 1 | required (`st7789`) | SPI controller |
| `cs` | GPIO | required | chip select / init-link CS |
| `dc` | GPIO | required (`st7789`) | data/command |
| `rst` | GPIO | required | reset |
| `sck` | GPIO | required (`st7701rgb`) | init-link clock |
| `sda` | GPIO | required (`st7701rgb`) | init-link data |
| `de` | GPIO | required (`st7701rgb`) | data-enable |
| `vsync` | GPIO | required (`st7701rgb`) | vsync |
| `hsync` | GPIO | required (`st7701rgb`) | hsync |
| `pclk` | GPIO | required (`st7701rgb`) | pixel clock |
| `data0` | GPIO | required (`st7701rgb`) | first of 16 consecutive data pins (RGB565, LSB first) |
| `width` | int | required | logical width |
| `height` | int | required | logical height |
| `rotation` | 0 \| 90 \| 180 \| 270 | `0` | logical rotation |
| `backlight` | GPIO | none | PWM/backlight pin |
| `backlight_inverted` | bool | `false` | a low PWM duty is full brightness (inverse dimming input, e.g. an LED-driver FB pin) |

```yaml
lcd:
  spi: 1
  cs: 9
  dc: 8
  rst: 12
  width: 240
  height: 135
  rotation: 90
  backlight: 25
```

## `touch`

A CST816D capacitive controller on I2C (default), or a GT911 with
`kind: gt911` (16-bit register addressing, buffered multi-point reports;
scripted input injects one point). `width`/`height` must match the LCD's
**native** geometry after its rotation; a 90/270 LCD swaps the dimensions.

| field | type | default | meaning |
|---|---|---|---|
| `kind` | `cst816d` \| `gt911` | `cst816d` | touch controller |
| `bus` | 0 \| 1 | required | I2C controller |
| `addr` | 7-bit | required | controller address |
| `int` | GPIO | required | interrupt |
| `rst` | GPIO | none | reset; may share the LCD reset |
| `width` | int | required | native width |
| `height` | int | required | native height |
| `rotation` | 0 \| 90 \| 180 \| 270 | `0` | coordinate rotation |
| `targets` | list | empty | named tap rectangles in display coordinates |

`targets` lets a scenario tap a name instead of a pixel. Coordinates are in the
**logical display frame** (the post-rotation `lcd` width/height), so the same
target works on a rotated panel:

```yaml
touch:
  bus: 0
  addr: 0x15
  int: 29
  rst: 20          # shared with the LCD reset
  width: 240
  height: 320
  rotation: 90
  targets:
    - { id: centre, label: Centre, x: 140, y: 100, w: 40, h: 40 }
    - { id: play, label: Play, x: 20, y: 190, w: 48, h: 36 }
```

An `id` must be unique; a target must fit entirely inside the display. `tap:
centre` presses the target's centre. The LCD tab draws the boxes with
**Targets** and offers one chip per target.

## `imu`

A QMI8658 accelerometer/gyroscope on I2C.

| field | type | default | meaning |
|---|---|---|---|
| `bus` | 0 \| 1 | required | I2C controller |
| `addr` | 7-bit | required | controller address |
| `int` | GPIO | required | data-ready interrupt |
| `int2` | GPIO | none | second interrupt |

```yaml
imu:
  bus: 0
  addr: 0x6b
  int: 14
```

## `battery`

A resistor-divider battery monitor on one of the ADC pins.

| field | type | default | meaning |
|---|---|---|---|
| `pin` | 26–29 (qfn60) / 40–47 (qfn80) | required | ADC input for the board package |
| `divider` | float | `1` | resistor divider ratio |
| `volts` | float | `3.9` | initial battery voltage |

```yaml
battery:
  pin: 28
  divider: 3
  volts: 3.9
```

## `sd`

A microSD card on a hardware SPI bus. Use either a host directory or a raw
FAT16/FAT32 image, not both. A directory is packed at startup (FAT16 by default,
FAT32 with `format: fat32`) and firmware writes are mirrored back.

| field | type | default | meaning |
|---|---|---|---|
| `spi` | 0 \| 1 | required | SPI controller |
| `cs` | GPIO | required | chip select |
| `dir` | path | none | host directory backing the card |
| `image` | path | none | raw FAT16/FAT32 image |
| `format` | `fat16` \| `fat32` | `fat16` | host-directory filesystem |

```yaml
sd:
  spi: 1
  cs: 25
  dir: sdcards/my-board
```

## `ethernet`

Three supported models. `kind` defaults to `w5500`.

| field | used by | meaning |
|---|---|---|
| `kind` | all | `w5500`, `w6300` or `ch9120` |
| `spi`, `cs` | w5500/w6300 | SPI controller and chip select |
| `uart` | ch9120 | UART controller (0 or 1) |
| `cfg0`, `rst`, `tcpcs` | ch9120 | CH9120 configuration/reset/TCP-select pins |

```yaml
ethernet:
  kind: w6300
  spi: 0
  cs: 17
```

```yaml
ethernet:
  kind: ch9120
  uart: 1
  cfg0: 18
  rst: 19
  tcpcs: 17
```

The CH9120 UART is claimed for the lifetime of the board; another device cannot
use the same controller.

## `wifi`

The CH9120 UART netdev (`kind: ch9120`, default when omitted) or the on-board
CYW43439 gSPI radio (`kind: cyw43439`). The CYW43439 is modelled at its host
pins, so the stock `soypat/cyw43439` driver runs; the CH9120 uses the
host-backed serial protocol and gives TinyGo `net` socket offload.

| field | type | default | meaning |
|---|---|---|---|
| `kind` | string | `ch9120` | `ch9120` or `cyw43439` |
| `reg_on` | GPIO | required for cyw43439 | CYW43439 `WL_REG_ON` |
| `data` | GPIO | required for cyw43439 | CYW43439 `WL_D` |
| `cs` | GPIO | required for cyw43439 | CYW43439 `WL_CS` |
| `clk` | GPIO | required for cyw43439 | CYW43439 `WL_CLK` |
| `mac` | MAC | `02:11:22:33:44:55` | station MAC |
| `ssid` | string | any | accepted SSID |
| `password` | string | any | passphrase |
| `hosts` | map | none | DNS answers: `name: address` or `name: [addr, …]` |
| `dns` | list | `10.0.2.3` | DHCP option 6 servers; the first is the default |
| `dns_rotate` | bool | false | rotate configured answers per query |
| `dns_faults` | map | none | per-server `drop`, `servfail`, `nxdomain` or `{delay: 2s}` |
| `no_hairpin` | bool | false | drop frames sent to the AP MAC for another on-link host |
| `ntp_passthrough` | bool | false | NAT UDP/123 to the real server instead of answering |
| `no_net` | bool | false | radio control only |
| `uart`, `cfg0`, `rst`, `tcpcs` | GPIO | required for CH9120 | transport and pins |

The virtual AP answers DHCP, ARP, DNS and NTP. Every A/AAAA record the host
resolver (or a `hosts` list) returns is included, in order; a `hosts` list is a
round-robin pool when `dns_rotate` is set. DNS servers other than the gateway
get their own ARP MAC; with `no_hairpin` a stack that sends all on-link traffic
to the gateway MAC cannot reach them, while one that ARPs first can. Use
`dns_faults: {10.0.2.4: drop}` to test resolver timeouts and fallbacks.

```yaml
wifi:
  kind: cyw43439
  reg_on: 36
  data: 37
  cs: 38
  clk: 39
  mac: 02:44:53:00:00:02
  ssid: rp2350sim
  password: password
  hosts:
    app.lan: 10.0.2.2
    pool.test: [10.0.2.10, 10.0.2.11]
  dns: [10.0.2.4, 10.0.2.3]
  dns_faults:
    10.0.2.4: drop
  no_hairpin: true
```

The CH9120 form keeps the old fields:

```yaml
wifi:
  uart: 1
  cfg0: 18
  rst: 19
  tcpcs: 17
```

## `ble`

Attaches the virtual CYW43 BLE controller (symbol-hook transport for Pico SDK
BTstack ELFs). The firmware must be an ELF with a symbol table; the emulator
binds the CYW43 HCI symbols by name. Cannot be combined with
`wifi: {kind: cyw43439}`, which already includes its own shared-bus BLE
controller.

| field | type | default | meaning |
|---|---|---|---|
| `addr` | string | `C0:DE:12:34:56:78` | advertised peer address |
| `host_wake` | GPIO | `24` | CYW43 HOST_WAKE pin (Pico W wiring) |
| `seed` | int | `42` | controller PRNG seed |

```yaml
ble:
  addr: "C0:DE:12:34:56:78"
  host_wake: 24
  seed: 42
```

See [ble.md](ble.md) for the stock firmware, flags and pcapng capture.

## `ws2812`

A WS2812B data line decoded from the PIO/GPIO wire timing.

| field | type | default | meaning |
|---|---|---|---|
| `pin` | GPIO | required | data line |

```yaml
ws2812:
  pin: 0
```

## `audio`

An audio decoder for the Audio tab and WAV export. Pins must be distinct and
must not conflict with another device pin.

| field | used by | meaning |
|---|---|---|
| `kind` | all | `i2s`, `pdm` or `pwm` |
| `bclk`, `lrclk`, `data` | i2s | bit clock, word clock, data |
| `data`, `clock` | pdm | data and clock |
| `pin` | pwm | PWM/GPIO audio pin |
| `format` | i2s | `i2s` (Philips, LRCK low = left) or `left` (left-justified, LRCK high = left; PCM5102A FMT high) |
| `bits` | all | sample bits (1–32); `0` auto-detects the I2S slot width from BCLK/LRCK |
| `rate` | all | sample rate; `0` auto-detects I2S LRCK |
| `decimation` | pdm | decimation ratio, default 64 |

```yaml
audio:
  kind: i2s
  bclk: 3
  lrclk: 4
  data: 2
  format: left
  bits: 0
  rate: 0
```

The PCM5102A is a pin-only DAC: `format: left`, `bits: 0` and `rate: 0` match
its FMT pin high, automatic 16/20/24/32-bit detection and LRCK-derived sample
rate.

## `midi`

| field | type | default | meaning |
|---|---|---|---|
| `kind` | `usb` \| `uart` | required | MIDI transport |
| `uart` | 0 \| 1 | for `uart` | UART controller |

```yaml
midi:
  kind: uart
  uart: 1
```

## `psram`

QSPI PSRAM on QMI chip select 1.

| field | type | default | meaning |
|---|---|---|---|
| `size_mb` | 1, 2, 4, 8, 16 | required | device size |
| `cs` | GPIO (0–47) | required | QMI chip select |
| `latency` | int | `0` | extra cycles charged per access |

```yaml
psram:
  size_mb: 8
  cs: 8
  latency: 6
```

## `analog`

Generated analog sources for the Scope tab and the ADC, also applied by the
headless runner in board mode. The same definitions work in headless UI
snapshots.

| field | type | default | meaning |
|---|---|---|---|
| `pin` | GPIO | required | driven pin |
| `wave` | `sine`, `square`, `triangle`, `ramp`, `noise` | `sine` | waveform |
| `hz` | float | `1000` | frequency |
| `amplitude` | float | `1.65` | peak amplitude in volts; defaults with offset |
| `offset` | float | `1.65` | DC offset in volts; defaults with amplitude |

Amplitude and offset both default to 1.65 only when both are omitted. A noise
source ignores `hz`.

```yaml
analog:
  - { pin: 26, wave: sine, hz: 1000, amplitude: 1.65, offset: 1.65 }
  - { pin: 27, wave: ramp, hz: 200, amplitude: 1.65, offset: 1.65 }
  - { pin: 28, wave: noise, amplitude: 1.0, offset: 1.65 }
  - { pin: 29, wave: square, hz: 500, amplitude: 1.65, offset: 1.65 }
```

## `inputs`

Interactive controls on the Board tab. They drive the same pin model the
firmware reads, survive reset, and can be scripted with
`--input ID=on|off|VOLTS|+N|-N`.

Common fields:

| field | type | default | meaning |
|---|---|---|---|
| `kind` | see below | required | control kind |
| `id` | string | required | unique id used by `--input` |
| `label` | string | upper-cased id | panel label |
| `active_low` | bool | `true` | invert the electrical level |

Kinds and their fields:

| kind | fields | notes |
|---|---|---|
| `button` (aliases: `btn`, `pushbutton`) | `pin`, `initial` | momentary; `initial` sets the resting state |
| `switch` (aliases: `slide`, `toggle`) | `pin`, `initial` | latching |
| `encoder` (aliases: `rotary`) | `pin_a`, `pin_b` | two distinct quadrature lines |
| `adc` (aliases: `pot`, `slider`) | `pin` 26–29 (qfn60) / 40–47 (qfn80), `volts`, `min`, `max`, `step` | `min`/`max` default 0/3.3 V, `step` 0.01, `volts` mid-scale |
| `bootsel` | — | at most one; uses QSPI_CSN |

```yaml
inputs:
  - { kind: button, id: btn1, label: BTN 1, pin: 15 }
  - { kind: switch, id: sw1, label: SW 1, pin: 14, initial: false }
  - { kind: encoder, id: enc1, label: ENC 1, pin_a: 12, pin_b: 13 }
  - { kind: adc, id: pot1, label: POT 1, pin: 26, volts: 1.65, step: 0.05 }
  - { kind: bootsel, id: bootsel, label: BOOTSEL }
```

If no `bootsel` input is declared, one is added automatically for every board.
The `bootsel` id is reserved when it is not the BOOTSEL kind.

## `faults`

Board-level deterministic CPU fault triggers. They are installed on a fresh
boot of this board, before the firmware starts running, and use the same fields
as the CLI `-fault` spec. Scenario `fault` steps can add more triggers while the
scenario runs. See the [fault and trap guide](faults.md#fault-injection) for the
complete field rules, fault-kind semantics, windows/skew, snapshots and
summary format.

```yaml
boards:
  - id: fault-lab
    name: Fault-recovery lab
    faults:
      - { pc: main.worker, kind: reg-bitflip, reg: r3, bit: 7, when: after, nth: 2 }
      - { core: 1, pc: 0x10000200, kind: skip, nth: 1 }
    scenarios:
      - name: counter-recovery
        steps:
          - wait_console: "ready"
          - fault: { pc: main.verify, kind: opcode-bitflip, bit: 4, nth: 5 }
          - wait: 100ms
          - assert_console: "recovered"
```

| field | meaning |
|---|---|
| `pc` | required instruction address (hex) or ELF symbol; symbols resolve at runtime |
| `kind` | required: `skip`, `reg-zero`, `reg-ones`, `reg-bitflip`, `opcode-bitflip`, `pc-skew` or `fetch-skew` |
| `core` | `0` (default) or `1` |
| `nth` | 1-based executed occurrence of `pc` (default `1`) |
| `reg` | `r0`..`r14`; required for `reg-zero`, `reg-ones`, `reg-bitflip` |
| `bit` | `0`..`31`; required for `reg-bitflip` and `opcode-bitflip` (for `opcode-bitflip`, bits `16`..`31` flip the second halfword of a 32-bit instruction and are a no-op on a 16-bit instruction) |
| `when` | `before` (default) or `after`; register faults only |
| `skew` | even nonzero signed byte offset in `-4096..4096`; required for `pc-skew`/`fetch-skew` |
| `window` | `skip`/`opcode-bitflip` burst length (default `1`): trigger plus next `N-1` executed instructions; cancelled by exception entry/return |

Board faults are installed at boot and combined with CLI `-fault` specs. A
scenario `fault` step arms its trigger when that step runs, so `nth` counts
occurrences from that point. Unresolved symbols, duplicate `(core, pc, nth)`
triggers, or a newly armed trigger that would fire on the same execution as an
existing pending trigger fail board loading or the scenario step with a clear
error. Faults are
architectural effect models without a pipeline or sub-cycle timing model; see
the [fault and trap guide](faults.md#fault-injection) for fault semantics,
skew/window limits, snapshots, logging and the summary JSON.

## `traps`

Sentinel instruction addresses that should never be reached in normal
operation, for example the end of a NOP sled placed after a protected function.
They are checked before fetch; reaching one stops the run with a `trap hit`
record and summary entry (CLI exit code 7). See the
[fault and trap guide](faults.md#trapsentinel-oracle) for the full oracle behavior,
logs, summary and MCP fields.

```yaml
boards:
  - id: trap-lab
    traps:
      - { pc: main.worker_sled_end, label: worker_guard }
      - { pc: 0x10000200, core: 1, label: core1_guard }
    scenarios:
      - name: arm-later
        steps:
          - wait_console: "ready"
          - trap: { pc: main.commit_sled_end, core: 0, label: commit_guard }
```

| field | meaning |
|---|---|
| `pc` | required instruction address (hex) or ELF symbol; must be halfword-aligned |
| `core` | optional `0` or `1`; omit to watch both cores |
| `label` | optional name reported in logs and summary (defaults to `pc`) |

Boards boot with `traps:` installed; a board selected before firmware loads waits
until a firmware image exists. Traps are host-side configuration and are not
serialized in snapshots. Unresolved symbols and overlapping duplicate addresses
fail board loading or the scenario step. See the
[fault and trap guide](faults.md#trapsentinel-oracle).

## `scenarios`

Named runs of touch, board-control and console actions. They run on the
emulator's virtual clock, so a scenario is deterministic and the same steps work
headlessly and in the desktop UI.

```yaml
scenarios:
  - name: tap-centre
    description: Wait for the demo, tap the centre target and check its report
    steps:
      - wait_console: "touchlcd lcd ready"
      - tap: { target: centre, hold: 150ms }
      - wait: 100ms
      - assert_console: "touchlcd touch"
  - name: controls
    description: Press the button, flip the switch, turn the encoder
    steps:
      - wait_console: "inputs:"
      - button: { id: btn1, hold: 120ms }
      - switch: { id: sw1, on: true }
      - encoder: { id: enc1, steps: 2, interval: 20ms }
```

Steps run in order. Durations are Go durations (`150ms`, `1.5s`) or bare
milliseconds. Touch coordinates are **display** pixels; prefix a point with
`native:` to address the controller frame directly, or use a `targets` id.

| step | value | meaning |
|---|---|---|
| `wait` | duration | sleep for that much virtual time |
| `wait_console` | text or `{text, timeout}` | wait until the text appears **after this step starts** |
| `wait_frame` | N | wait for N new LCD draw commands |
| `wait_pixels` | N | wait for N new stored pixels |
| `wait_pixel` | `{x, y, color, tolerance, timeout}` | wait until a display pixel matches |
| `tap` | `id`, `x,y`, or `{target/x/y, native, hold, gesture}` | press and release; default hold 80 ms |
| `drag` / `swipe` | `{from, to, duration, interval, gesture}` | interpolated contact across the panel |
| `press` / `release` | input id | hold or release a button/BOOTSEL |
| `button` | `id` or `{id, hold}` | press and release a button |
| `switch` | `{id, on}` | set a slide switch |
| `encoder` | `{id, steps, interval}` | one quadrature phase per step; four make a detent |
| `adc` | `{id, volts}` | set the pot/slider voltage |
| `bootsel` | `on`/`off`/`{hold}` | latch or pulse BOOTSEL |
| `console` | text | send bytes to USB CDC and UART0 (`\n`, `\r`, `\xNN`) |
| `screenshot` | path | write the current LCD frame as PNG |
| `assert_console` | text | fail unless the whole console buffer contains the text |
| `assert_pixel` | `{x, y, color, tolerance}` | fail unless the pixel matches |
| `assert_pin` | `{pin, level}` | fail unless a GPIO is `high` or `low` |
| `fault` | a fault mapping (same fields as `faults[]`) | arm an additional deterministic CPU fault trigger |
| `trap` | a trap mapping (same fields as `traps[]`) | arm an additional sentinel address |
| `log` | text | write a line to the scenario log |

`gesture` is one of `click`, `double`, `long`, `up`, `down`, `left`, `right`.
Plain taps do not set a gesture register; request one explicitly when firmware
reads the CST816D gesture byte.

`wait_console` is relative to the step: it does not match text printed before
the step began. Use `assert_console` (whole buffer) after a tap or a `wait` to
check output the firmware already produced.

From the command line, `-scenario NAME` runs a named scenario and `-do` adds
inline steps (repeatable). `-list-scenarios` shows the names. The same flags
exist on `rp2350sim-ui`, where `--lcd-targets` also draws the target boxes.

```sh
rp2350sim -board touch-lcd2 -fw build/touchlcd.elf -seconds 3 -scenario tap-centre
rp2350sim -board pico2-inputs -fw inputs.elf -seconds 5 -scenario demo
rp2350sim -board touch-lcd2 -fw build/touchlcd.elf -seconds 2 \
  -do "wait-console:touchlcd lcd ready" -do "tap:centre,hold=150ms"
```

A failed assertion or an unfinished script exits with code 6 (see
`docs/cli.md`).

The full step reference, inline DSL and UI recorder are in
[automation.md](automation.md).

## `logic`

Hints for the Logic tab decoders. Pins are observed, not claimed by a device;
they must still be inside the selected package. `miso` and `cs` are optional for
SPI. The 2 MHz sampler runs while the Logic tab is open or a trigger is armed,
so a board can declare the hints without slowing the other tabs.

```yaml
logic:
  uart: { bus: 0, tx: 0, rx: 1, baud: 115200 }
  i2c:  { bus: 0, sda: 4, scl: 5 }
  spi:  { bus: 0, sck: 18, mosi: 19, miso: 16, cs: 17 }
```

| protocol | fields |
|---|---|
| `uart` | `bus` 0/1, `tx`, `rx`, `baud` (positive) |
| `i2c` | `bus` 0/1, `sda`, `scl` |
| `spi` | `bus` 0/1, `sck`, `mosi`, optional `miso`, optional `cs` |

## `serial`

Expose a hardware UART over TCP for the Console tab.

| field | type | default | meaning |
|---|---|---|---|
| `uart` | 0 \| 1 | required | hardware UART |
| `listen` | address | `127.0.0.1:0` | TCP listen address |

```yaml
serial:
  - uart: 1
```

An empty `listen` asks the kernel for a free port, shown in the Console tab.

## `i2c_tcp` and `spi_tcp`

Expose a bus to an external Bus Pirate token client. `listen` and `connect` are
mutually exclusive; with neither, the bridge listens on `127.0.0.1:0`.

```yaml
i2c_tcp:
  - bus: 0
    addrs: [0x50]
    listen: 127.0.0.1:0
spi_tcp:
  - bus: 0
    cs: 17
    connect: 127.0.0.1:39480
```

| key | fields |
|---|---|
| `i2c_tcp` | `bus` 0/1, `addrs` (at least one 7-bit address), `listen` xor `connect` |
| `spi_tcp` | `bus` 0/1, `cs`, `listen` xor `connect` |

Every address is registered on the emulated I2C bus, so duplicate addresses and
conflicts with `touch`, `imu` or presets are rejected.

## `i2c_presets` and `spi_presets`

Attach a built-in device model directly, with no TCP bridge.

```yaml
i2c_presets:
  - { bus: 0, preset: bme280, addr: 0x76 }
  - { bus: 0, preset: ssd1306, addr: 0x3c }
  - { bus: 0, preset: mpu6050, addr: 0x68 }
spi_presets:
  - { bus: 0, cs: 17, preset: w25q16 }
```

| key | fields |
|---|---|
| `i2c_presets` | `bus` 0/1, `preset`, `addr` (`0` selects the model's first address), optional `int`/`int_a`/`int_b`/`sqw` pins, `file`, `inputs`, `pullups`, `toggle_ms`, `wr_ms`, `temp`, `rh` |
| `spi_presets` | `bus` 0/1, `cs`, `preset`, optional `volts` |

Built-in presets:

| name | kind | addresses | state shown in the Bus tab |
|---|---|---|---|
| `bme280` | I2C | `0x76`, `0x77` | — |
| `mpu6050` | I2C | `0x68`, `0x69` | — |
| `ssd1306` | I2C | `0x3c`, `0x3d` | — |
| `at24cx` | I2C | `0x50`–`0x57` | size, pointer, writes, hex around pointer |
| `mcp23017` | I2C | `0x20`–`0x27` | port inputs/outputs/dir, INTF, IOCON, IRQs, input toggles |
| `pca9685` | I2C | `0x40`–`0x4f` | frequency, prescale, sleep/awake, 16 pulse widths |
| `sht4x` | I2C | `0x44`, `0x45` | temperature, humidity, measurements, heater/window |
| `ds3231` | I2C | `0x68` | UTC time, control/status, SQW/INT, alarm count |
| `pcf85063` | I2C | `0x51` | UTC time, control/status, packed alarm, INT |
| `w25q16` | SPI | any CS | — |
| `mcp3008` | SPI | any CS | VREF, sample count, 8 channel voltages and counts |

`at24cx` accepts `file` to persist the array across runs; `wr_ms` selects the
write-cycle time (the default 2 ms matches the TinyGo driver's wait, the
datasheet allows up to 10 ms at 3.3 V). `mcp23017` seeds `inputs`/`pullups`,
drives `int` (or separate `int_a`/`int_b`) and flips GPA0 every `toggle_ms`
for interrupt tests. `ds3231` needs `sqw` for the INT/SQW pin and runs on
virtual time; `pcf85063` uses `int` for its active-low interrupt pin and runs
on virtual time; `sht4x` takes `temp`/`rh` and `pca9685` accepts any address
from `0x40` to `0x4f`. `mcp3008` takes up to eight `volts` values (0..5 V).

```yaml
i2c_presets:
  - { bus: 0, preset: mcp23017, addr: 0x20, int: 21, inputs: 0x0001, toggle_ms: 500 }
  - { bus: 0, preset: at24cx, addr: 0x50, file: build/eeprom.bin }
  - { bus: 1, preset: ds3231, addr: 0x68, sqw: 22 }
spi_presets:
  - { bus: 0, cs: 20, preset: mcp3008, volts: [0.25, 0.5, 1.0, 1.5] }
```

The embedded `pico2-devicelab` board wires the device-lab models (MCP23017,
PCA9685, SHT4x, AT24C, DS3231, MCP3008 and W25Q16); `pico2-presets` wires the
default four, and the LCD-4 boards attach `pcf85063`.

Run `rp2350sim -list-presets` for the current list.

## `onewire`

A timed 1-Wire bus on one GPIO. The model drives the line through the chip's
pin state and schedules slots/deadlines on the virtual clock.

```yaml
onewire:
  - { pin: 6, type: ds18b20, temperature: 22.5 }
```

| key | type | default | meaning |
|---|---|---|---|
| `pin` | GPIO | required | 1-Wire data line |
| `type` | `ds18b20` | `ds18b20` | device model |
| `temperature` | float | `22.5` | reported Celsius value |

Only one device per pin is supported; duplicate pins are a validation
error.

## `dht` and `ultrasonic`

```yaml
dht:
  - { pin: 6, kind: dht22, humidity: 45, temperature: 23 }
ultrasonic:
  - { trig: 6, echo: 7, distance_cm: 100 }
```

| key | type | default | meaning |
|---|---|---|---|
| `dht[].pin` | GPIO | required | data line |
| `dht[].kind` | `dht11` \| `dht22` | `dht22` | protocol |
| `dht[].humidity` | float | `45` | percent |
| `dht[].temperature` | float | `23` | Celsius |
| `ultrasonic[].trig` | GPIO | required | trigger output |
| `ultrasonic[].echo` | GPIO | required | echo input |
| `ultrasonic[].distance_cm` | float | `100` | measured distance |

## `gps`

```yaml
gps:
  uart: 1
  lat: 45.5017
  lon: -73.5673
  altitude: 82
  speed_mps: 3.2
  course: 270
  satellites: 9
  fix: true
  rate_ms: 1000
```

| key | type | default | meaning |
|---|---|---|---|
| `uart` | 0 \| 1 | required | output UART |
| `lat`, `lon` | float | `45.5017`, `-73.5673` | position |
| `altitude` | float | `82` | metres |
| `speed_mps` | float | `0` | speed over ground in m/s; non-zero moves the position along `course` each sentence interval |
| `course` | float | `0` | RMC course |
| `satellites` | int | `9` | GGA satellite count |
| `fix` | bool | `true` | GGA/RMC fix state |
| `rate_ms` | int | `1000` | sentence period, minimum 50 |

## `can`

```yaml
can:
  bus: 0
  cs: 17
  int: 20
  peer_id: 0x123
  reply_id: 0x124
```

| key | type | default | meaning |
|---|---|---|---|
| `bus` | 0 \| 1 | required | SPI controller |
| `cs` | GPIO | required | MCP2515 chip select |
| `int` | GPIO | `-1` | optional active-low interrupt |
| `peer_id` | int | `0x123` | peer request ID |
| `reply_id` | int | `peer_id + 1` | peer response ID |

The peer increments the data bytes of a matching request. Classic CAN only;
CAN FD is not modelled yet.

## `nrf24`

```yaml
nrf24:
  bus: 0
  cs: 17
  ce: 20
  irq: 21
  channel: 76
  ack: true
  address: e7e7e7e7e7
```

| key | type | default | meaning |
|---|---|---|---|
| `bus` | 0 \| 1 | required | SPI controller |
| `cs` | GPIO | required | SPI chip select |
| `ce` | GPIO | required | CE pin (RX/TX mode) |
| `irq` | GPIO | none | optional active-low IRQ |
| `channel` | int | `76` | RF channel 0-127 |
| `ack` | bool | `true` | the scripted peer acknowledges transmissions |
| `address` | hex | any | optional 3-5 byte peer address filter |

The radio air is scripted through the scenario steps `nrf24`, `wait_nrf24` and
`assert_nrf24`; see [automation](automation.md). `ack: false` makes the next
transmission exhaust its retries and report `MAX_RT`. The nRF24 tab shows the
live state.

## `otp`

Pre-programs the antifuse array before boot, so an unmodified production
firmware reads its factory-burned key from OTP. The file uses the same JSON as
the runner's `-otp`/`-otp-dump`: `{"rows":[{"row":1024,"data":"0xfa1a"}]}`.
`data` is 16 bits and gets a fresh Hamming ECC; `raw` is the 24-bit fuse value
written verbatim.

| field | type | default | meaning |
|---|---|---|---|
| `file` | path | none | seed rows; relative to this yaml |
| `rows` | list | empty | inline rows merged after `file` |
| `persist` | path | none | backing file for fuses written at runtime |

Each inline row has `row` and exactly one of `data` (16 bits) or `raw` (24
bits). Inline rows override a row from the file; an existing persist file
overrides both, because it is the device's current fuse state.

```yaml
boards:
  - id: ds-poe-eth-nrf
    ethernet: { kind: w6300, spi: 0, cs: 17 }
    otp:
      file: ../device/otp.json
      rows:
        - { row: 0x400, data: 0xfa1a }
      persist: ../build/otp-ds-poe.json
```

`persist` is read on startup and wins over `file` and the inline `rows`; it
does not have to exist yet, and when it does `file` is not read. After a fuse
or lock change the UI writes the whole array there, so a firmware provisioning
flow survives closing the window. `--otp PATH` on
`rp2350sim-ui` overrides `file` for the session and disables `persist`, so
alternate device images are not mixed.

The seed is applied when a board is selected. Reset, Load and `--watch`
reloads keep the programmed rows (fuses survive a power cycle); switching
boards or using `--otp` starts from a fresh array. A seed is written before
boot and never clears a fuse.

The browser build has no host filesystem, so `otp:` is ignored there; see
[wasm.md](wasm.md).

## `i2c_plugins`, `spi_plugins` and `serial_plugins`

Scripted device models are files: a `.lua` script runs in the bundled Lua
wasm runtime, or a `.wasm` module implements the device ABI directly. The
complete plugin guide is [plugins.md](plugins.md).

```yaml
i2c_plugins:
  - bus: 0
    addr: 0x76
    name: bme280
    file: plugins/examples/bme280.lua      # desktop
    url: plugins/examples/bme280.lua       # browser
    config: { seed: 1 }

spi_plugins:
  - { bus: 0, cs: 17, file: plugins/examples/w25q16.lua }

serial_plugins:
  - uart: 1
    file: plugins/examples/uart-modem.lua
    config: { baud: 115200 }
```

| key | fields |
|---|---|
| `i2c_plugins` | `bus` 0/1, `addr` (7-bit), `file` and/or `url`, optional `name`, `config` |
| `spi_plugins` | `bus` 0/1, `cs`, `file` and/or `url`, optional `name`, `config` |
| `serial_plugins` | `uart` 0/1, `file` and/or `url`, optional `name`, `config`, `pins` |

`file` is the desktop path and `url` is the browser source; provide the one
your target needs. A relative `file` is resolved against the custom
`boards.yaml` directory. `config` is a Lua table for `.lua` files and JSON for
`.wasm` files.

`pins` maps logical plugin lines to GPIOs, for example
`{ irq: 20, reset: 21 }`; the plugin can read/write them through its host API.
Plugin addresses, chip selects and UARTs follow the same conflict rules as
presets and bridges.

## Validation rules

The loader rejects a board file at startup when an id is missing or duplicated,
or when any of these conflicts exist:

- **Pins** must be in the selected package (0–29 for `qfn60`, 0–47 for
  `qfn80`), and device pins cannot be reused. The LCD and touch resets may share
  one GPIO.
- **SPI** bus must be 0 or 1. Two devices may share a bus only with different
  chip selects; one GPIO cannot be a chip select on both controllers.
- **I2C** must be a 7-bit address (0x08–0x77) and unique per bus across touch,
  IMU, TCP bridges, presets and plugins. The bus must be 0 or 1.
- **UART** must be 0 or 1. CH9120, virtual Wi-Fi, GPS and `serial_plugins` each
  claim their UART exclusively.
- **Wi-Fi and BLE**: a board cannot declare both `wifi: {kind: cyw43439}` and
  `ble:` (the CYW43439 gSPI device already models shared-bus BLE).
- **Touch geometry** must match the LCD's native geometry after rotation.
- **Audio** pins must be distinct and must not be another device pin; `bits`
  is 1–32, `rate` and `decimation` are positive (defaults 48000 and 64).
- **Flash** `flash_size_mb` must be 0 (default 16 MiB), 1, 2, 4, 8, 16 or
  32; a 32 MiB part uses QMI CS1 and cannot be combined with `psram`.
- **PSRAM** `size_mb` must be 1, 2, 4, 8 or 16; `cs` must be `0..47`;
  `latency` cannot be negative.
- **Scope** pins must be unique and inside the package; at most 16.
- **Inputs** need unique ids and non-conflicting pins. ADC pins are the
  package range (26–29 on qfn60, 40–47 on qfn80). There is at most one
  `bootsel`; the id is reserved when
  it is another kind.
- **Plugins** need a `file` or `url`, a valid slot, and cannot reuse an I2C
  address, SPI chip select or UART already claimed by another device.
- **OTP** rows must be 0–4095, `data` at most 16 bits and `raw` at most 24
  bits. `file` must exist unless an existing `persist` file provides the rows;
  a `persist` target may not exist yet.

Unknown YAML keys are ignored by the parser, so use the exact names above.

## Complete example

A custom RP2350A board with an LCD, shared-reset touch, IMU, SD card, BME280,
signal sources, controls and logic hints:

```yaml
boards:
  - id: custom-lcd
    name: Custom RP2350A LCD board
    description: ST7789 + touch + IMU + SD + BME280 + scope sources
    package: qfn60
    scope: [0, 1, 26, 27]

    lcd:
      spi: 1
      cs: 9
      dc: 8
      rst: 12
      width: 240
      height: 135
      rotation: 90
      backlight: 25
    touch:
      bus: 0
      addr: 0x15
      int: 29
      rst: 12          # shared LCD reset
      width: 135
      height: 240
      rotation: 90
    imu:
      bus: 0
      addr: 0x6b
      int: 14
    battery:
      pin: 28
      divider: 3

    sd:
      spi: 0
      cs: 23
      dir: sdcards/custom-lcd

    i2c_presets:
      - { bus: 0, preset: bme280, addr: 0x76 }
    i2c_plugins:
      - { bus: 0, addr: 0x77, file: plugins/examples/bme280.lua }
      - { bus: 0, addr: 0x68, file: plugins/examples/mpu6050.lua }
    ws2812:
      pin: 4

    analog:
      - { pin: 27, wave: sine, hz: 1000, amplitude: 1.65, offset: 1.65 }

    inputs:
      - { kind: button, id: btn1, label: BTN 1, pin: 15 }
      - { kind: switch, id: sw1, label: SW 1, pin: 16 }
      - { kind: encoder, id: enc1, pin_a: 17, pin_b: 18 }
      - { kind: adc, id: pot1, pin: 26, volts: 1.65, step: 0.05 }

    logic:
      uart: { bus: 0, tx: 0, rx: 1, baud: 115200 }
```

Start the UI with `RP2350SIM_BOARDS=./custom-boards.yaml rp2350sim-ui`, or copy
the entry into `internal/board/boards.yaml` and rebuild.

## Scenarios with YAML anchors

A scenario is the same board with one device changed: a healthy battery, a low
battery, a gauge that starts failing, a corrupt flash. YAML anchors and merge
keys (`<<`) let one base board feed several variants. The parser is
`gopkg.in/yaml.v3`, so both are native.

```yaml
boards:
  - &sensor-node
    id: node-ok
    name: Sensor node — healthy
    package: qfn80
    lcd: { spi: 1, cs: 9, dc: 8, rst: 12, width: 240, height: 135, rotation: 90 }
    sd: &sd
      spi: 0
      cs: 23
      dir: sdcards/node-ok
    i2c_plugins:
      - { bus: 0, addr: 0x36, file: plugins/fuel-gauge.lua, config: { soc: 60 } }

  - <<: *sensor-node
    id: node-low-battery
    name: Sensor node — low battery
    sd:
      <<: *sd
      dir: sdcards/node-low-battery
    i2c_plugins:
      - { bus: 0, addr: 0x36, file: plugins/fuel-gauge.lua, config: { soc: 2 } }

  - <<: *sensor-node
    id: node-gauge-fault
    name: Sensor node — gauge fails after 3 reads
    i2c_plugins:
      - { bus: 0, addr: 0x36, file: plugins/fuel-gauge-faulty.wasm, config: { fail_after: 3 } }
```

Rules to remember:

- **Merge is shallow.** `<<: *sensor-node` copies top-level keys. A nested
  `sd:` in a variant replaces the base `sd`; anchor the nested mapping
  (`sd: &sd`) and merge it explicitly when you need a partial override.
- **Sequences are replaced, not merged.** A variant's `i2c_plugins:` replaces
  the base list. For a base list plus one extra, repeat the list or use item
  anchors (`- *gauge`, `- *extra`).
- **Every variant needs a unique `id`.** The base entry is a real board (here
  the healthy scenario) unless you put the anchor under a top-level
  `templates:` mapping, which the loader ignores.
- **`-check-boards` follows merge keys and aliases.** A merged base is checked
  against the board schema, so an unknown field in a template is still
  reported at the template's line.
- **The UI lists every variant.** Point `RP2350SIM_BOARDS` at the scenario file
  to reproduce a CI failure interactively; the CLI selects one with `-board`.

A CI matrix can then run the same firmware against each fixture; see the
[workflow guide](workflow_guide.md#scenarios).
