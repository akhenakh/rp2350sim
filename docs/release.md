# Releases

Releases are built with [GoReleaser](https://goreleaser.com) from the tag
workflow. They are published on the
[GitHub Releases page](https://github.com/akhenakh/rp2350sim/releases). Pushing
a `v*` tag (or dispatching the `release` workflow with a tag) publishes a
GitHub release with both programs:

| artifact | contents |
|---|---|
| `rp2350sim_<version>_linux_<arch>.tar.gz` | `rp2350sim`, `rp2350sim-ui`, LICENSE, README, docs |
| `rp2350sim_<version>_darwin_<arch>.tar.gz` | same |
| `rp2350sim_<version>_windows_<arch>.zip` | `rp2350sim.exe`, `rp2350sim-ui.exe`, LICENSE, README, docs |
| `rp2350sim_<version>_checksums.txt` | SHA-256 checksums |

Platforms are `amd64` and `arm64` for Linux, macOS and Windows. `rp2350sim` is
the headless runner; `rp2350sim-ui` is the Shirei desktop UI. Both report their
version with `-version`.

The binaries are pure Go (`CGO_ENABLED=0`), including the UI's Shirei/purego
backend, so a single Linux runner cross-compiles every target.

## GitHub paths

Replace `<tag>` with the release tag (for example `v0.6.0`) and `<previous-tag>`
with the prior tag. Keep the paths themselves abstract:

- repository: `https://github.com/akhenakh/rp2350sim`
- releases: `https://github.com/akhenakh/rp2350sim/releases`
- tag: `https://github.com/akhenakh/rp2350sim/releases/tag/<tag>`
- asset: `https://github.com/akhenakh/rp2350sim/releases/download/<tag>/<asset>`
- source archive: `https://github.com/akhenakh/rp2350sim/archive/refs/tags/<tag>.tar.gz`
- comparison: `https://github.com/akhenakh/rp2350sim/compare/<previous-tag>...<tag>`

## Release sequence

1. Update this document and the user-facing docs, then commit them. Move the
   work being released from **Next release** into `v<version> highlights`, and
   keep **Next release** for work that follows the tag.
2. Tag that documentation commit as `v<version>` and push the tag.
3. The release workflow builds, attests and publishes the archives.
4. Update the Homebrew tap and AUR package from the published checksums.

Committing the release notes before tagging keeps the tag, source archive and
release page consistent without retroactively editing the tagged commit.

## Next release (unreleased)

Work that lands after `v0.8`.

### Highlights

- **LCD-4 boards:** new `lcd4` and `touch-lcd4` boards (Waveshare
  RP2350-LCD-4 / Touch-LCD-4, RP2350B) with an ST7701 RGB panel, GT911 touch,
  QMI8658 IMU, PCF85063 RTC, XL2515 CAN and RS485/buzzer. Adds the ST7701RGB
  and GT911 models, the PCF85063 preset, GT911/PCF85063 TinyGo drivers, a
  TinyGo and a C demo, and smoke coverage.
- **nRF24L01+:** SPI/register/FIFO model with auto-ACK/retry, IRQ pin and a
  scripted air peer; `-nrf24 CS:CE[:IRQ]`, `boards.yaml` `nrf24` block,
  scenario steps, UI nRF24 tab, MCP inject/ack actions, the
  `drivers/nrf24l01` module and `firmware/nrf24`.
- **PCM5102A audio:** I2S Philips or left-justified framing, automatic
  16/20/24/32-bit slot and LRCK-rate detection, CLI `-audio-play` host
  playback, `pico2-pcm5102a` board and `firmware/pcm5102a` stereo demo.
- **XIP/flash timing:** 16 KiB two-way XIP cache with per-miss latency,
  `-xip-latency`, no-cache/no-translate aliases, stream FIFO and DMA DREQ 49.
- **Configurable flash size:** board `flash_size_mb` selects 1, 2, 4, 8, 16 or
  32 MiB; a 32 MiB board maps the upper 16 MiB on QMI CS1 (`0x11000000`) and
  cannot be combined with PSRAM. The configured size bounds XIP reads, firmware
  loading, snapshots, flash erase/program and `FLASH_DEVINFO`/JEDEC replies.
- **FAT32 SD backing:** host-directory SD backing builds and syncs FAT32 as
  well as FAT16 (`-sd-format fat32`, board `sd.format`), and raw FAT32 images
  sync back to the host directory. `firmware/c/sdfat` validates mount, read,
  write, reread and unlink through the stock Pico SDK TinyUSB FatFs driver.
- **Bluetooth LE breadth:** up to four simultaneous LE links, peripheral role
  with a virtual central and scripted ATT client probe, LE Secure Connections
  Just Works (P-256 ECDH, AES-CMAC f4/f5/f6) in both roles, and a broader
  scripted GATT server; stock pico-examples `ble_temp_server`,
  `ble_secure_temp_client` and `ble_secure_temp_server` run in smoke.
- **Streaming speed:** PIO/DMA/PWM fast paths plus a fused scanline executor
  for the LCD streaming template (`-no-sm-fusion` kill switch). C `lcd4`
  streaming measured 8 virtual seconds in 49.4 s wall without fusion and
  12.7 s with it (0.63× steady state).
- **RP2350 boot layout and partition metadata:** real picobin block-loop
  parsing (`IMAGE_DEF` and `PARTITION_TABLE`), A/B slot selection from
  IMAGE_DEF versions, picotool-compatible `.pt` embedding, and synthetic
  bootrom `get_partition_table_info`/`get_b_partition`/`pick_ab_partition`/
  `load_partition_table`; validated by pico-examples `flash/partition_info`
  and new rp2350 unit tests. **Try-Before-You-Buy A/B OTA:** the bootrom
  enters a `PICOBIN_IMAGE_TYPE_EXE_TBYB` image under a 16.7 s watchdog,
  normal boots prefer a non-TBYB slot, `rom_explicit_buy` clears the flag and
  erases the partner's first sector, and a failed self-test rolls back to the
  old slot on watchdog reset. `firmware/c/ota_ab` and `task c:ota-ab` exercise
  a good update and a failing-update rollback; signed boot and OTP
  anti-rollback remain unimplemented.
- **UF2 loading:** `-fw`, MCP and the UI load absolute-family UF2s
  (`0xe48bff57`, Zephyr's default `.uf2` output) at their target flash
  addresses instead of rejecting them as metadata, while still skipping only
  picotool's tagged RP2350-E10 ignore block.
- **Low-power modes:** POWER manager timer sources and wake paths now cover
  pico_low_power sleep, dormant (ROSC/XOSC dormant with AON alarm or GPIO
  wake) and Pstate (switched-core power-down/reboot retaining selected SRAM
  banks, POWMAN scratch/timer state and persistent data); validated with
  pico-examples `low_power_sleep`, `low_power_dormant` and `low_power_pstate`.
- **USB classes and network:** Mass Storage Bulk-Only Transport host probe
  (`GET_MAX_LUN`, TEST UNIT READY, INQUIRY, READ CAPACITY, READ(10), LUN 0/1),
  CDC-NCM/ECM data framing and a deterministic DHCP/ARP/TCP/HTTP client;
  validated with pico-examples TinyUSB `cdc_msc`, `msc_dual_lun`,
  `dynamic_configuration` and `net_lwip_webserver`.

### LCD-4, touch and boards

- `boards.yaml` gains `lcd.kind: st7701rgb` (DE/VSYNC/HSYNC/PCLK/data plus the
  9-bit bit-banged init link) and `touch.kind: gt911` (16-bit register map,
  buffered point reports, active-low INT). Display and TouchController
  interfaces keep snapshots, automation pixel gates and PNG export
  transport-agnostic.
- PCF85063 RTC preset: BCD calendar on virtual time, oscillator-stop flag,
  STOP/12/24-hour modes, packed alarm and AF/AIE interrupt.
- `drivers/gt911` and `drivers/pcf85063` are standalone TinyGo modules;
  `firmware/touchlcd4` exercises the Touch-LCD-4 I2C/SPI devices and
  `firmware/c/lcd4` drives the ST7701 panel over a PIO+DMA RGB stream.
- ST7789 flushes the previous frame at `RAMWR` when CS stays low; a board
  `audio:` block (the LCD-4 buzzer) no longer forces `-audio-out` on every CLI
  run. Battery and ADC input pins are validated against the QFN-60/QFN-80 ADC
  ranges.
- New `pico2-pcm5102a` board: PCM5102A on DIN GP2, BCK GP3, LRCK GP4, FMT high
  (left-justified), with automatic I2S slot width and rate.

### Audio

- The I2S decoder supports `format=i2s` (Philips: LRCK low = left, one delay
  bit) and `format=left` (left-justified: LRCK high = left, PCM5102A FMT
  high), `bits=auto` from the BCLK/LRCK ratio, `-audio-rate 0` from LRCK, and
  ignores padding after a slot. The first auto-detected frame is discarded so
  channels cannot mispair.
- `-audio-play` writes a DC-blocked, −14 dB playback copy to a temporary WAV
  and plays it with `paplay`/`aplay`/`afplay`/`ffplay`; the saved WAV stays
  raw. The UI Audio tab uses the same `devices.PlaybackWAV`/
  `StartHostPlayer` path.
- `tools/wavcheck` gained `-rate-tol` and `-channel N` for stereo captures.
  Tasks `audio:test:pcm5102a`, `run:pcm5102a` and `ui:pcm5102a` cover the new
  board and demo.

### nRF24L01+

- The model covers the + feature set (FIFOs, static/dynamic payloads,
  auto-retransmit, ACK payloads, IRQ pin, CE/PLL timing), with a scripted air
  peer and `nrf24`/`wait_nrf24`/`assert_nrf24` scenario steps.
- The UI nRF24 tab shows registers, FIFO levels, counters and a scrollable
  radio log; MCP exposes inject/ack and read actions. `firmware/nrf24` uses
  the driver module, and smoke covers the scripted exchange.

### CPU, PIO and peripherals

- PIO: corrected optional side-set count (the enable bit is included in
  `SIDESET_COUNT`); IRQ flags are sampled before each block tick so WAIT,
  `MOV STATUS` and IRQ reads see pre-cycle flags even when another SM sets one
  in the same cycle; same-cycle IRQ set beats clear; FIFO join edge cases and
  FSTAT full/empty reporting; side-set applies only on the first cycle of a
  stalled instruction; same-cycle SM pin writes are collated before edge
  notification. `advancePIO` now executes enabled SMs during idle-skip jumps,
  so autonomous PIO+DMA streaming no longer freezes while the CPU sleeps.
- SIO GPIO output/OE latches are separate from the shared pad latch and drive
  a pad only while `FUNCSEL` selects function 5; switching away releases the
  pad and switching back restores the latch (snapshot version 3).
- DMA blocks a channel from re-entering its transfer while an XIP/PSRAM read
  charges bus latency, parks PIO-paced channels on a deasserted DREQ until the
  next FIFO pop/push/join write, and ADC conversions are ticked during the same
  latency charges.
- PWM mode-0 slices advance from scheduled divider pulses (the pin latch is
  authoritative and idle-with-PWM fast-forwards); cached PIO input levels stay
  valid until the next PWM counter pulse. ST7701/ST7789 bump the framebuffer
  generation at completed scans/flush boundaries and reconvert only dirty rows,
  so UI snapshots reuse cached panel conversions during streaming.
- XIP: cache hits/misses, stream FIFO and DREQ 49, maintenance invalidations
  and counters are modelled; a cached fetch no longer hides flash timing.
- Fused scanline execution now honours CPU wakes, pending resets, host UART/USB
  polls and config-register atomic aliases on the event cycle, paces DMA
  refills one transfer per cycle and executes the pixel-loop trailing IRQ;
  template matching rejects delayed pixel loops, wrapped/overlapping pin maps
  and out-of-order SMs.
- MCP2515: status-byte timing, mode mirroring, TXREQ and RTS transmit fixed.

### Stability

- Correctness fixes: console snapshot cache reset, FAT16 OEM literal, ADC
  ticking during bus latency, nRF24 CONFIG/edge cases, MCP2515 timing, ST7789
  RAMWR flush, PIO stall/IRQ/FIFO/side-set cases, SIO FUNCSEL gating, DMA
  latency re-entry, and fused-scanline bail/wake/DMA/IRQ handling.
- Tooling: CI toolchain jobs pinned to Ubuntu 24.04 after `ubuntu-latest`
  moved; the UART-over-TCP smoke clears its stale log before each run.

### Filesystems and SD

- Host-directory SD backing now builds and syncs FAT32 as well as FAT16
  (`-sd-format fat32`, board `sd.format`); raw FAT32 images sync back to the
  host directory with the FAT32 parser. `firmware/c/sdfat` uses the Pico SDK
  TinyUSB FatFs implementation over stock `hardware_spi` to mount, read, write,
  reread and unlink files on both FAT16 and FAT32 images in smoke.

### Low-power sleep, dormant and Pstate

- POWMAN implements `LPOSC_FREQ`/`XOSC_FREQ` registers, `USE_LPOSC`/`USE_XOSC`
  self-clearing selects with `USING_*` status, alarm wake (`PWRUP_ON_ALARM`)
  and the `PWRUP0-3` GPIO wake edge/level detectors. ROSC/XOSC model
  `STATUS.STABLE` across disable/dormant/restart. Dormant freezes the cores
  and fast-forwards only the AON timer until alarm or GPIO wake (IO_BANK0
  `DORMANT_WAKE` or POWMAN `PWRUPx`).
- Pstate models `POWMAN_STATE` request/wait bits, switched-core power-down
  when both cores sleep, and alarm/GPIO wake as a switched-core reboot from
  the flash vector table. Virtual time, AON timer/alarm, POWMAN scratch and
  timer registers (including the resume state) and `CHIP_RESET.HAD_SWCORE_PD`
  persist; SRAM banks disabled in the sleep state are cleared while enabled
  banks (such as `/persistent_data` in SRAM1) survive.
- pico-examples `low_power_dormant` and `low_power_pstate` are built by
  `tools/picoexamples.sh`. Smoke now runs the complete awake/sleep/wake cycles
  for `low_power_sleep_timer`, `low_power_dormant_timer` and
  `low_power_pstate_timer` (including the persistent run counter and retained
  AON time), and unit tests cover GPIO wake and Pstate SRAM selection.
  Snapshots bump to version 5 to carry dormant/Pstate, POWMAN state and the
  TBYB boot state.

### Bluetooth LE breadth

- Up to four simultaneous LE links are tracked by handle (`0x0040`+), each
  with its own scripted ATT/SMP peer, L2CAP reassembly, MTU and notification
  timer; disconnect and parameter/feature updates route by handle.
- The virtual controller now supports the **peripheral** role: enabling host
  advertising connects a virtual central (`C1:DE:12:34:56:78`) that discovers
  the Environmental Sensing service, reads temperature, writes the CCCD and
  tracks notifications through the host's ATT server.
- **LE Secure Connections Just Works** is implemented in both roles with
  P-256 ECDH and AES-CMAC f4/f5/f6. The controller handles `HCI_LE_Rand`,
  `HCI_LE_Encrypt`, `HCI_LE_Start_Encryption`, Encryption Change and
  LTK request reply/negative reply, validating link keys at the HCI boundary.
- The scripted GATT server covers GAP/GATT/Environmental Sensing/Battery/
  Device Information/vendor services and Find Information, Read By Group/
  Type, Read, Read Blob, Read Multiple, Write Request/Command and
  Prepare/Execute Write.
- Stock pico-examples `ble_temp_server`, `ble_secure_temp_client` and
  `ble_secure_temp_server` are built under `firmware/c/ble` and asserted in
  smoke; the headless summary logs a `ble` state line and the UI BLE tab shows
  connections, role and encryption state. See `docs/ble.md`,
  `docs/peripherals.md` and `docs/c.md`.
- Not extended in this pass: LE Legacy Pairing, MITM/OOB/passkey, bonding
  persistence, extended/2M/Coded advertising, mesh, LE Audio and Classic.

### USB classes and networking

- The emulated USB host now understands Mass Storage (class `0x08`, BOT
  protocol): after parsing the configuration descriptor it sends
  `GET_MAX_LUN`, then `TEST UNIT READY`, `INQUIRY`, `READ CAPACITY(10)` and a
  one-block `READ(10)` on LUN 0 and, when `GET_MAX_LUN` reports it, LUN 1. The
  multi-packet bulk-IN path follows the endpoint state per packet and the
  host controller now emits 1 ms SOF pulses (`INTR.DEV_SOF`, cleared by reading
  `SOF_RD`) so TinyUSB's RP2040 bulk-IN frame workaround releases deferred
  transfers. `usb msc` logs device identity, block geometry and read results.
- CDC-NCM (subclass `0x0D`) and CDC-ECM (subclass `0x06`) interfaces are
  parsed separately from CDC-ACM. The host sends `GET_NTB_PARAMETERS`, selects
  the active data alternate setting, drains notifications, and frames Ethernet
  frames in NCM 16-bit NTBs or raw ECM transfers (64-byte chunks with short
  packets/ZLPs). A deterministic host client runs DHCP, ARP, TCP and an HTTP
  `GET /` and logs a `usb net` summary; the stock TinyUSB
  `net_lwip_webserver` (NCM + lwIP HTTP server) answers it end to end.
- pico-examples TinyUSB `cdc_msc`, `msc_dual_lun`, `dynamic_configuration` and
  `net_lwip_webserver` are built by `tools/picoexamples.sh` and asserted in
  smoke (MSC single/dual LUN, dynamic-configuration MIDI and NCM HTTP 200).
  Snapshot state now includes USB endpoint buffer-done/SOF tracking, MSC and
  NCM/ECM host state. See `docs/peripherals.md`, `docs/c.md` and
  `docs/boards.md`.

### Firmware loading and boot metadata

- Real RP2350 picobin block loops are parsed (`IMAGE_DEF` and
  `PARTITION_TABLE` items): A/B slot selection uses IMAGE_DEF versions and
  follows the closing block past the first 4 KiB, embedded `.pt` tables from
  `picotool partition create` work, and the synthetic bootrom answers
  `get_partition_table_info`, `get_b_partition`, `pick_ab_partition`,
  `explicit_buy` and `load_partition_table`. `flash/partition_info` from
  pico-examples is built and smoke-tested. TBYB A/B rollback is tested with
  `firmware/c/ota_ab` (self-test pass/buy and self-test fail/watchdog
  rollback); signed boot and OTP anti-rollback remain out of scope. See
  `docs/cli.md`, `docs/c.md`, `docs/peripherals.md` and `docs/boards.md`.

- Absolute-family UF2 blocks (`0xe48bff57`) are loaded at their target flash
  addresses in the strict `-fw`/MCP/UI parser and the BOOTSEL drive instead of
  being skipped; Zephyr's `.uf2` output boots directly. The E10 workaround
  block is still identified solely by its `UF2_EXTENSION_RP2_IGNORE_BLOCK`
  marker. `docs/cli.md`, `docs/tinygo.md`, `docs/c.md` and `docs/zephyr.md`
  describe the accepted families.
- Board files support `flash_size_mb` (1, 2, 4, 8, 16 or 32 MiB; default 16):
  the configured size bounds the external QSPI flash array for XIP reads,
  `-fw` loading, snapshots, flash erase/program, and `FLASH_DEVINFO`/JEDEC
  responses. A 32 MiB part maps its upper 16 MiB on QMI CS1 and cannot be
  combined with PSRAM; the CLI/UI/GDB paths validate the same geometry.

### Tooling

- New tasks: `c:ota-ab`, `ui:touchlcd4`, `audio:test:pcm5102a`, `run:pcm5102a`,
  `ui:pcm5102a`; smoke covers the A/B TBYB good/rollback OTA fixtures, the
  LCD-4 boards, GT911/IMU/RTC/CAN demo, the ST7701 full-height frame
  (`pngcheck -nonblack-row`), nRF24 exchange and PCM5102A stereo WAV.
- `docs/boards-yaml.md`, `docs/boards.md`, `docs/peripherals.md` and
  `docs/cli.md` document the new boards, `flash_size_mb`, audio formats, nRF24
  steps and audio playback flags.

### MCP and agent guide

- The MCP server exposes the post-v0.8 state: `sim_status` reports flash size,
  reset reason, boot entry/type, `tbyb_pending` and low-power `power` mode;
  new `read_partitions` returns PT25/picobin tables (including `tbyb_pending`),
  the selected boot slot and `IMAGE_DEF`; `read_peripherals(kind="usb")`
  reports MSC LUN probes and CDC-NCM/ECM DHCP/ARP/TCP/HTTP progress;
  `read_peripherals(kind="audio")` reports detected I2S framing/bits/rate;
  `peripheral_control(action="sync_sd")` flushes a host-backed SD directory;
  `sim_control(action="set_xip_latency")` changes XIP miss wait states.
  `FOR_AGENTS.md` is now committed as the binary-only agent guide.

## v0.8 highlights

v0.8 makes the emulator scriptable end to end: board scenarios drive touch,
inputs and console assertions on the virtual clock, and the same GUI-free
machine is served over MCP to CLI and UI clients. See the
[What's New #8](videos.md#whats-new-8) tour.

- **Automation:** `scenarios:` and `touch.targets` in `boards.yaml` script
  touch, swipes, buttons, switches, encoders, ADC, console I/O and waits/
  assertions on the virtual clock; `-scenario`/`-do`/`-list-scenarios` run them
  headlessly, and the UI records, replays and copies them. See
  [automation.md](automation.md).
- **MCP:** `-mcp-stdio`/`-mcp-http` and the UI's `--mcp-*` expose firmware
  loading, execution, memory/registers, debugger, profiler, console, buses,
  analyzers, screenshots, touch/controls and board management to an MCP client.
  See [mcp.md](mcp.md).
- **Shared machine:** the GUI-free `sim.Machine` serves the CLI, the UI and the
  MCP server; the Wasm build keeps the MCP transport out.
- **Fixes:** anchor-aware board validation, MPU/FAULTMASK escalation, SHCSR
  fault-active bits, load-to-SP stack limits, delayed-reset fast-forward, MCP
  wait/console fixes, and wasm icon arrows.

### Automation

- `boards.yaml` gains named `touch.targets` (logical display rectangles) and
  `scenarios:` steps. A step can wait on console text, a draw/pixel count or a
  pixel colour; tap or drag a target or raw coordinate; pulse buttons,
  switches, encoders, ADC and BOOTSEL; send console bytes; save an LCD
  screenshot; and assert console text, a pixel or a GPIO.
- `rp2350sim -scenario NAME` runs a board scenario and `-do ACTION` adds
  inline steps (repeatable); `-list-scenarios` prints the names. Inputs,
  targets and coordinates are validated before boot, and `-summary-file` gains
  the scenario name, position, completion and failure.
- A failed assertion or an unfinished script exits 6, so CI fails without
  parsing logs.
- The UI LCD tab shows a hover inspector (display pixel, native coordinate,
  `#rrggbb`), target boxes and chips, contact ring and gesture buttons. The LCD
  and Board tabs record manual taps/drags/buttons/switches/encoder/ADC with
  virtual-time gaps; Play/Reset & Play replay them and Copy CLI/YAML emits
  `-do` flags or a `scenarios:` block. `--scenario`/`--do`/`--list-scenarios`/
  `--lcd-targets` cover headless UI captures.
- The CST816D model now re-reports a finger that is still down when firmware
  pulses the shared panel reset.
- `pico2-lcd-lab` now attaches the CST816D with the standard targets, so
  `task ui:lab` exposes working target chips, gestures and recording. A board
  with no touch hides the gesture row; gesture and target buttons report what
  they sent and surface compile errors instead of failing silently.
- Bundled scenarios: `pico2-inputs/demo` (button, switch, two encoder steps,
  pot and `enc=2`) and `touch-lcd2/tap-centre` + `swipe`. Smoke asserts both.
- The step engine is `internal/automation`; see
  [automation.md](automation.md) for the full step and DSL reference.

### MCP

- `rp2350sim -mcp-stdio` serves MCP JSON-RPC on stdin/stdout without disturbing
  the stdout console contract: firmware output stays in the machine buffers and
  only JSON-RPC reaches stdout, with diagnostics on stderr. `-mcp-http
  HOST:PORT` serves Streamable HTTP at `/mcp` plus SSE at `/sse` and `/message`
  and logs the resolved URL (including for `:0`).
- `rp2350sim-ui --mcp-http`/`--mcp-stdio` serves the same tools alongside the
  window. Board/tab/bus changes are marshalled onto the Shirei thread; the
  browser build compiles a no-op stub so `net/http`/`mcp-go` never enter the
  Wasm page.
- The UI toolbar has an **MCP** toggle next to **GDB**: it starts or stops
  Streamable HTTP on `127.0.0.1:8899`, incrementing the port when it is busy,
  and shows the resolved `/mcp` URL in the status line. `--mcp-http` starts the
  same listener at launch.
- The 49 tools cover: status/control/run/load/snapshot; board list/spec/schema/
  presets/validation/creation/loading; LCD/DVI/scope/logic screenshots as PNG
  image content; console/UART/OTP/GPIO/traces/unhandled MMIO; bus state/events/
  control; logic and scope configuration/data; debugger state/control/
  breakpoints/variables/symbols/memory plus the GDB server; profiler control/
  report/export; board inputs, touch injection, scenarios, UI tabs and
  peripheral state/HID/MIDI/GPS/pcap/WAV.
- Every list/log tool returns the newest 100 entries by default with explicit
  `limit`/`offset` and a `returned`/`total`/`truncated` envelope, so large rings
  and symbol tables stay bounded.
- The interactive machine moved to `internal/sim` (GUI-free, with host
  callbacks) and the scope/logic rasterisers moved to
  `internal/devices/plot.go`. `internal/simmcp` drives the same machine from
  both binaries; the moved unit tests cover the controller.
- `internal/simmcp` tests use mcp-go's in-process client and a real Streamable
  HTTP round trip; they cover board lifecycle/pagination, GPIO, LCD/scope
  screenshots, debugger/GDB and the default limits.

### Fixes

- `-check-boards` resolves YAML aliases and `<<` merge keys, including a
  top-level `templates:` block, so the documented anchored scenario files
  validate and a merged template's unknown fields are still reported.
- The M33 checks MSPLIM/PSPLIM on loads that write SP, stacks the faulting
  instruction for a synchronous STKOF, and the MPU escalation honours an active
  NMI or FAULTMASK. SHCSR reports MEMFAULTACT, BUSFAULTACT and USGFAULTACT.
- A delayed bootrom `rom_reboot` uses the idle fast-forward and lands on the
  reset deadline; `Restore` clears the per-core hang tracking so a restored
  machine cannot suppress a new hang report.
- MCP encoder and touch waits follow virtual progress instead of assuming 1×
  wall pacing, `read_console` reads the full 64 KiB buffer without a machine
  snapshot, and `screenshot_logic` can select `uart`, `i2c`, `spi` or `pins`.
- The wasm UI uses the bundled Microns icon font for arrows because the browser
  text face has no arrow glyphs; the Windows MCP listener also recognises
  `WSAEADDRINUSE` when auto-incrementing the port.

## v0.7 highlights

- **Stability:** MPU faults, NVIC lines, VFP/DMA/USB fixes, faster predecode.
- **Board files:** headless and UI, YAML editor with `-check-boards`, JSON schema.
- **Save/resume:** byte-for-byte snapshots from the CLI and the UI.
- **Devices:** AT24Cxx, MCP23017, PCA9685, SHT4x, DS3231, MCP3008.
- **Polish:** Pico 2 W/Plus-W, DNS/DHCP, `-serial-tcp usb:`; smoke suite green.

- Board files are now a headless feature too. The UI and the runner share the
  same `boards.yaml` schema, loader, validation and embedded list in
  `internal/board`; `rp2350sim -boards PATH -board ID` runs a board file and
  `-list-boards` prints it. Board mode is the only hardware description for
  that run: device flags such as `-lcd`, `-sd`, `-cyw43439` and
  `-i2c-plugin` are rejected with exit code 2, while output and assertion
  flags still apply and `-sd-dir`, `-sd-image` and `-otp` may override the
  board fixture. The attach covers the LCD/touch/IMU/SD/battery,
  W5500/W6300/CH9120, CYW43439/BLE, WS2812, audio/MIDI,
  GPS/CAN/1-Wire/DHT/HC-SR04, I2C/SPI presets, Lua/WASM plugins, analog
  sources and input seeds. The smoke suite runs a board file and asserts the
  rejection.
- The docs teach the flags → one board file → scenario anchors workflow:
  `docs/workflow_guide.md`, `boards-yaml.md`, `cli.md`, `ci.md`, `ui.md` and
  `tinygo.md`. The example board uses the GEEK LCD/SD wiring and the Plus-W
  CYW43439 pins so one firmware runs in flag mode, board mode and the UI; the
  scenario file derives healthy, low-battery and missing-gauge fixtures with
  YAML anchors and shallow-merge-safe nested mappings.
- Six datasheet-checked bus presets join the built-ins, driven by the stock
  `tinygo.org/x/drivers` packages: AT24Cxx EEPROM, MCP23017, PCA9685, SHT4x,
  DS3231 and MCP3008. They model the details that usually break a driver:
  EEPROM page wrap and write-cycle address NACK, MCP23017 BANK/SEQOP, IPOL,
  DEFVAL/INTCON, INTF/INTCAP, pull-ups and open-drain INT, PCA9685
  SLEEP-gated prescaler and RESTART, SHT4x CRC-8 and measurement NACK, DS3231
  virtual-time BCD, alarm masks and OSF, and MCP3008 start/SGL/DIFF framing
  and differential pairs. Presets take `,key=value` options, show live state
  in the Bus tab, and make MCP23017 inputs clickable:
  `-i2c-preset 0:mcp23017@0x20,int=21,inputs=0x0001`. See
  [cli.md](cli.md#built-in-i2cspi-presets) for the preset table and options.
- The `pico2-devicelab` board and `firmware/presets` exercise all six with the
  stock drivers (EEPROM write/read-back, expander interrupt, servo pulse
  read-back, SHT4x measurement, ADC scan, DS3231 alarm); the smoke suite
  asserts every result. The demo also fixed the floating CS20 line: every chip
  select is configured high before the first SPI transfer.
- The Waveshare RP2350B-Plus-W is the `plusw` board, and
  `-cyw43439-pins pico2w|plusw` selects the radio pin map (GP36-39 on the
  Plus-W). `firmware/plusw` runs the stock SPI3w stack from PIO0 with
  GPIOBASE 16 and proves the guest can drive the radio above GPIO31; the
  smoke suite keeps the Pico 2 W build against the Plus-W pins as a negative
  check.
- The virtual AP's DNS returns every A/AAAA record in resolver order, accepts
  per-`hosts` address lists with optional round-robin, and can advertise a
  server list through DHCP option 6. Per-server `drop`, `servfail`, `nxdomain`
  and virtual-time `delay` model real failures; DNS servers that are not the
  gateway get their own ARP MAC, and `no_hairpin` models a bridge that does not
  reflect a frame sent to the AP MAC. NTP can be NATed to the real server.
- `-serial-tcp usb:HOST:PORT` bridges the emulated USB CDC console like a
  `uart:` bridge: firmware output fans out to stdout and the client, and client
  bytes enter the CDC OUT endpoint through a bounded queue.
- Cortex-M33: the parallel add/sub DSP group (S/Q/SH/U/UQ 16- and 8-bit lanes,
  SASX/SSAX) is implemented with the datasheet saturating/halving behavior; the
  QEMU corpus grows to 1904 cases. ITSTATE survives an exception return
  (`BX LR`, `POP {pc}`, `LDR pc`), so an RTOS handler's `IT EQ; POPEQ {pc}`
  no longer corrupts the thread's condition state. UDF.W and the unallocated
  `B<c>.W` condition halt instead of branching.
- VFP and DCP: only `VRINTX` raises Inexact; `VRINTR`/`VRINTX` honor
  `FPSCR.RMode`; the FE-space decoder rejects `.F64`/`.F16` encodings on
  FPv5-SP instead of executing them as `.F32`. DCP NTDC/NRDC convert into X
  immediately, so a nested user no longer loses a rounded/truncated result.
- RP2350 clocks and reset: PLL_PWR uses the documented
  PD/DSMPD/POSTDIVPD/VCOPD bits and reset value; `CLK_SYS_DIV` is 16.16 and
  `CLK_PERI_DIV` has a 2-bit integer field, so FC0 no longer reports 1.5x/2x
  as 128x/1x. PSM reports DONE with PROC1 clear while FRCE_OFF.
- Peripheral fixes: PWM W1C flags clear through the `+0x3000` CLR alias;
  UARTDR.OE clears when the FIFO accepts a new byte and UARTECR is a
  write-any-value RSR clear; external pull-ups are included when a pin starts
  driving; the SD card deselects on the rising CS so partial frames do not
  survive; idle skip never runs past an already-due event; the UI resets its
  frozen scope and trace ring with the chip.
- DMA: DBG_CTDREQ reads the live six-bit credit counter and clears it on
  write; an ENDLESS channel started with a zero count halts immediately; the
  UART RX DREQ check takes the queue lock; PWM wrap credits are counted.
- PIO forced instructions no longer hang when a disabled or divided SM stalls
  on a FIFO; they tick at sys_clk and retry after the FIFO fill. W6300 keeps
  buffered RX across a peer FIN and drops the duplicate `pendingTx` reset; the
  I2C controller can NACK a target's own address during a write cycle (EEPROM
  ACK polling); the bus bridge keeps its listener and dialer alive after a
  failed hello.
- Performance pass: PSRAM data stores no longer flush the whole predecode
  cache (only pages actually fetched as code are tracked), trace register
  accesses fast-reject outside `0xE0000000`–`0xE000EDFC`, 1 MHz timers tick on
  the microsecond grid, and SysTick caches its next deadline. Native Linux
  improves from 11.45 to 12.70 Mcycles/s at 1 virtual second (~11%) and from
  12.82 to 13.86 Mcycles/s over 5 seconds (~8%) on a Ryzen 9 7900X; see
  `bench/README.md` in the repository.
- Memory Protection Unit enforcement: the Cortex-M33 MPU regions configured
  through `MPU_RBAR`/`MPU_RLAR` are checked on every instruction fetch and
  data access. A violation raises a MemManage fault (exception 4) with
  `MMFSR`/`MMFAR` populated and escalates to HardFault when it cannot be
  taken, so Zephyr `CONFIG_USERSPACE` and FreeRTOS MPU stack guards now
  isolate tasks. See [mpu.md](mpu.md).
- Save/restore snapshots: `Chip.SaveSnapshot`/`LoadSnapshot` serialize the
  full chip state (flash, SRAM, PSRAM, both cores, interrupt controllers,
  peripherals, pins, virtual time) to a gob file for regression testing,
  rewind debugging and CI golden tests. See [snapshot.md](snapshot.md).
- Audit fixes: PIO side-set wins over overlapping OUT/SET/MOV and survives a
  restart or GPIOBASE move; the two-core-register VFP `VMOV` decodes odd
  single pairs and rejects D16-D31; clearing `SIE_CTRL.PULLUP_EN` detaches and
  re-enumerates USB, CDC class requests use the discovered interface, and the
  ADDRENDP CLR alias works; QMI JEDEC ID sequences end at a CS change or after
  eight bytes; board inputs and battery return after a watchdog/ROM reset; an
  active ADC conversion refuses an idle fast-forward; PWM overrides respect pad
  isolation; and a rebuilt UI machine re-arms the scope trigger.

## v0.6 highlights

v0.6 models the Pico 2 W's CYW43439 at the gSPI pins: the stock TinyGo Wi-Fi
driver runs unmodified, the radio reaches a virtual access point backed by a
gVisor userland TCP/IP stack, and Bluetooth HCI shares the same bus. The
Wi-Fi clock demo and the Wi-Fi/UART tabs show it end to end. See the
[What's New #6](videos.md#whats-new-6) tour.

- The Pico 2 W's CYW43439 is modelled at the gSPI pins, so the stock TinyGo
  `soypat/cyw43439` driver runs unmodified: reset, firmware/CLM/NVRAM
  download, WLC control, join/async events and the `WL_GPIO0` LED. `-cyw43439`
  and the `pico2w-cyw` board select it; `firmware/pico2w` covers bring-up and
  join, and `firmware/pico2wnet` gets DHCP, resolves a name and echoes over
  TCP. The legacy `pico2w` CH9120 netdev board is unchanged. See
  [boards.md](boards.md).
- The CYW43439 Ethernet data path is a virtual AP: DHCP (`10.0.2.15/24`), ARP,
  DNS (`10.0.2.3`, board `hosts` or the host resolver), NTP, and gVisor TCP/UDP
  NAT (gateway `10.0.2.2` maps to the host loopback). gVisor is pinned to its
  `go` branch and its clock runs on chip virtual time. `-cyw43439-host`,
  `-cyw43439-no-net` and `-cyw43439-pcap` control it; the Wi-Fi tab lists
  live/recent NAT flows and saves the Ethernet capture as pcapng.
- Bluetooth runs over the same gSPI transport: the CYW43439 shared-memory
  host2bt/bt2host rings carry HCI into the virtual controller.
  `firmware/pico2wble` downloads the BT firmware, sends HCI Reset and reads
  BD_ADDR; `-cyw43439-ble-*` and `-cyw43439-ble-log` expose it. The stock Pico
  SDK BTstack firmware still uses the `-ble` symbol-hook controller. See
  [ble.md](ble.md).
- `firmware/wificlock` and `ui:wificlock` run a Pico 2 W with a 320×240 ST7789:
  DHCP, `pool.ntp.org` resolution, an NTP-derived UTC clock, and a 4 fps UI.
  The clock redraws only the digit cells that changed, leaving the background
  and static labels untouched; the board is `pico2w-lcd`.
- UI: Plugins and UART are separate tabs, and the UART log groups up to 64
  bytes per line with the clear text and hex on the same line, keeps the last
  1000 lines and follows the newest byte (the wheel pauses following; the
  Follow button resumes). Ethernet and Wi-Fi moved next to Bus so the device
  tabs sit together; `--fps` caps the UI rebuild rate. See [ui.md](ui.md).
- PIO fidelity: a forced OUT that needs a refill while the SM is halted now
  completes (piolib's `SetX`/`SetY`), an autopull OUT resumes once the TX FIFO
  is filled, side-set applies on the resumed cycle, and a latched PIO
  pindir/output is applied when FUNCSEL switches to a PIO function — the
  pico-sdk cyw43 driver sets pindirs before selecting the PIO function.
  Forced instructions also complete at sys_clk with a divided or default SM
  clock, sticky OUT/PINDIRS ranges rotate and wrap through the 32-pin window,
  and leaving PIO releases the pad.
- CYW43439 hardening: `Device.Close` tears down the gVisor stack and NAT
  sockets on reload, virtual timers re-arm after firing, reset and capture no
  longer race the DNS resolver, the gSPI interface is gated on CS and
  `WL_REG_ON`, a short data frame uses the BDC header, an empty read returns
  the status word, length zero means 2048 bytes, and duplicate-address probes
  for the guest are not answered.
- New demo tasks and boards: `run:pico2w`, `run:pico2wnet`, `run:pico2wble`,
  `run:wificlock`, `ui:wificlock` and `ui:wificlock:png`; boards `pico2w-cyw`
  and `pico2w-lcd`. The smoke suite covers CYW firmware/join/LED, HCI Reset,
  Wi-Fi DHCP/NTP and the clock LCD.
- `task ci` runs lint, the unit tests and the smoke suite concurrently. Lint is
  split per module and the module gates run in sequence (golangci-lint holds a
  cache lock), the tests run as independent tasks, and the smoke suite is
  eight slices (`basic1`, `network`, `basic2`, `c`, `pex1`–`pex4`): the network
  checks stay together because they share host ports, and the Pico SDK C
  examples and pico-examples are built once and reused. Each slice writes its
  own `build/smoke-<slice>.log`. On a 24-core host the warm full run drops from
  2:18 to 36 s at about 4× CPU; `bash tools/smoke.sh` still runs the whole
  suite sequentially. `task ci` uses all cores locally and phases GitHub Actions
  into a lint/unit/QEMU pass and then a smoke pass with three slices, because
  the four-core runner starves the GDB/QEMU tests otherwise.
- A virtual CYW43 BLE controller runs stock Pico W BTstack firmware against a
  deterministic link layer and a scripted Environmental Sensing peer. The
  emulator binds the CYW43 HCI symbols in the ELF, so `ble_temp_reader`
  advertises, connects, discovers GATT, enables notifications and prints
  `Read temp 23.45 degc` without a source shim. `-ble`, `-ble-hci-log`
  (pcapng for Wireshark) and the `pico2-w-ble` UI board expose it; see
  [ble.md](ble.md). One connection is modelled; pairing/bonding, LESC,
  extended advertising and Classic are out of scope.
- The cores scheduler affinity API is covered: `firmware/assigncore` pins one
  goroutine to each core with `machine.AssignCore` and verifies `CurrentCore`
  after sleeps and channel wakeups. `task run:assigncore` runs it, and the
  smoke suite asserts both cores report `ok=true`.
- Cortex-M33 conformance: ADR.W and literal LDRD use `Align(PC,4)`;
  LDA/LDAB/LDAH no longer arm the exclusive monitor; undefined `VMOV.F64`
  encodings halt instead of panicking; `VMRS APSR_nzcv, FPSCR` copies only
  NZCV and `VMSR` keeps AHP/DN/FZ/RMode; `CONTROL.FPCA` follows
  `FPCCR.ASPEN`; LDMDB, SSAT and USAT are implemented and SEL halts until
  `APSR.GE` is modelled. The double coprocessor keeps its result in X and
  models the engaged flag, so the SDK's save/restore path survives a
  reentrant double operation.
- The Pico SDK C examples remain the fidelity gate. The pico-examples harness
  now also builds and runs the clocks, boot-info, narrow-IO, board-ID,
  onboard-temperature, VSYS, ADC-DMA, flash-program, DMA control-block/sniff,
  periodic-sampler, low-power, multicore doorbell/runner/queue, low-level
  timer, binary-info and USB low-level examples. Those runs added the ARMv8
  round-to-integral instructions, a synthesized CLOCKS frequency counter, and
  a bootrom park loop for a core 1 entry that returns.
- Peripheral fidelity: TIMER `ARMED` through the `+0x3000` CLR alias clears
  only the requested alarms, alarms use the full 32-bit window, and
  TIMEHW/TIMELW writes set the counter. SHA-256 CSR control bits survive the
  `+0x2000`/`+0x3000` aliases, so `sha256_start()` no longer clears
  BSWAP/DMA_SIZE. PIO `WAIT GPIO` and `DBG_PADOUT`/`DBG_PADOE` honour
  GPIOBASE on RP2350B. ADC round-robin can select the temperature channel and
  gates its default reading on `TS_EN`. Hang diagnostics no longer consume a
  FIFO word or claim a spinlock. The bootrom answers CHIP_INFO, CRITICAL,
  CPU_INFO, FLASH_DEV_INFO, NONCE and BOOT_INFO, and `rom_reboot` records the
  boot type for `rom_get_last_boot_type()`. The `0x18000000` window is cache
  maintenance, not a flash alias.
- Interrupts and DMA: PWM wrap interrupts are delivered on IRQ 8 and IRQ 9.
  An ISR that returns without clearing a still-active level-sensitive line is
  re-entered, matching hardware. DMA TREQ pacing covers PIO TX/RX FIFOs,
  SPI/UART/I2C, PWM wrap, ADC, HSTX and SHA-256, so DMA-driven PIO no longer
  overruns the TX FIFO; `TRANS_COUNT.MODE` implements NORMAL, TRIGGER_SELF and
  ENDLESS, and a null trigger requires `EN`.
- DWARF4 `.debug_loc` no longer double-applies relocations on linked images
  or uses an off-by-one symbol index, so optimized variable locations resolve.
- The in-tree W6300 driver's `Recv` advances `Sn_RX_RD` by the bytes actually
  copied on TCP, so a short read (a TLS record header) leaves the rest of the
  stream queued, and UDP reads the WIZnet 8-byte header to return exactly one
  datagram. `firmware/w6300` and `tools/ethhost -udp-reply` cover the split
  read and two queued datagrams in CI.
- OTP onboarding: boards can pre-burn the array with `otp: {file, rows,
  persist}` and `rp2350sim-ui --otp PATH`; the CLI and UI share
  `internal/otpfile`. A selected board seeds a fresh array, while Reset, Load
  and `--watch` keep programmed rows. A firmware fuse or lock change writes
  the persist file, which wins over `file` and inline rows on the next start.
  The OTP tab names the seed source and opens its page, so an unmodified production
  firmware boots with its factory-burned key.

## v0.5 highlights

v0.5 turns the emulator into a sensor and protocol lab: scripted and timed
devices, a CAN controller, NMEA GPS, ITM/DWT trace and a matching desktop UI.
See the [What's New #5](videos.md#whats-new-5) tour.

- Scripted device plugins: I2C, SPI and UART models can be shipped as Lua or
  WASM files and loaded from `boards.yaml`, the CLI or the Plugins tab. Lua runs
  in a bundled wasm interpreter and both formats share one ABI; desktop and
  headless runs use wazero, while the browser uses native WebAssembly. Plugin
  `print`/`host_log` lines are shown in the Plugins tab.
- Timed wire devices: a DS18B20 on 1-Wire, DHT11/DHT22 and HC-SR04 models use
  cycle-exact edge deadlines rather than scripted bus transactions. A
  deterministic NMEA GPS source, a classic CAN 2.0B bus with a responding peer
  and an MCP2515 SPI controller join them. `-onewire`, `-dht`, `-ultrasonic`,
  `-gps` and `-can` attach them headlessly; `pico2-lcd-lab` and
  `firmware/lab` show all of them on one LCD dashboard.
- Cortex-M33 ITM stimulus ports and the DWT cycle/PC counters are modelled,
  including byte and halfword ITM accesses. The Trace tab groups ITM writes
  into lines, and `-itm` prints them headlessly. The GPS, CAN and Trace tabs
  have `ui:gps`, `ui:can` and `ui:trace` tasks.
- Plugin hardening: desktop calls have a 50 ms deadline (500 ms during init),
  a 64 MiB memory cap, a shared wazero compilation cache and deterministic
  Lua clock/time. Lua exposes no `os`/`io`/`debug`, config encoding rejects
  non-finite/cyclic values, and the WASM fixtures use a real static allocator.
  UART plugins own a UART; I2C/SPI plugins cannot inject serial bytes. Board
  plugin pins and the new device pins are validated against package bounds and
  shared GPIOs.
- ITM/DWT registers are per-core, CYCCNT supports write-to-reset and
  CTRL.CYCCNTENA, exact ITM write widths are preserved, and trace LAR/LSR
  accesses are no-ops. DHT22 negatives use sign-magnitude, DHT11 and HC-SR04
  timings are bounded, MCP2515 READ/RX STATUS and interrupt deassert are
  corrected, and extended CAN IDs are covered. Device models reset with the
  chip through a reset hook. GPS has explicit fix/no-fix and standards-shaped
  `ddmm.mmmm`/`dddmm.mmmm` output.
- Performance: the UI logic analyzer samples only while its tab is open or a
  trigger is armed, digital traces read a bit-parallel level mask, and timer
  IRQ resynchronisation and hang sampling were trimmed. A 20 s Touch-LCD-2 run
  with a WASM UART plugin went from 19 s to 9 s in the UI and from 9.8 s to
  6.8 s headless.

## v0.4 highlights

v0.4 adds observability (profiling, coverage and hang explanations), deeper
peripheral fidelity (a paced ADC and a virtual BOOTSEL drive), and a faster
instruction core.

- Peripheral scheduling no longer polls every cycle. WS2812B, audio
  (I2S/PDM/PWM) and the W5500/W6300 Ethernet models observe pin edges through
  listeners, and their timed work (the WS2812B 50 µs reset gap, the audio sample
  window, a scripted touch) runs on the emulator's virtual-time calendar. Boards
  with these devices keep the idle fast-forward when they are idle: an idle
  audio-plus-LED board went from about 0.30× to 9.7× real time on a desktop
  host. Decoder output and Ethernet behaviour are unchanged.
- USB HID joins CDC and MIDI. The emulated host follows the configuration
  descriptor for HID interfaces, fetches the report descriptor, sends SET_IDLE,
  and decodes keyboard, mouse and gamepad reports (including composite devices
  and report IDs). `-usb-hid` logs reports, `-hid-out` sends host-to-device
  output such as keyboard LEDs, and the new **HID** tab monitors reports and
  sends output reports.
- The scope gains a **Show FFT** view: a Hann-windowed one-sided real FFT of
  the visible window, dBFS-normalised, with a log/linear frequency axis, channel
  selector, interpolated peak readout and `--fft` for headless renders. The FFT
  is UI-only (`github.com/go-fft/fft` in `cmd/simui`); the root module remains
  dependency-free. Spectrum and time plots resize with the window.
- Scope measurements now include 10–90% rise and fall times per channel,
  alongside minimum/maximum levels and the existing frequency/duty/period
  readouts. A per-channel toggle switches between logic edges and analog
  10–90% thresholds, and `--measure` renders the analog view headlessly.
- A virtual RPI-RP2 BOOTSEL drive: the **BOOTSEL** tab takes a `.uf2` through a
  file picker or path, accepts any RP2350 UF2 family, installs only flash
  segments after validating the boot vector, then boots the new image. The
  browser page also accepts a dropped file; the desktop build uses the
  click/path flow because Shirei exposes no native OS drop event.
- Hang detection: the chip samples the PC every 64 cycles and reports a core
  that stays in a tight loop, with the function/line and the polled register
  resolved through DWARF and the official `RP2350.svd` (for example
  `PLL_SYS_PWR.PD is set, so LOCK cannot set`). The UI shows a HANG banner,
  `-hang-cycles` controls or disables the detector, and `OnHang`/`HangInfo`
  expose it to tools. Only peripheral polls and pure spins count, so legitimate
  SRAM busy-waits such as `hello_timer` are not false positives. The PLL model
  now gates `LOCK` on `PWR.PD`/`VCOPD`.
- The ADC is paced instead of instantaneous: conversions take 96 ADC clocks
  scaled by `DIV` (500 kS/s at `DIV=0`), with an 8-entry FIFO, START_ONCE /
  START_MANY, round-robin `AINSEL` updates, FCS threshold IRQ 35 and
  `DREQ_ADC` pacing for DMA channels. Board analog sources gain ramp and noise
  waveforms, live mute/waveform switching in the Scope tab, and the
  `pico2-adc` board exposes sine/ramp/noise/square on GP26–29.
- Instruction predecode: both cores share a bounded 16K-entry direct-mapped
  cache of fetched Thumb halfwords, keyed by PC and a memory generation. Flash
  erase/program/load, QMI/XIP writes, writable PSRAM stores and reset bump the
  generation; CPU/DMA SRAM stores clear only the overlapping entries, so
  self-modifying code stays correct. `blink.elf` runs about 8% faster.
- Profiling and coverage: `-profile` samples the PC every `-profile-interval`
  cycles and counts every executed instruction exactly. `-coverage PATH` writes
  LCOV, `-profile-out PATH` writes the report as JSON, and `-profile-top N`
  logs the hottest functions. The new **Profile** tab shows the summary, a
  function table sorted by sampled cycles with instruction coverage, the IRQ
  pend-to-entry latency histogram, and sampled MSP/PSP low-water marks. All of
  it runs on virtual time, so repeated runs produce the same report.
- Selecting a board before loading a firmware keeps the machine parked. It used
  to execute the empty boot ROM and slide through unmapped memory, which showed
  up as about 0.03× in the UI and grew the unmapped-access map.
- Verification covers unit, race, lint, QEMU differential, WASM build and the
  full firmware smoke suite. New regressions cover ADC pacing/FIFO/DMA,
  predecode invalidation, hang false positives, profile LCOV/JSON and the
  Profile tab snapshot, and the pico-examples timer checks exercise the
  busy-wait path.

## v0.3 highlights

v0.3 focuses on virtual-time scheduling, desktop and browser performance, and
UI fidelity.

- Emulator interval samplers (scope and logic traces, analog waveform sources,
  IMU, SD write-back, CH9120 and touch) moved to `Chip.AddPeriodicHook`: they
  run on their virtual-time grid instead of every cycle, so they keep the idle
  fast-forward available. CLI `-logic` captures and the UI scope/logic tabs no
  longer cost throughput, and a pin trace takes its first sample at attach so
  the capture window starts where it used to. Missed grid slots are skipped,
  never replayed.
- Desktop UI pacing: a live window keeps virtual time level with wall time
  instead of running flat out. The status line shows the achieved ratio over a
  one-second window, turning the virtual clock red below 0.90 and clearing it
  above 0.97; the new `--turbo` flag runs as fast as the host allows. Headless
  snapshots are unaffected.
- UI loop: the 200 µs pacing sleep (about a millisecond of timer granularity on
  Linux) is gone and repaint requests are capped at display rate. Measured on
  the Touch-LCD-2 the window now runs at 1.0× real time (1.5× with `--turbo`);
  the GEEK LCD example went from 0.11× to about 0.25×.
- ST7789 frame memory is addressed column-wise under MADCTL MV (`X*240+Y`), as
  the controller does. The Touch-LCD-2 no longer duplicates the right third of
  the panel on the left, which made a touch marker near an edge look like a copy
  on the opposite side; the GEEK output is unchanged.
- Homebrew formula generation targets macOS only (Apple Silicon and Intel).
- Browser build: `task wasm:build` compiles the desktop UI to WebAssembly with
  Shirei's `shirei_web`, so the same window runs in a page with the board,
  firmware and tab chosen by URL (`?board=…&fw=…&tab=…`). The demo is published
  with the documentation at <https://akhenakh.github.io/rp2350sim/demo/>. Host
  devices (sockets, SD directory backing, GDB, the file picker) are stripped
  before boot and firmware is fetched over HTTP. The browser starts in turbo
  and hides host file/audio controls; see `docs/wasm.md`.
- Emulator hot-path pass: a one-entry MMIO register-block cache, monitor
  invalidation without a per-write slice, cached PIO input levels, hoisted
  SysTick/SHA/HSTX enable checks, a flat-XIP instruction-fetch path, and bus
  taps that only format a trigger message when a trigger is armed. About 17%
  more instructions per second natively (~36M/s) and ~24% on the LCD demo; the
  browser build gains ~23% (2.6M → 3.2M cycles/s) plus `wasm-opt -O3`.

## v0.2 highlights

v0.2 contains 71 commits since `093f67a`, focused on RP2350
datasheet conformance and regression hardening.

- RP2350 datasheet-conformance pass across CPU/SCS, memory/boot, DMA, PIO,
  timers, PWM, ADC, serial peripherals, USB, HSTX, TRNG, SHA-256 and OTP.
- Host-safety fixes for FAT16 confinement, flash backing, GDB locking, bounded
  network I/O, socket shutdown and device lifecycle cleanup.
- TinyGo reliability: USB IRQ delivery, UART host bursts, PSP exception-entry
  synchronization and multicore console completion.
- DMA/PIO/PWM/timer/ADC trigger, FIFO, interrupt, timing and reset semantics
  corrected, with new conformance and idle-scheduling regressions.
- I2C/SPI/UART abort, FIFO, threshold, reset and narrow-write behavior aligned
  with the RP2350 datasheet.
- PSRAM maintenance-window safety, BOOTRAM lane writes, `+0x4000` zero-fill
  writes, PSM core-1 reset and PADS IE/ISO/OD behavior added.
- Desktop UI migrated to Shirei v0.10 with the in-window `FileBrowserModal`;
  Zenity and its transitive dependencies were removed.
- GEEK ST7789 logical-window rendering fixed, and the oscilloscope GPIO picker
  is now width-aware and stays inside the window.
- Debugger source rendering guards stale DWARF line tables; board validation
  rejects GPIO/chip-select collisions.
- Verification expanded across unit/race/lint/QEMU plus full TinyGo, Pico SDK,
  pico-examples, UI, network, bridge, LCD, DVI, OTA, PSRAM, OTP and RTOS smokes.

## Verifying a release

The release workflow attests every archive and the checksum file with GitHub
build provenance. After downloading an archive, verify it with the GitHub CLI:

```sh
gh attestation verify rp2350sim_<version>_linux_amd64.tar.gz \
  --repo akhenakh/rp2350sim
```

The `.zip` Windows archives work the same way.

## Homebrew tap

Every `v*` release also updates
[`akhenakh/homebrew-tap`](https://github.com/akhenakh/homebrew-tap). Install
both programs on macOS (Apple Silicon or Intel) with:

```sh
brew install akhenakh/tap/rp2350sim
```

The release workflow runs `scripts/brew-bump.sh <tag>` after the GitHub
release and artifact attestations. The script downloads the release checksums,
generates `Formula/rp2350sim.rb` with the two macOS platform URLs and
SHA-256 digests, and pushes it to the tap. It uses the repository secret
`TAP_GITHUB_TOKEN`, a token with `contents: write` on the tap. Without the
token it falls back to an SSH clone.

To check the generated formula locally without touching the tap:

```sh
DRY_RUN=1 CHECKSUMS_FILE=dist/rp2350sim_<version>_checksums.txt \
  scripts/brew-bump.sh v<version>
```

The formula installs `rp2350sim` and `rp2350sim-ui` and tests both version
commands.

## AUR

The Arch package is `rp2350sim` in the AUR and builds both programs from the
release source tarball. Install it with an AUR helper:

```sh
yay -S rp2350sim
# or
paru -S rp2350sim
```

The package installs `/usr/bin/rp2350sim` and `/usr/bin/rp2350sim-ui`. The
PKGBUILD tracks the latest published tag and carries that tag's source
checksum. After a release, bump `pkgver` to the new tag, run `updpkgsums`, and
regenerate `.SRCINFO` with `makepkg --printsrcinfo > .SRCINFO` before updating
the AUR. Use the abstract source path
`https://github.com/akhenakh/rp2350sim/archive/refs/tags/<tag>.tar.gz` so the
PKGBUILD is not coupled to an unreleased version.

## Local checks

```sh
task release:check      # goreleaser check
task release:snapshot   # build all archives under dist/, no publish
```

`task release:snapshot` needs GoReleaser installed (`goreleaser` in `$PATH`).
The release workflow pins the v2 GoReleaser action and attests the published
archives and checksums with GitHub artifact attestations.

## Licensing

The project is Apache-2.0. The `LICENSE` file is included in every archive;
the emulator's bundled board definitions and documentation are covered by the
same license.
