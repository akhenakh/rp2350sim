# Developer workflow: from your board to a green CI

This guide follows one developer through a complete project: a custom RP2350
board with a CYW43439 radio, a small LCD, an I2C battery gauge and a microSD
card. You will describe the board once, bring the firmware up in the UI, turn
the same firmware into headless assertions, and run those assertions in CI.

The point is not to learn every flag. It is to build a reliable loop:

1. **Describe the hardware** in `boards.yaml`.
2. **See it run** in the UI.
3. **Assert it** with the CLI.
4. **Repeat it** in CI.

The UI and the CLI share the same emulator. The UI is the board you can look
at; the CLI is the board you can script. `boards.yaml` is the hardware
description for the UI. The CLI uses flags, not the YAML, so the last step is
learning the mapping between the two.

> **A note on scope.** The UI can describe any wiring. The CLI covers the
> built-in board wirings and the configurable I2C/SPI/UART devices. The example
> below deliberately uses wiring the CLI already knows (the GEEK LCD, the GEEK
> SD card and the Plus-W CYW43439 pins) so the same board can be tested in
> both. If your board uses a different pinout, use the UI for bring-up and
> snapshots; see [peripherals.md](peripherals.md) for the CLI's device flags.

## 1. Draw the board once

Start with the schematic, not with YAML. Make a list:

- the RP2350 package: RP2350A (QFN-60, 30 GPIOs) or RP2350B (QFN-80, 48 GPIOs);
- each bus and its pins (SPI0/1, I2C0/1, UART0/1);
- one chip select per SPI device;
- each I2C address;
- ADC pins, resets, interrupts and backlights.

For our board:

| part | bus | pins | notes |
|---|---|---|---|
| ST7789 LCD | SPI1 | SCK 10, MOSI 11, CS 9, DC 8, RST 12, backlight 25 | 240×135, rotated 90° |
| microSD | SPI0 | SCK 18, MOSI 19, MISO 16, CS 23 | FAT16 |
| CYW43439 | gSPI | REG_ON 36, DATA 37, CS 38, CLK 39 | Wi-Fi + BLE |
| fuel gauge | I2C0 | SDA 4, SCL 5 | address `0x36` |
| status LED | GPIO | GP25 | optional |

Now translate that table into a board. Put the file at the root of your
firmware project, next to `go.mod`:

```yaml
# my-board.yaml
boards:
  - id: my-sensor-node
    name: My Sensor Node
    description: RP2350B · CYW43439 on GP36–39 · 240×135 LCD · I2C fuel gauge · microSD
    package: qfn80
    scope: [36, 37, 38, 39]

    lcd:
      spi: 1
      cs: 9
      dc: 8
      rst: 12
      width: 240
      height: 135
      rotation: 90
      backlight: 25

    sd:
      spi: 0
      cs: 23
      dir: sdcards/my-sensor-node

    i2c_plugins:
      - bus: 0
        addr: 0x36
        name: fuel-gauge
        file: plugins/fuel-gauge.lua

    wifi:
      kind: cyw43439
      reg_on: 36
      data: 37
      cs: 38
      clk: 39
      ssid: rp2350sim
      password: password
      hosts:
        api.lan: 10.0.2.2

    logic:
      spi: { bus: 0, sck: 18, mosi: 19, miso: 16, cs: 23 }
      i2c: { bus: 0, sda: 4, scl: 5 }
```

What each block buys you:

- **`package: qfn80`** selects the RP2350B pin range (GP0–47). A QFN-60 board
  must keep every pin at 29 or below; the loader rejects the rest.
- **`lcd`** attaches the ST7789 model. `width`/`height` are the logical size
  *after* `rotation`; the model handles the native addressing.
- **`sd`** packs a host directory into a FAT16 image at startup and mirrors
  firmware writes back. Use `image:` instead of `dir:` for a raw card image.
  The two are mutually exclusive.
- **`i2c_plugins`** attaches a scripted device with no TCP bridge. The Lua file
  is resolved relative to this YAML.
- **`wifi`** attaches the CYW43439 at its host pins. The virtual AP answers
  DHCP, ARP, DNS and NTP; `hosts` adds names your firmware can resolve.
- **`logic`** only tells the Logic tab how to decode pins. It does not attach
  anything.

### The I2C battery gauge

There is no generic "I2C battery" key because every gauge has a different
register map. The built-in `battery:` key is the resistor-divider form on an
ADC pin:

```yaml
battery:
  pin: 26      # ADC0
  divider: 3
  volts: 3.9
```

If your gauge really is I2C, model it with a plugin. This is a complete
MAX17048-shaped example: two 16-bit registers, big-endian, address `0x36`.

```lua
-- plugins/fuel-gauge.lua
return {
  new = function(config)
    local d = { ptr = 0, first = true, regs = {} }
    d.regs[0x02], d.regs[0x03] = 0x3C, 0x00 -- 60.00 % state of charge
    d.regs[0x04], d.regs[0x05] = 0xC3, 0x00 -- 3.9 V at 78.125 uV/LSB
    function d:i2c_begin(addr) d.first = true end
    function d:i2c_write(b)
      if d.first then d.ptr = b; d.first = false
      else d.regs[d.ptr] = b; d.ptr = (d.ptr + 1) % 256 end
      return true
    end
    function d:i2c_read()
      local v = d.regs[d.ptr] or 0
      d.ptr = (d.ptr + 1) % 256
      return v, true
    end
    function d:i2c_end() end
    return d
  end,
}
```

The plugin's four methods match the bus: a write selects the register pointer,
a read returns bytes and auto-increments. The Bus tab shows every transaction;
the firmware sees a normal I2C device. The full ABI is in
[plugins.md](plugins.md).

### Validate the board before you boot

The loader fails early, with a readable error, instead of letting the firmware
mysteriously hang:

```sh
RP2350SIM_BOARDS=./my-board.yaml rp2350sim-ui --list-boards
```

You should see your board in the list. Then start the UI:

```sh
RP2350SIM_BOARDS=./my-board.yaml rp2350sim-ui --board my-sensor-node build/app.elf
```

Common first-run errors:

| message | cause | fix |
|---|---|---|
| `... conflicts with ... on GPn` | two devices or controls use one pin | move one, or share only the LCD/touch reset |
| `... both use GPn` | duplicate chip select | one CS per SPI device |
| `... address 0x.. is not 7-bit` | I2C address is 8-bit | drop the read/write bit |
| `... pin must be 0..29` | QFN-60 board with a GP30+ pin | use `package: qfn80` or move the pin |
| `... geometry` | LCD and touch disagree after rotation | set touch `width`/`height` to the native panel size |
| device silently absent | an unknown YAML key is ignored | copy the exact key names from [boards-yaml.md](boards-yaml.md) |

One wiring rule that catches almost everyone: **drive every chip select high
before the first SPI transfer**. A shared bus with a floating CS makes the
wrong device answer, and the symptom looks like a broken driver. The device-lab
example caught exactly this with a W25Q16 sharing SPI0 with an MCP3008.

## 2. Boot it in the UI

Build the firmware as usual. TinyGo:

```sh
tinygo build -target=pico2 -o build/app.elf .
```

For a Pico SDK C project the output is an ELF from CMake; nothing changes at
run time.

Start the UI with the board selected and `--watch`, so a rebuild reloads the
machine:

```sh
RP2350SIM_BOARDS=./my-board.yaml rp2350sim-ui \
  --board my-sensor-node --watch build/app.elf
```

In another terminal, rebuild after each edit:

```sh
tinygo build -target=pico2 -o build/app.elf .
```

The UI notices the new ELF and restarts the machine. This is the fastest loop
you have: no flashing, no serial adapter, no board on the desk.

### The first five minutes

Open these tabs in order; each one answers a different question.

1. **Console** — is the firmware alive? This is UART0 and the USB CDC console.
   If it is blank, stop here; nothing else matters yet.
2. **Board / GPIO** — are the pins where you think they are? The GPIO table
   shows the function, direction and level of every pin.
3. **Sensors** — the SD card, the battery divider, the IMU and the touch
   controller, when the board declares them.
4. **LCD** — the framebuffer. A blank panel here with a live console usually
   means CS/DC/RST or a rotation problem, not a broken driver.
5. **Wi-Fi** (or **Ethernet**) — the link, DHCP lease, DNS answers and live NAT
   flows. This is where "it joins but cannot reach the server" becomes
   obvious.
6. **Bus** — I2C and SPI transactions, plus the live state of presets and
   plugins. This is the protocol oscilloscope.
7. **Logic** and **Scope** — pins over time. Arm a trigger and capture a UART
   frame or an I2C transaction.
8. **Debug**, **Profile**, **Trace** — when you need to stop, count or watch.

Useful startup flags:

| flag | why |
|---|---|
| `--run 2` | advance two virtual seconds before the first frame (deterministic) |
| `--paused` | load but do not execute until you press Run |
| `--tab lcd` | open straight to the interesting tab |
| `--png shot.png` | render one settled frame and exit, for docs and CI |
| `--turbo` | run as fast as the host allows instead of pacing to real time |
| `--input btn1=on` | press a declared control before the first frame |
| `--fps 4` | rebuild the UI a few times a second for a clock-like display |

If the firmware does not exist yet, the board is still inspectable: the pins,
wiring and tabs are there, the CPU is parked, and nothing runs.

## 3. Bring the peripherals up one at a time

The temptation is to boot everything at once. Resist it. Each device adds a
way for the YAML and the firmware to disagree. Add one, verify it, commit, move
on.

### Console first

Make the firmware print a banner and a version. Everything else is diagnosable
only if you can see output.

### I2C devices

Run your bus scan. If the gauge is absent, open the **Bus** tab and watch the
address phase: a NACK is a wiring/address problem, an ACK with wrong data is a
register problem. When the real part is not on your desk, attach a preset, a
plugin, or a Bus Pirate bridge instead of changing the firmware. The same
`plugins/fuel-gauge.lua` works in the UI and on the CLI.

### LCD

The **LCD** tab is a full GRAM, not a screenshot of the last command. If the
image is there but shifted or mirrored, check `width`/`height` versus
`rotation`; with 90°/270° the native panel is portrait. For CI, export it:

```sh
RP2350SIM_BOARDS=./my-board.yaml rp2350sim-ui --board my-sensor-node \
  --run 2 --tab lcd --png build/lcd.png build/app.elf
```

Put the PNG in the build artifacts. A human can spot a regression in one
glance.

### microSD

Back the card with a host directory (`dir:`) while developing: `ls` the
directory, edit a file, run the firmware, and the firmware's writes appear back
on the host. Use `image:` for a fixed release image. If the card is not seen,
check the CS pin first, then the FAT image, then the SPI mode.

### Wi-Fi

The virtual AP is a real little network: DHCP, ARP, DNS and NTP. `hosts:` gives
your firmware names it can resolve without a real resolver. The Wi-Fi tab
shows the host address to connect to when the firmware listens on a port, so a
host client can reach the guest.

For BLE, the CYW43439 has two transports:

- the TinyGo `soypat/cyw43439` path uses the `wifi: kind: cyw43439` model and
  the shared-memory BLE rings;
- stock Pico SDK BTstack uses `ble:` (symbol hooks), because the SDK's
  PIO/DMA Wi-Fi transport is not modelled.

See [ble.md](ble.md) for the stock firmware and the pcapng capture.

### Controls and analog

Declare a button or a potentiometer under `inputs:` and script it from the UI:

```sh
rp2350sim-ui --board my-sensor-node --input btn1=on --input pot1=1.2 ...
```

Inputs survive reset and are applied before the first frame. This is how you
test "hold the button during boot" without a finger on the board.

## 4. From the UI to the CLI

The UI is for eyes. The CLI is for assertions. It runs the same emulator with
no window and no graphics.

```sh
rp2350sim -fw build/app.elf -seconds 5
```

The output contract matters:

- **stdout** is the firmware console, nothing else;
- **stderr** is emulator diagnostics and the run summary;
- exit code **3** means the core halted (an unimplemented instruction or
  unmapped MMIO), **4** means an expectation was missing, **5** means the wall
  clock ran out.

A useful smoke test is three lines:

```sh
rp2350sim -fw build/app.elf -seconds 5 -quiet \
  -expect "boot: ok" \
  -expect "wifi: connected" \
  -stop-on-expect \
  -summary-file summary.json \
  > firmware.log
```

`-stop-on-expect` ends the run as soon as every `-expect` matched, so a
successful firmware does not wait for the whole virtual second budget.

### Map the board to flags

The CLI does **not** read `boards.yaml`. For this board, the mapping is:

| `boards.yaml` | CLI |
|---|---|
| `package: qfn80` | `-rp2350b` |
| `lcd` (GEEK wiring) | `-lcd -lcd-png lcd.png` |
| `sd` | `-sd -sd-dir sdcards/my-sensor-node` |
| `i2c_plugins` | `-i2c-plugin 0:0x36=plugins/fuel-gauge.lua` |
| `wifi` (Plus-W pins) | `-cyw43439 -cyw43439-pins plusw -cyw43439-host api.lan=10.0.2.2` |

A complete headless run of the same board:

```sh
rp2350sim -fw build/app.elf -seconds 8 -rp2350b \
  -lcd -lcd-png build/lcd.png \
  -sd -sd-dir sdcards/my-sensor-node \
  -i2c-plugin 0:0x36=plugins/fuel-gauge.lua \
  -cyw43439 -cyw43439-pins plusw \
  -cyw43439-host api.lan=10.0.2.2 \
  -quiet -expect "boot: ok" -expect "battery:" -expect "wifi: connected" \
  -stop-on-expect -summary-file build/summary.json -wall-timeout 30s \
  > build/firmware.log
```

If you change a pin in YAML, change the matching flag too. This is the one
place where the two descriptions can drift. The built-in board presets in
[peripherals.md](peripherals.md) document which flag matches which wiring.

### Inject input

Firmware that reads commands from the console:

```sh
printf 'status\nsample\n' | rp2350sim -fw build/app.elf -seconds 5 -stdin \
  -expect "status: ok" -stop-on-expect -quiet
```

For a command that must arrive after boot:

```sh
rp2350sim -fw build/app.elf -seconds 5 \
  -input $'status\n' -input-at 800ms \
  -expect "status: ok" -quiet
```

`-input` is literal; use `$'...'`, a file, or `-stdin` when you need a newline.
Input goes to USB CDC and UART0. A UART1 console can be bridged over TCP with
`-serial-tcp 1:127.0.0.1:0`.

### Watch the wire

GPIO edges and protocol decodes are how you test timing, not just text:

```sh
rp2350sim -fw build/piotest.elf -seconds 0.01 -continue-after-halt \
  -logic-pins 0,1 -logic-out build/pio.txt
```

The trace file contains raw samples and decoded UART/I2C/SPI sections. The
repository's `tools/pincheck` asserts a frequency or duty cycle from the same
trace; `tools/pngcheck` does the same for LCD snapshots. Both are small Go
programs in the repository and are easy to adapt.

### Captures and `tshark`

The CYW43439 writes a pcapng file of the virtual Ethernet. It is a real
capture, with virtual timestamps, so a run lines up with the emulated clock and
a deterministic firmware produces the same packet sequence every time.

```sh
# A host server the firmware expects, on the host side of the NAT.
build/ethhost &

rp2350sim -fw build/app.elf -seconds 6 -cyw43439 -cyw43439-pins plusw \
  -cyw43439-host api.lan=10.0.2.2 \
  -cyw43439-pcap build/wifi.pcapng -quiet > build/firmware.log
```

Open it with the same tools you use for a real network:

```console
$ tshark -r build/wifi.pcapng -n
    1   0.000000       0.0.0.0 → 255.255.255.255 DHCP 322 DHCP Discover - Transaction ID 0x7c1305f1
    2   0.000000       10.0.2.2 → 255.255.255.255 DHCP 346 DHCP Offer    - Transaction ID 0x7c1305f1
    3   0.000340       0.0.0.0 → 255.255.255.255 DHCP 320 DHCP Request  - Transaction ID 0x7c1305f1
    4   0.000340       10.0.2.2 → 255.255.255.255 DHCP 346 DHCP ACK      - Transaction ID 0x7c1305f1
    7   0.010696       10.0.2.15 → 10.0.2.3     DNS 78 Standard query 0x6b59 A app.lan OPT
    8   0.010696        10.0.2.3 → 10.0.2.15    DNS 83 Standard query response 0x6b59 A app.lan A 10.0.2.2
   11   0.015941       10.0.2.15 → 10.0.2.2     TCP 62 18564 → 9000 [SYN] Seq=0 Win=1536 Len=0 MSS=1460 WS=1
   12   0.016964        10.0.2.2 → 10.0.2.15    TCP 62 9000 → 18564 [SYN, ACK] Seq=0 Ack=1 Win=29184 Len=0 MSS=1460 WS=128
   14   0.031230       10.0.2.15 → 10.0.2.2     TCP 72 18564 → 9000 [PSH, ACK] Seq=1 Ack=1 Win=1536 Len=18
```

Filter it like any capture. This prints just the DNS question/answer pairs:

```console
$ tshark -r build/wifi.pcapng -n -Y dns \
    -T fields -e ip.src -e ip.dst -e dns.qry.name -e dns.a
10.0.2.15	10.0.2.3	app.lan	
10.0.2.3	10.0.2.15	app.lan	10.0.2.2
```

The BLE side has its own capture. For the stock BTstack fixture (symbol
hooks), `-ble-hci-log` writes HCI H4:

```sh
rp2350sim -fw build/ble_temp_reader.elf -ble -seconds 3 \
  -ble-hci-log build/ble.pcapng -quiet > build/ble.log
```

```console
$ tshark -r build/ble.pcapng -n -Y btatt
   65   0.088872               →              ATT 12 Exchange MTU Request, Client Rx MTU: 1691
   67   0.088872               →              ATT 12 Exchange MTU Response, Server Rx MTU: 247
   68   0.088909               →              ATT 18 Find By Type Value Request, Primary Service, Handles: 0x0001..0xffff
   70   0.088909               →              ATT 14 Find By Type Value Response
   73   0.088967               →              ATT 18 Find By Type Value Request, Primary Service, Handles: 0x0015..0xffff
   75   0.088967               →              ATT 14 Error Response - Attribute Not Found, Handle: 0x0015 (Unknown)
```

For the TinyGo gSPI transport, use `-cyw43439 -cyw43439-ble-log build/ble.pcapng`
instead; the HCI commands are the same shape. Add `-V` to a filter when you
need the decoded fields, or open the file in Wireshark.

Captures are excellent bug reports: they show what the firmware actually sent,
not what you thought it sent.

### Make it a test script

Put the commands in `test.sh` so the local loop and CI run the same thing:

```sh
#!/bin/sh
set -eu

mkdir -p build sdcards/my-sensor-node
tinygo build -target=pico2 -o build/app.elf .

rp2350sim -fw build/app.elf -seconds 8 -rp2350b \
  -lcd -lcd-png build/lcd.png \
  -sd -sd-dir sdcards/my-sensor-node \
  -i2c-plugin 0:0x36=plugins/fuel-gauge.lua \
  -cyw43439 -cyw43439-pins plusw \
  -cyw43439-host api.lan=10.0.2.2 \
  -quiet -expect "boot: ok" -expect "battery:" -expect "wifi: connected" \
  -stop-on-expect -summary-file build/summary.json -wall-timeout 30s \
  > build/firmware.log
```

`-wall-timeout` is the safety net: a firmware that spins forever on a missing
peripheral can make virtual seconds take real minutes. Exit code 5 fails the
job instead of hanging the runner.

## 5. Put it in CI

A CI job needs four things: the firmware toolchain, the emulator, the same test
script, and the artifacts. No display, no board, no serial adapter.

```yaml
# .github/workflows/sim.yml
name: sim

on: [push, pull_request]

jobs:
  firmware:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - uses: actions/setup-go@v5
        with:
          go-version: "1.27"

      - name: Install rp2350sim
        run: |
          go install github.com/akhenakh/rp2350sim/cmd/rp2350sim@latest
          echo "$(go env GOPATH)/bin" >> "$GITHUB_PATH"

      - name: Install TinyGo
        run: |
          version=0.44.0
          curl -fsSL "https://github.com/tinygo-org/tinygo/releases/download/v${version}/tinygo${version}.linux-amd64.tar.gz" \
            | sudo tar -xz -C /opt
          echo "/opt/tinygo/bin" >> "$GITHUB_PATH"

      - name: Build
        run: |
          mkdir -p build
          tinygo build -target=pico2 -o build/app.elf .

      - name: Emulate
        run: ./test.sh

      - name: Upload artifacts
        if: always()
        uses: actions/upload-artifact@v4
        with:
          name: firmware-run
          path: |
            build/firmware.log
            build/summary.json
            build/lcd.png
```

The UI is not needed for this job. If you want a visual check of the full
board, add a second step (or job) with the desktop binary and a headless
snapshot:

```sh
RP2350SIM_BOARDS=./my-board.yaml rp2350sim-ui \
  --board my-sensor-node --run 3 --tab lcd --png build/board.png build/app.elf
```

The PNG is the artifact; a reviewer sees the rendered LCD, and `tools/pngcheck`
can assert its size and a minimum colour count if you want a machine check.
The UI binary comes from the release archive or Homebrew; on a minimal Linux
runner it needs the usual graphics libraries. Keep it in a separate job so a
missing GUI dependency never blocks the headless firmware tests.

For a C project, keep the same `rp2350sim` step and replace the build with
`cmake`/`ninja`; install the ARM toolchain and `PICO_SDK_PATH` as described in
[c.md](c.md). The emulator invocation does not change.

Two tips for a fast, stable CI:

- prefer `-stop-on-expect` over a long `-seconds` budget;
- keep a `-wall-timeout` on every run, and upload `firmware.log` even on
  failure (`if: always()`).

The repository's own [ci.md](ci.md) goes further: parallel smoke slices, signal
checks with `pincheck`, pcapng artifacts and the pull-request report.

## 6. The project layout

After this guide, a small project looks like this:

```text
my-firmware/
├── go.mod
├── main.go
├── my-board.yaml
├── plugins/
│   └── fuel-gauge.lua
├── sdcards/
│   └── my-sensor-node/        # packed into the SD card at startup
├── test.sh
└── .github/workflows/sim.yml
```

`my-board.yaml` is for the UI and for humans. `test.sh` is the contract CI
runs. `plugins/` and `sdcards/` are real inputs to the simulation, so keep them
in the repository; `build/` is output.

## 7. Troubleshooting

| symptom | likely cause | what to check |
|---|---|---|
| UI says a pin conflicts | two devices or inputs share a GPIO | the validation error names both owners |
| works in the UI, fails in the CLI | the flag wiring differs from `boards.yaml` | the mapping table above; CLI flags are not read from YAML |
| firmware stops at boot | an unimplemented instruction or unmapped MMIO | exit code 3, the halt banner, the Debug tab |
| no console output | firmware stuck before stdio init | `-hang-cycles`, the Debug tab, or a longer `-seconds` |
| blank LCD | CS/DC/RST, backlight, rotation or SPI mode | the LCD tab and the `lcd` block |
| SD card not found | wrong CS, missing directory, or FAT image | `sd` block, `-sd-dir`, the Sensors tab |
| no DHCP lease | wrong CYW pins or the radio disabled | `wifi` pins, `-cyw43439-pins`, `-cyw43439-no-net` |
| DNS name does not resolve | no `hosts` entry and no host resolver answer | add `hosts: {api.lan: 10.0.2.2}` |
| battery reads zero | ADC pin/divider wrong, or an I2C gauge not attached | `battery:` is ADC-only; use a plugin/preset for I2C |
| CI hangs | firmware spins, no expectation can match | `-wall-timeout`, `-hang-cycles`, inspect `firmware.log` |
| UI snapshot is blank on CI | missing graphics libraries | keep the UI job separate, or use the CLI artifacts |

## Where to go next

- [boards-yaml.md](boards-yaml.md) — every board and device field.
- [ui.md](ui.md) — every tab, flag and headless snapshot option.
- [cli.md](cli.md) — every flag, exit code and artifact format.
- [ci.md](ci.md) — the full CI recipe, signal checks and PR reports.
- [peripherals.md](peripherals.md) — the board-to-flag map and reference
  firmware for each peripheral.
- [plugins.md](plugins.md) — the Lua/WASM device ABI and more examples.
- [debug.md](debug.md), [profiler.md](profiler.md) — when the bug is in the
  firmware logic rather than the wiring.
- [ble.md](ble.md) — the BLE transports and the stock Pico W example.
