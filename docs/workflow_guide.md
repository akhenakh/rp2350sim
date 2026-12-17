# Developer workflow: flags, a board file, then scenarios

[![rp2350sim from flags to scenarios](https://img.youtube.com/vi/IS0fc9i3D40/hqdefault.jpg)](https://www.youtube.com/watch?v=IS0fc9i3D40)

Video walkthrough: [rp2350sim from flags to scenarios](https://www.youtube.com/watch?v=IS0fc9i3D40)

This guide follows one developer through a custom RP2350 board: a CYW43439
radio, a small LCD, an I2C battery gauge and a microSD card. The journey has
three stages, and each one is a real workflow you can stop at:

1. **Flags only.** Run the CLI with device flags. This is the fastest way to
   poke at firmware, but every run repeats the wiring.
2. **A board file.** Describe the hardware once in `boards.yaml`; the CLI and
   the UI use the same file.
3. **Scenario files.** Use YAML anchors to derive several fixtures from that
   board — healthy, low battery, a missing gauge — and run them as a CI matrix.

The UI and the CLI share the same emulator. The UI is the board you can look
at; the CLI is the board you can script. A board file is the bridge between
them.

> **A note on scope.** The UI can describe any wiring. The CLI's flag mode
> covers the built-in board wirings and the configurable I2C/SPI/UART devices.
> The example below uses wiring the CLI already knows (the GEEK LCD, the GEEK
> SD card and the Plus-W CYW43439 pins), so you can move from stage 1 to stage 2
> without changing the firmware.

## 0. The board

For our board:

| part | bus | pins | notes |
|---|---|---|---|
| ST7789 LCD | SPI1 | SCK 10, MOSI 11, CS 9, DC 8, RST 12, backlight 25 | 240×135, rotated 90° |
| microSD | SPI0 | SCK 18, MOSI 19, MISO 16, CS 23 | FAT16 (default) or FAT32 |
| CYW43439 | gSPI | REG_ON 36, DATA 37, CS 38, CLK 39 | Wi-Fi + BLE |
| fuel gauge | I2C0 | SDA 4, SCL 5 | address `0x36` |
| status LED | GPIO | GP25 | optional |

The RP2350 is a QFN-80 (RP2350B). The firmware can be TinyGo or Pico SDK C;
nothing below depends on the toolchain.

Build the image once:

```sh
tinygo build -target=pico2 -o build/app.elf .
```

## 1. Stage 1 — flags only

Start headless. The CLI attaches the devices with flags and gives you a console
and artifacts:

```sh
rp2350sim -fw build/app.elf -seconds 5 -rp2350b \
  -lcd -lcd-png build/lcd.png \
  -sd -sd-dir sdcards/my-sensor-node \
  -i2c-plugin 0:0x36=plugins/fuel-gauge.lua \
  -cyw43439 -cyw43439-pins plusw -cyw43439-host app.lan=10.0.2.2
```

If you are following along, save the `plugins/fuel-gauge.lua` listing from the
next stage first; the flag points at it. The plugin has no `config` in this
mode, so it reports its defaults (60 %, 3.9 V).

What each flag did:

| flag | device |
|---|---|
| `-rp2350b` | QFN-80 package |
| `-lcd` | GEEK ST7789 on SPI1 (CS 9, DC 8, RST 12) |
| `-sd` + `-sd-dir` | GEEK microSD on SPI0 CS 23, backed by a host directory |
| `-i2c-plugin` | Lua fuel gauge on I2C0 address `0x36` |
| `-cyw43439-pins plusw` | CYW43439 on GP36–39 |
| `-cyw43439-host` | DNS answer for `app.lan` inside the virtual AP |

This path is excellent for a quick loop:

```sh
tinygo build -target=pico2 -o build/app.elf . && \
  rp2350sim -fw build/app.elf -seconds 2 -quiet -lcd -sd -cyw43439
```

It has two limits:

- the wiring lives in your shell history, not in the repository;
- custom pins, extra buses and per-device options (plugin `config`, SD backing,
  OTP seeds) make the command grow quickly.

When that happens, promote the command to a board file.

## 2. Stage 2 — one board file for the CLI and the UI

Create `my-board.yaml` at the root of the firmware project. It is the complete
hardware description, and both front ends will use it.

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
        config: { soc: 60, volts: 3.9 }

    wifi:
      kind: cyw43439
      reg_on: 36
      data: 37
      cs: 38
      clk: 39
      ssid: rp2350sim
      password: password
      hosts:
        app.lan: 10.0.2.2

    logic:
      spi: { bus: 0, sck: 18, mosi: 19, miso: 16, cs: 23 }
      i2c: { bus: 0, sda: 4, scl: 5 }
```

What each block buys you:

- **`package: qfn80`** selects the 48-GPIO RP2350B. A QFN-60 board must keep
  every pin at 29 or below.
- **`lcd`** attaches the ST7789 model. `width`/`height` are the logical size
  after `rotation`; the model handles native addressing.
- **`sd`** packs the host directory into a FAT16 image at startup and mirrors
  firmware writes back; add `format: fat32` for a FAT32 volume, or use
  `image:` instead of `dir:` for a fixed image.
- **`i2c_plugins`** attaches a scripted device with no TCP bridge. The Lua file
  is resolved relative to this YAML, and `config` is passed to `new(config)`.
- **`wifi`** attaches the CYW43439 at its host pins. The virtual AP answers
  DHCP, ARP, DNS and NTP; `hosts` adds names your firmware can resolve.
- **`logic`** only tells the Logic tab how to decode pins; it does not attach
  anything. In the CLI it supplies defaults when you ask for a capture.

### The I2C fuel gauge

There is no generic "I2C battery" key because every gauge has a different
register map. The built-in `battery:` key is the resistor-divider form on an
ADC pin:

```yaml
battery:
  pin: 26      # ADC0
  divider: 3
  volts: 3.9
```

For a real I2C gauge, use a plugin. This is a complete MAX17048-shaped example
that also reads its scenario values from `config`:

```lua
-- plugins/fuel-gauge.lua
return {
  new = function(config)
    local d = { ptr = 0, first = true, regs = {} }
    local soc = (config and config.soc) or 60
    local volts = (config and config.volts) or 3.9
    local raw = math.floor(soc * 256 + 0.5)
    d.regs[0x02] = math.floor(raw / 256) % 256 -- 60.00 %
    d.regs[0x03] = raw % 256
    local vraw = math.floor(volts / 0.000078125 + 0.5)
    d.regs[0x04] = math.floor(vraw / 256) % 256 -- 78.125 uV/LSB
    d.regs[0x05] = vraw % 256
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

The same file is the UI's device and the CI fixture. The full ABI is in
[plugins.md](plugins.md).

### Load the board

Validate the file before booting:

```sh
rp2350sim -boards my-board.yaml -list-boards
```

```text
my-sensor-node               My Sensor Node                     RP2350B · CYW43439 on GP36–39 · 240×135 LCD · I2C fuel gauge · microSD
```

Open the UI with the same file:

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

### The first five minutes in the UI

Open these tabs in order:

1. **Console** — is the firmware alive? If it is blank, stop here.
2. **Board / GPIO** — are the pins where you think they are?
3. **Sensors** — the SD card, battery divider, IMU and touch, when declared.
4. **LCD** — the framebuffer. A blank panel with a live console is usually
   CS/DC/RST or rotation, not a broken driver.
5. **Wi-Fi** — link, DHCP lease, DNS answers and live NAT flows.
6. **Bus** — I2C/SPI transactions and the live state of presets and bridges.
7. **Plugins** — scripted Lua/WASM device logs.
8. **Logic** and **Scope** — arm a trigger and capture a UART frame or an I2C
   transaction.
9. **Debug**, **Profile**, **Trace** — when you need to stop, count or watch.

Useful UI flags:

| flag | why |
|---|---|
| `--run 2` | advance two virtual seconds before the first frame |
| `--paused` | load but do not execute until you press Run |
| `--tab lcd` | open straight to the interesting tab |
| `--png shot.png` | render one settled frame and exit, for docs and CI |
| `--turbo` | run as fast as the host allows instead of pacing to real time |
| `--input btn1=on` | press a declared control before the first frame |
| `--fps 4` | rebuild the UI a few times a second for a clock-like display |

If the firmware does not exist yet, the board is still inspectable: pins,
wiring and tabs are there, the CPU is parked.

### Run the same board headless

The CLI does **not** read the YAML when you use device flags. To use the board,
pass it explicitly:

```sh
rp2350sim -boards my-board.yaml -board my-sensor-node \
  -fw build/app.elf -seconds 5 -quiet \
  -expect "boot: ok" -expect "battery:" -stop-on-expect \
  -lcd-png build/lcd.png -sensors \
  -summary-file build/summary.json > build/firmware.log
```

In board mode the board is the only hardware description. Device-selection
flags such as `-lcd`, `-sd`, `-cyw43439`, `-i2c-plugin` or `-serial-tcp` are
rejected:

```text
-boards/-board cannot be combined with -lcd:
  board "my-sensor-node" already describes the hardware (LCD SPI1 CS GP9, SD SPI0 CS GP23, CYW43439, device plugins).
  Remove the flag(s), or run without -boards/-board and use the flags alone.
```

Run, assert and output flags still apply: `-seconds`, `-expect`, `-stdin`,
`-input`, `-summary-file`, `-wall-timeout`, `-lcd-png`, `-sensors`, `-trace-pins`,
`-logic-*`, `-cyw43439-pcap`, `-gdb`, and so on. Runtime/fixture overrides
such as `-xip-latency`, `-sd-dir`/`-sd-image`/`-sd-format`, `-bootsel` and
`-otp` can apply for one run.

If the file has one board, `-board` may be omitted. With several boards the CLI
asks for an id.

### Bring the peripherals up one at a time

The temptation is to boot everything at once. Resist it. Add one device, verify
it, commit, move on.

- **Console first.** A banner and a version make everything else diagnosable.
- **I2C.** Run your bus scan. A NACK is wiring/address; an ACK with wrong data
  is a register. When the real part is not on the desk, use the plugin, a
  preset, or a Bus Pirate bridge. The Bus tab shows every transaction.
- **LCD.** If the image is shifted or mirrored, check `width`/`height` versus
  `rotation`; with 90°/270° the native panel is portrait. Export it with
  `--png` or `-lcd-png`.
- **microSD.** Back it with a host directory (`dir:`) while developing; the
  firmware's writes appear back on the host. Check CS first, then the FAT image.
- **Wi-Fi.** The virtual AP is a small real network: DHCP, ARP, DNS and NTP.
  `hosts:` gives your firmware names without a real resolver. For BLE, the
  TinyGo `soypat/cyw43439` path uses the `wifi: kind: cyw43439` model and the
  shared-memory rings; stock Pico SDK BTstack uses `ble:` symbol hooks (see
  [ble.md](ble.md)). The SDK's PIO/DMA Wi-Fi transport is not modelled.
- **Controls.** A button or potentiometer under `inputs:` can be scripted in the
  UI with `--input btn1=on` or `--input pot1=1.2`; the initial state also
  applies in the CLI.

### Watch the wire

GPIO edges and protocol decodes are how you test timing, not just text:

```sh
rp2350sim -boards my-board.yaml -board my-sensor-node -fw build/piotest.elf \
  -seconds 0.01 -logic-out build/pio.txt
```

Because the board declares `logic` hints, `-logic-out` fills the pin set and
decoders for you. The trace contains raw samples and decoded UART/I2C/SPI
sections. The repository's `tools/pincheck` asserts frequency or duty from the
same trace; `tools/pngcheck` does the same for LCD snapshots.

### Captures and `tshark`

The CYW43439 writes a pcapng file of the virtual Ethernet. Timestamps are
virtual, so a deterministic firmware produces the same packet sequence every
time.

```sh
rp2350sim -boards my-board.yaml -board my-sensor-node \
  -fw build/app.elf -seconds 6 -cyw43439-pcap build/wifi.pcapng -quiet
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

The BLE side has its own capture. For the stock BTstack fixture (symbol hooks),
`-ble-hci-log` writes HCI H4:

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

For the TinyGo gSPI transport, use `-boards` with the CYW board and
`-cyw43439-ble-log build/ble.pcapng` instead; the HCI commands have the same
shape. Captures show what the firmware actually sent, not what you thought it
sent.

### Make it a test script

Put the board-mode command in `test.sh`, so the local loop and CI run the same
thing:

```sh
#!/bin/sh
set -eu

mkdir -p build sdcards/my-sensor-node
tinygo build -target=pico2 -o build/app.elf .

rp2350sim -boards my-board.yaml -board my-sensor-node \
  -fw build/app.elf -seconds 8 -quiet \
  -expect "boot: ok" -expect "battery:" -expect "wifi: connected" \
  -stop-on-expect -lcd-png build/lcd.png -sensors \
  -summary-file build/summary.json -wall-timeout 30s \
  > build/firmware.log
```

`-wall-timeout` is the safety net: a firmware spinning on a missing peripheral
can make virtual seconds take real minutes. Exit code 5 fails the job instead
of hanging the runner.

### Put it in CI

A CI job needs the toolchain, the emulator, the same test script and the
artifacts. No display, no board, no serial adapter.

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
          version=0.45.0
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

The UI is not needed for this job. For a visual check of the full board, add a
separate step with the desktop binary and a headless snapshot:

```sh
RP2350SIM_BOARDS=./my-board.yaml rp2350sim-ui \
  --board my-sensor-node --run 3 --tab lcd --png build/board.png build/app.elf
```

The PNG is the artifact; a reviewer sees the rendered LCD, and `tools/pngcheck`
can assert its size and a minimum colour count. The UI binary comes from the
release archive or Homebrew; keep it in a separate job so a missing GUI
dependency never blocks the headless firmware tests.

For a C project, keep the same `rp2350sim` step and replace the build with
`cmake`/`ninja`; install the ARM toolchain and `PICO_SDK_PATH` as described in
[c.md](c.md). The emulator invocation does not change.

### Scripted touch and board controls

When the firmware has a UI, gate the build on what a user does rather than only
on what it prints. Add a named `scenarios:` block to the board (see
[boards-yaml.md](boards-yaml.md#scenarios)) and run it with `-scenario`:

```yaml
touch:
  # ...
  targets:
    - { id: start, label: Start, x: 120, y: 180, w: 80, h: 40 }
scenarios:
  - name: start-and-check
    steps:
      - wait_console: "ui ready"
      - tap: { target: start, hold: 150ms }
      - wait: 200ms
      - assert_console: "starting acquisition"
      - screenshot: build/ui-started.png
```

```sh
rp2350sim -boards my-board.yaml -board my-node -fw build/app.elf \
  -seconds 5 -scenario start-and-check
```

`-do` adds one-off actions with the same syntax (useful while iterating), and
`-list-scenarios` prints the names. A failed assertion or an unfinished script
exits 6, so the CI job fails without parsing logs. The same scenario runs in the
UI with `--scenario`, and the LCD tab's **Record** button writes one for you.

<a id="scenarios"></a>

## 3. Stage 3 — board variants with YAML anchors

The board file is the source of truth. A variant is the same board with one
device changed: a healthy battery, a low battery, a gauge that is absent. YAML
anchors and merge keys (`<<`) let one base board feed several variants. (The
`scenarios:` key inside a board is a different thing: a scripted run of touch
and input steps.)
The parser is `gopkg.in/yaml.v3`, so both are native.

```yaml
# scenarios.yaml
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
    wifi:
      kind: cyw43439
      reg_on: 36
      data: 37
      cs: 38
      clk: 39
      hosts: { app.lan: 10.0.2.2 }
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
    id: node-gauge-nack
    name: Sensor node — gauge absent
    i2c_plugins:
      - { bus: 0, addr: 0x37, file: plugins/fuel-gauge.lua, config: { soc: 60 } }
```

The radio, LCD and SD wiring are written once. The variants override only the
scenario: battery state, a different backing directory, a different address.
The firmware's probe of `0x36` NACKs in the last variant, which is exactly the
"battery unavailable" path.

Rules to remember:

- **Merge is shallow.** `<<: *sensor-node` copies top-level keys. A nested
  `sd:` in a variant replaces the base `sd`; anchor the nested mapping
  (`sd: &sd`) and merge it explicitly, as above.
- **Sequences are replaced, not merged.** A variant's `i2c_plugins:` replaces
  the base list. For a base list plus one extra, repeat the list or use item
  anchors.
- **Every variant needs a unique `id`.** The base entry is a real board (the
  healthy scenario). If you do not want it in the picker, put the anchor under
  a top-level `templates:` mapping; the loader ignores that key.

Run the same firmware against each fixture with a CI matrix:

```yaml
strategy:
  matrix:
    include:
      - board: node-ok
        expect: "battery: 60.0 %"
      - board: node-low-battery
        expect: "warning: battery low"
      - board: node-gauge-nack
        expect: "battery: unavailable"

steps:
  - run: |
      rp2350sim -boards scenarios.yaml -board "${{ matrix.board }}" \
        -fw build/app.elf -seconds 5 -quiet \
        -expect "${{ matrix.expect }}" -stop-on-expect
```

The UI can load the scenario file too:

```sh
RP2350SIM_BOARDS=./scenarios.yaml rp2350sim-ui --list-boards
```

Pick the failing variant and reproduce the CI run interactively with the same
fixture, the same pins and the same `config`.

## 4. The project layout

```text
my-firmware/
├── go.mod
├── main.go
├── my-board.yaml              # stage 2: one board for CLI + UI
├── scenarios.yaml             # stage 3: anchors for CI variants
├── plugins/
│   └── fuel-gauge.lua
├── sdcards/
│   └── my-sensor-node/
├── test.sh
└── .github/workflows/sim.yml
```

`my-board.yaml` is for the UI and humans; `scenarios.yaml` is the CI
matrix. `plugins/` and `sdcards/` are real inputs to the simulation, so keep
them in the repository; `build/` is output.

## 5. Troubleshooting

| symptom | likely cause | what to check |
|---|---|---|
| UI says a pin conflicts | two devices or inputs share a GPIO | the validation error names both owners |
| flags work, board mode rejects one | board and flag describe the same device | use the board, or drop `-boards`/`-board` |
| firmware stops at boot | unimplemented instruction or unmapped MMIO | exit code 3, the halt banner, the Debug tab |
| no console output | stuck before stdio init | `-hang-cycles`, the Debug tab, a longer `-seconds` |
| blank LCD | CS/DC/RST, backlight, rotation or SPI mode | the LCD tab and the `lcd` block |
| SD card not found | wrong CS, missing directory, or FAT image | `sd` block, `-sd-dir`, the Sensors tab |
| no DHCP lease | wrong CYW pins or radio disabled | `wifi` pins, `-cyw43439-pins`, `no_net` |
| DNS name does not resolve | no `hosts` entry and no host resolver answer | add `hosts: {app.lan: 10.0.2.2}` |
| battery reads zero | ADC pin/divider, or an I2C gauge not attached | `battery:` is ADC-only; use a plugin for I2C |
| scenario inherits too much | shallow merge replaced a nested map | anchor the nested mapping and merge it |
| CI hangs | firmware spins, no expectation can match | `-wall-timeout`, `-hang-cycles`, `firmware.log` |
| UI snapshot is blank on CI | missing graphics libraries | keep the UI job separate, or use CLI artifacts |

## Where to go next

- [boards-yaml.md](boards-yaml.md) — every board and device field, plus anchors.
- [cli.md](cli.md) — every flag, exit code and artifact format.
- [ui.md](ui.md) — every tab, flag and headless snapshot option.
- [ci.md](ci.md) — the full CI recipe, signal checks and PR reports.
- [peripherals.md](peripherals.md) — the board-to-flag map and reference
  firmware for each peripheral.
- [plugins.md](plugins.md) — the Lua/WASM device ABI and more examples.
- [debug.md](debug.md), [profiler.md](profiler.md) — when the bug is in the
  firmware logic rather than the wiring.
- [ble.md](ble.md) — the BLE transports and the stock Pico W example.
