# rp2350sim — Agent Guide (`FOR_AGENTS.md`)

This guide is for AI agents piloting **`rp2350sim`** (headless CLI & MCP server) and **`rp2350sim-ui`** (desktop UI & headless screenshotter) in a binary-only installation (without the `rp2350sim` source repository).

Full human documentation: <https://github.com/akhenakh/rp2350sim/tree/main/docs>

---

## 1. Environment Assumptions & Core Model

- **Installed tools:** Only `rp2350sim` and `rp2350sim-ui` are assumed to be on `PATH`. Embedded boards (`boards.yaml`), the `boards.yaml` JSON Schema, built-in I2C/SPI device presets, the RP2350 SVD register map, and the Lua 5.4 plugin runtime are **compiled into the binaries**.
- **Firmware build toolchains:** Building firmware (TinyGo with `-target=pico2` / `-target=pico-plus2`, Pico SDK CMake with `PICO_BOARD=pico2`, or Zephyr `rpi_pico2/rp2350a/m33`) is handled by the user's project environment. Always prefer **`.elf` with debug symbols** over `.uf2` or `.bin`: ELF unlocks symbolic breakpoints/watchpoints, DWARF variable evaluation, source-line hang explanations, exact line coverage/LCOV, and `-ble` symbol hooks.
- **Emulated target:** Dual-core ARM Cortex-M33 (`thumbv8m.main`) at a deterministic **150 MHz virtual clock** (`150,000,000` cycles = `1.0` virtual second).
  - Virtual time != wall time. Idle `WFI`/`WFE` loops fast-forward cleanly unless a peripheral needs per-cycle ticks.
  - RP2350A (QFN-60, 30 GPIOs) is the default; `-rp2350b` or `package: qfn80` selects RP2350B (QFN-80, 48 GPIOs).
  - Modeled chip subsystems: GPIO/SIO (FIFOs, spinlocks, doorbells, interpolators), CP0 GPIO coprocessor, PIO0/1/2, DMA, PWM, paced ADC, UART0/1, SPI0/1, I2C0/1, USB device (CDC, MIDI, HID, MSC, CDC-NCM/ECM), timers, watchdog, TRNG, SHA-256, POWMAN AON timer with dormant/Pstate low-power modes, HSTX/DVI, OTP (4096 × 24-bit with ECC), QMI/PSRAM, configurable 1–32 MiB flash, picobin/partition metadata with A/B TBYB OTA rollback, FPv5-SP FPU, RP2350 DCP (CP4), MPU enforcement, and `MSPLIM`/`PSPLIM` stack limits. External models include ST7789/ST7701 RGB LCDs, CST816D/GT911 touch, QMI8658 IMU, DS3231/PCF85063 RTCs, AT24Cxx EEPROM, MCP23017 expander, PCA9685 PWM, SHT4x/BME280/MPU6050 sensors, SSD1306 display, W25Q16 flash, MCP3008 ADC, PCM5102A I2S audio, nRF24L01+ radio, WS2812B LEDs, DS18B20 1-Wire, DHT11/22, HC-SR04, NMEA GPS, MCP2515 CAN, W5500/W6300/CH9120 Ethernet, CYW43439 Wi-Fi/BLE, and FAT16/FAT32 microSD.

---

## 2. Discovering Built-in Hardware Capabilities

Before writing flags or board files, query what the installed binaries ship with:

```sh
rp2350sim -version
rp2350sim -list-boards          # Built-in board IDs (pico2, geek, touch-lcd2, touch-lcd4, pico2w-cyw, plusw, pico2-pcm5102a, ...)
rp2350sim -list-presets         # Built-in I2C/SPI device models
rp2350sim -list-scenarios       # Built-in scripted scenarios
rp2350sim -board-schema         # Print boards.yaml JSON Schema to stdout
rp2350sim -check-boards -       # Validate the embedded boards
```

Built-in presets (no external script required):
- **I2C:** `bme280` (`0x76`,`0x77`), `ssd1306` (`0x3c`,`0x3d`), `mpu6050` (`0x68`,`0x69`), `at24cx` (`0x50`–`0x57`), `mcp23017` (`0x20`–`0x27`), `pca9685` (`0x40`–`0x4f`), `sht4x` (`0x44`,`0x45`), `ds3231` (`0x68`), `pcf85063` (`0x51`).
- **SPI:** `w25q16` (any CS), `mcp3008` (any CS).

---

## 3. Choosing How to Pilot the Simulator

1. **MCP Interface (`-mcp-stdio` / `-mcp-http`) — Best for iterative agent loops:**
   Run firmware step-by-step, read incremental console output, inspect memory/registers/variables, inject touch/buttons, toggle preset inputs, and grab PNG screenshots of LCD/Scope/Logic/DVI.
2. **Headless CLI (`rp2350sim`) — Best for single-shot tests, CI, and waveform/coverage artifacts:**
   Assert console strings (`-expect`), run scripted scenarios (`-scenario` / `-do`), capture VCD/logic traces, export LCOV/JSON profiles, or save PNG/WAV/pcapng outputs.
3. **Desktop UI (`rp2350sim-ui`) — Best for visual inspection or headless UI renders:**
   Can run interactively, render one frame (`--run 0.6 --png out.png`), or expose `--mcp-http` so both an agent and a human share the same live window.

---

## 4. Piloting via the MCP Interface

### Starting the MCP Server

**Stdio transport** (when the MCP client spawns the process):
```sh
rp2350sim -mcp-stdio
# Optionally pre-select a board, firmware, or flash image:
rp2350sim -mcp-stdio -board touch-lcd2 -fw app.elf
```
- **Stdout contract:** In `-mcp-stdio` mode, `stdout` carries **only** JSON-RPC frames. Firmware console output is captured in internal buffers and read via `read_console`, `read_uart`, and `read_traces`. Diagnostics stay on `stderr`.
- `-mcp-stdio` cannot be combined with `-stdin` or `-mcp-http`.

**HTTP transport** (Streamable HTTP at `/mcp` + legacy SSE at `/sse` and `/message`):
```sh
rp2350sim -mcp-http 127.0.0.1:8899
# Or alongside a live desktop window:
rp2350sim-ui --board touch-lcd2 --mcp-http 127.0.0.1:8899 app.elf
```
- Use `127.0.0.1:0` to let the OS choose a free port; if a fixed port is busy, it auto-increments up to 20 ports and logs the bound URL (`streamable=http://...`) to `stderr`.
- **Pacing default:** Standalone CLI MCP starts in **turbo mode** (`sim_run_for` runs as fast as the host CPU allows). UI-hosted MCP starts with 1× real-time pacing unless `--turbo` or `sim_control(action="set_turbo", turbo=true)` is used.
- **Board flag rule in CLI MCP mode:** Do not pass device flags (`-lcd`, `-eth`, etc.) without `-board`/`-boards`; switch hardware with `load_board` or `create_board`.

### Pagination & Envelope Convention

List/log MCP tools default to returning at most **100** of the newest (or first) items (`limit`, `offset`) and return `{ items, returned, total, truncated }` so context windows are never flooded.

### Typical MCP Agent Workflow

1. **Inspect or select hardware:** `list_boards` -> `load_board(board_id="...")` (or `create_board` with custom YAML).
2. **Load firmware:** `load_firmware(path="/abs/path/to/app.elf")` (use `paused=true` if setting breakpoints before reset).
3. **Optional instrumentation before running:**
   - Breakpoints/watchpoints: `debugger_breakpoints(action="add", target="main.main")`
   - Profiler: `profiler_control(action="start", coverage=true)`
   - Logic analyzer (2 MHz sampler is off by default to stay fast): `configure_logic(active=true, trigger="uart")`
   - Oscilloscope channels: `configure_scope(pins=[25, 26])`
4. **Execute deterministically:**
   `sim_run_for(seconds=1.5, expect="ready", stop_on_expect=true, wall_timeout="15s")`
   - **Important:** `sim_run_for` runs synchronously and leaves the machine **paused** when it returns so you can inspect a consistent state.
   - Check `stalled` (`"hang"`, `"halted"`, `"debugger"`, `"not running"`) and `timed_out` in the response.
5. **Inspect state:**
   - Console: `read_console(since_pos=...)` (use `pos` from the previous call for incremental reads)
   - Visuals: `screenshot_lcd`, `screenshot_dvi`, `screenshot_scope`, `screenshot_logic` (return PNG image content + JSON metadata; optional `save_path`)
   - Debugger: `debugger_state`, `debugger_variables`, `debugger_symbols`, `read_memory`
   - Boot metadata: `read_partitions` (PT25/picobin table, boot slot, `IMAGE_DEF`, `tbyb_pending`); `sim_status` (`flash_bytes`, `reset_reason`, `boot_entry`, `boot_type`, `tbyb_pending`, `power.mode`)
   - Peripherals & buses: `read_gpio`, `read_peripherals` (`kind="usb"` for MSC/NCM/ECM probes, `kind="audio"` for detected I2S format/bits, `kind="ble"` for links/role/encryption, `kind="sensors"` for touch/IMU/SD format), `get_bus_state`, `read_bus_events`, `read_uart`, `read_otp`, `read_traces`
6. **Interact & repeat:**
   - Board controls: `drive_input(id="btn1", on=true)` / `adc` `volts` / `encoder` `steps` / `bootsel`
   - Touchscreen: `inject_touch(target="centre")` or `inject_touch(x=160, y=120, hold_ms=150)` or swipe (`to_x`, `to_y`, `gesture`)
   - Console input: `send_console(text="status\n")` (expands `\n`, `\r`, `\t`, `\xNN` unless `raw=true`)

### Complete MCP Tool Catalog (50 Tools)

| Category | Tool | Key Arguments / Purpose |
|---|---|---|
| **Execution** | `sim_status` | Cycles, virtual_seconds, PC/SP, running/halted, hang, board, firmware, flash size, reset reason, boot entry/type, `tbyb_pending`, `power` mode, PSRAM, XIP latency, BOOTSEL, GDB addr |
| | `sim_control` | `action`: `run`, `pause`, `reset`, `reboot`, `set_turbo` (`turbo`), `set_xip_latency` (`xip_latency_cycles`), `stop_script` |
| | `sim_run_for` | `seconds` or `cycles`, `expect`, `stop_on_expect`, `wall_timeout` (default `10s`); pauses on return |
| | `load_firmware` | `path` (`.elf`/`.uf2`/`.bin`/`.gob`), `paused`, `flash_path`; `.uf2` accepts both RP2350 Arm-S and absolute-family blocks |
| | `load_flash` | `path`, `paused` (boot raw flash, PT25 or picobin `PARTITION_TABLE`; selects the boot slot) |
| | `read_partitions` | Parsed PT25/picobin table entries (`offset`, `size`, `bootable`, `b_slot`, `tbyb_pending`, `version`, picobin `name`/`id`/links), `boot_slot`, `boot_entry`, `reset_reason`, `image_def` (`tbyb`) |
| | `snapshot_save` | `path` (`.gob` full chip state) |
| | `snapshot_load` | `path` (restores `.gob` state) |
| | `drive_input` | `id`, `on` (button/switch/bootsel), `volts` (adc), `steps` (signed encoder phases) |
| | `inject_touch` | `target` or `x`/`y` (`native`), `pressed`, `hold_ms`, `to_x`/`to_y`, `duration_ms`, `gesture` |
| | `run_scenario` | `action`: `list`, `start` (`scenario` and/or `steps` DSL array), `stop`, `status` |
| | `ui_select_tab` | `tab` (UI only; CLI returns unsupported error) |
| | `gdb_server` | `action`: `status`, `start`, `stop`, `addr` (default `127.0.0.1:3333`) |
| **Boards** | `list_boards` | `boards_path`, `limit`, `offset` |
| | `get_board_spec` | `board_id`, `boards_path`, `format` (`json`, `yaml`, `both`) |
| | `get_board_schema` | Returns JSON Schema for `boards.yaml` |
| | `list_presets` | `limit`, `offset` |
| | `validate_board_yaml` | `yaml`, `base_dir`; returns line/column diagnostics and `fix` hints |
| | `create_board` | `yaml` (or `id`/`name`/`description`/`package`), `save_path`, `replace`, `include_embedded`, `load` |
| | `load_board` | `board_id`, `boards_path` |
| **Screenshots** | `screenshot_lcd` | `show_targets`, `save_path` -> PNG + touch/target metadata |
| | `screenshot_dvi` | `save_path` -> PNG |
| | `screenshot_scope` | `width`, `height`, `zoom`, `vmax`, `measure`, `save_path` -> PNG + channel measurements |
| | `screenshot_logic` | `width`, `height`, `source` (`auto`/`taps`/`pins`), `protocol` (`auto`/`uart`/`i2c`/`spi`/`pins`), `save_path` |
| **I/O & GPIO** | `read_console` | `limit_lines`, `since_pos`, `clear` (returns incremental `pos` cursor) |
| | `send_console` | `text`, `raw` (sends to USB CDC + UART0) |
| | `read_uart` | `bus` (`-1`/`0`/`1`), `direction` (`all`/`tx`/`rx`), `grouped`, `since_cycle`, `clear`, `limit` |
| | `send_uart` | `bus` (`0`/`1`), `text` or `hex` |
| | `read_otp` | `page`, `start_row`, `include_blank`, `limit`, `offset` |
| | `read_gpio` | `active_only` |
| | `read_traces` | `grouped`, `port`, `clear`, `limit` (ITM stimulus output) |
| | `read_unhandled_mmio` | `limit` |
| **Analyzers & Buses** | `configure_logic` | `active`, `trigger` (`off`/`any`/`uart`/`i2c`/`spi`), `pause_on_trigger`, `rearm`, `export_trace_path`, `export_vcd_path` |
| | `read_logic` | `protocol` (`all`/`uart`/`i2c`/`spi`/`usb`), `include_samples`, `clear`, `sample_limit`, `limit` |
| | `configure_scope` | `pins`, `trigger_mode` (`off`/`rise`/`fall`/`high`/`low`), `trigger_pin`, `rearm`, `signal_pin`, `signal_wave`, `signal_enabled` |
| | `read_scope_data` | `zoom`, `include_samples`, `limit` |
| | `get_bus_state` | `log_limit` (board devices, presets, bridges, plugins, device logs) |
| | `read_bus_events` | `kind` (`all`/`i2c`/`spi`/`usb`/`devices`), `bus`, `clear`, `limit` |
| | `bus_control` | `action`: `toggle_preset_input`, `clear_device_logs`, `clear_plugin_logs`, `queue_bridge_tokens` |
| **Debug & Profile** | `debugger_state` | Registers, fault status (`CFSR`/`HFSR`/`MMFAR`/`BFAR`), stop reason, source lines, breakpoints, watches |
| | `debugger_control` | `action`: `pause`, `resume`, `step`, `run_cycles`, `run_to_cycle`, `run_to_address`, `core`, `cycles`, `target` |
| | `debugger_breakpoints` | `action`: `list`, `add`, `remove`, `add_watch`, `remove_watch`, `target`, `size` |
| | `debugger_variables` | `scope` (`all`/`locals`/`globals`), `filter`, `limit` |
| | `debugger_symbols` | `query`, `limit`, `offset` |
| | `read_memory` | `address` (hex or symbol), `size`, `format` (`hexdump`, `hex`, `words32`); side-effect free |
| | `write_memory` | `address`, `value` or `hex_bytes` (live bus write) |
| | `profiler_control` | `action`: `status`, `start`, `stop`, `clear`, `export` (`lcov_path`, `json_path`), `sample_cycles`, `coverage` |
| | `read_profiler` | `sort_by` (`cycles`/`hits`/`executed`), `filter`, `include_zero`, `include_lines`, `line_file`, `line_limit`, `limit` |
| **Peripherals** | `read_peripherals` | `kind` (`all`/`sensors`/`network`/`usb`/`ble`/`can`/`nrf24`/`gps`/`hid`/`midi`/`ws2812`/`audio`), `limit` |
| | `peripheral_control` | `action`: `hid_out` (`hid_hex`), `midi_out` (`midi_hex`), `gps_set` (`gps_field`, `gps_value`), `nrf24_inject` (`nrf24_hex`, `nrf24_pipe`), `nrf24_ack` (`nrf24_ack`, `nrf24_hex`), `save_pcap`, `save_wav` (`path`), `sync_sd` |

#### Post-v0.8 hardware in MCP

- **LCD-4 / Touch-LCD-4:** load `lcd4` or `touch-lcd4` (`package: qfn80`, ST7701 RGB panel, GT911 touch, QMI8658, PCF85063, MCP2515). `screenshot_lcd`, `inject_touch` and target metadata work through the same tools as ST7789/CST816D boards; `get_bus_state` reports `ST7701 RGB LCD` and the GT911 address.
- **Low-power modes:** `sim_status` returns `power: {mode, dormant, dormant_source, pstate_sleep, switched_core_down, pstate_wake_at_cycle, alarm_wake_at_cycle}`. `mode` is `active`, `pstate-pending` (switched-core power-down requested but cores still awake), `pstate` or `dormant`. `sim_run_for` fast-forwards through sleep until the AON alarm or a driven GPIO wake; `drive_input` can fire GPIO wake sources. A parked core in `pstate`/`dormant` is real sleep, not a hang.
- **Partitions / UF2:** `load_flash` boots a raw image with a PT25 or real picobin table and selects the boot slot; `read_partitions` reports table type, entries, versions, linked B slots, `tbyb_pending`, selected slot and `IMAGE_DEF`. A `FLASH_UPDATE` reboot prefers the written slot even if it is TBYB; `rom_explicit_buy` clears the TBYB flag and erases the partner's first sector, while an unbought TBYB image loses to a non-TBYB slot on the next normal boot (watchdog rollback). `load_firmware` loads absolute-family UF2s (`0xe48bff57`, Zephyr) directly. Demo fixtures: `firmware/c/ota_ab` / `task c:ota-ab` (slot A updater with good and failing TBYB slot B payloads).
- **Flash size / XIP:** board YAML `flash_size_mb: 1|2|4|8|16|32`; `sim_status.flash_bytes` confirms the chip size (32 MiB uses QMI CS1 and conflicts with PSRAM). `sim_control(action="set_xip_latency", xip_latency_cycles=16)` changes per-miss XIP wait states at runtime (`xip_latency_cycles` in status; 0 removes waits).
- **USB classes:** `read_peripherals(kind="usb")` returns `attached`, `host_state`, `address`, `cdc`, `midi`, `hid[]`, `msc` (`max_lun`, `luns[]` with `ready`/`block_count`/`block_size`/`read_ok`, `inquiry`) and `net` (`kind: ncm|ecm`, `phase`, DHCP `ip`/`mask`/`router`/`dns`, `target`, `http_status`, `http_body`, NCM NTB limits). The probes start automatically when firmware exposes those classes; `read_bus_events(kind="usb")` still has CDC traffic.
- **SD FAT32:** board YAML `sd: {spi, cs, dir, format: fat32}` or `image:`; `read_peripherals(kind="sensors")` reports the SD `Format` (`fat16`/`fat32`/`raw`) and `Source`. Firmware writes sync back after ~50 ms of quiet virtual time; `peripheral_control(action="sync_sd")` forces an immediate flush without waiting.
- **Audio:** `read_peripherals(kind="audio")` returns `present`, `kind` (`i2s`/`pdm`/`pwm`), `format` (`philips` or `left-justified` for I2S), `rate`, `detected_rate`, `bits` (detected slot width), `channels`, `samples`, `auto_bits`, `auto_rate`. `peripheral_control(action="save_wav", path=...)` saves the capture.
- **BLE breadth:** `read_peripherals(kind="ble")` shows `Connections` (up to 4), `Role` (`central`/`peripheral`), `Encrypted`, `Paired`, `MTU`, `Pending` and `Events`; stock pico-examples BLE pair/secure firmware runs on `pico2-w-ble`. BLE events are also in the returned `Events` ring.

---

## 5. Piloting via the Headless CLI (`rp2350sim`)

### Output Contract & Exit Codes

- **`stdout`:** Strictly firmware console (`USB CDC`, `UART0`, `UART1`) and `-itm` bytes.
- **`stderr`:** Structured `slog` records (`-log-format auto|text|json`, `-log-level debug|info|warn|error`). Redirect `> fw.log 2> emu.jsonl` to separate them cleanly. Use `-quiet` to suppress informational header/summary records while keeping errors/halts.
- **Exit codes:**
  - `0`: Run finished (or `-stop-on-expect` matched, or halted with `-allow-halt`).
  - `1`: Load/config error, unreadable `-input-file`, or failed summary/OTP dump write.
  - `2`: Usage/validation error (bad flag, conflicting device flags in board mode, bad scenario/debug/logic spec).
  - `3`: CPU core halted or faulted.
  - `4`: One or more `-expect` strings were not observed on stdout.
  - `5`: `-wall-timeout` expired.
  - `6`: `-scenario` or `-do` assertion failed or script did not complete within budget.
  - `7`: a trap/sentinel address was reached (`-trap`, board `traps:`, or scenario `trap:` step).

### Common CLI Recipes

**1. Assert firmware output quickly with a wall-clock safety limit:**
```sh
rp2350sim -fw app.elf -seconds 5 -wall-timeout 15s \
  -input $'status\n' -input-at 200ms \
  -expect "status: ok" -stop-on-expect -quiet \
  -summary-file summary.json > firmware.log
```

**2. Run against a built-in or custom board (`boards.yaml`):**
```sh
rp2350sim -check-boards my-boards.yaml
rp2350sim -boards my-boards.yaml -board my-node -fw app.elf -seconds 5 \
  -lcd-png screen.png -summary-file summary.json > firmware.log
```
*Rule:* In board mode (`-board` / `-boards`), **never** pass device-selection flags (`-lcd`, `-sd`, `-eth`, `-w6300`, `-ch9120`, `-cyw43439*`, `-ble*`, `-ws2812`, `-audio-*`, `-usb-midi`, `-midi-uart`, `-gps`, `-can*`, `-nrf24*`, `-onewire`, `-dht`, `-ultrasonic`, `-psram*`, `-i2c-*`, `-spi-*`, `-uart-plugin`, `-serial-tcp`, `-rp2350b`). Run/assertion/output flags and fixture overrides (`-sd-dir`, `-sd-image`, `-sd-format`, `-otp`) are allowed.

**3. Flag mode (one-off runs without a board file):**
- Display & Touch: `-lcd`, `-touch-lcd2`, `-touch 120,200 -touch-at 1s -touch-hold 150ms`, `-lcd-png out.png`, `-sensors`
- Storage / Flash / OTP / PSRAM: `-sd -sd-dir ./sd [-sd-format fat32]`, `-flash flash.bin`, `-flash-out out.bin`, `-otp seed.json -otp-dump out.json`, `-psram 8 -psram-cs 8 -psram-latency 6`, `-xip-latency 16`, `-no-sm-fusion`
- Networking & BLE: `-eth` (W5500), `-w6300`, `-ch9120`, `-cyw43439 [-cyw43439-pins pico2w|plusw] [-cyw43439-host name=ip] [-cyw43439-pcap out.pcapng] [-cyw43439-ble-log ble.pcapng]`, `-ble [-ble-hci-log ble.pcapng]`
- Buses, Sensors, Audio, MIDI, HID, DVI: `-i2c-preset 0:bme280@0x76`, `-spi-preset 0:w25q16@17`, `-i2c-plugin 0:0x76=dev.lua`, `-uart-plugin 1=modem.lua`, `-onewire 6:22.5`, `-dht 6:dht22:45:23`, `-ultrasonic 6:7:100`, `-gps 1`, `-can 17:20:0x123`, `-nrf24 17:20:21`, `-audio-pwm 0 -audio-out tone.wav`, `-audio-i2s 3,4,2,format=left,bits=auto -audio-rate 0 -audio-play`, `-usb-midi -midi-monitor`, `-usb-hid [-hid-out 0201]`, `-dvi-png dvi.png`, `-ws2812 0`, `-serial-tcp 1:127.0.0.1:0`

**4. Scripted automation (`-scenario` / `-do`):**
```sh
rp2350sim -board touch-lcd2 -fw touchlcd.elf -seconds 3 \
  -do "wait-console:touchlcd lcd ready" \
  -do "tap:centre,hold=150ms" \
  -do "wait:150ms" \
  -do "assert-console:touchlcd touch"
```
Supported `-do` verbs: `wait:D`, `wait-console:TEXT`, `wait-frame:N`, `wait-pixels:N`, `wait-pixel:x,y,#rrggbb,tol=8,timeout=2s`, `tap:TARGET|x,y[,native][,hold=D][,gesture=G]`, `swipe:FROM->TO[,native][,dur=D][,gesture=G]`, `press:ID`, `release:ID`, `button:ID[,hold=D]`, `switch:ID=on|off`, `encoder:ID=N`, `adc:ID=VOLTS`, `bootsel:on|off|hold=D`, `console:TEXT`, `screenshot:PATH`, `assert-console:TEXT`, `assert-pixel:x,y,#rrggbb,tol=8`, `assert-pin:PIN=high|low`, `log:TEXT`.

**5. Diagnostics, logic capture, profiling, and GDB:**
```sh
# Logic trace + VCD for GTKWave/PulseView
rp2350sim -fw app.elf -seconds 0.5 -logic-pins 0,1,4,5 \
  -logic-uart 0,1,115200 -logic-i2c 4,5 -logic-out trace.txt -vcd trace.vcd

# Profiling + LCOV coverage
rp2350sim -fw app.elf -seconds 1 -profile -coverage cov.info -profile-out prof.json -profile-top 10

# Breakpoint / watchpoint / fault ring / hang detector
rp2350sim -fw app.elf -seconds 1 -bp main.handler -watch g_state -trace-last -strict-mmio

# Deterministic fault injection (CLI, board faults: or scenario fault: step)
rp2350sim -fw app.elf -seconds 1 -fault pc=main,kind=skip -summary-file fault.json

# Trap/sentinel oracle (NOP-sled end symbol; hit logs and exits 7)
rp2350sim -fw app.elf -seconds 1 -trap pc=main.sled_end,label=worker_guard

# GDB RSP server (Thread 1 = core0, Thread 2 = core1)
rp2350sim -fw app.elf -gdb 127.0.0.1:3333
```

---

## 6. Piloting `rp2350sim-ui`

`rp2350sim-ui` uses double-dash flags and always operates in board mode (`--board`).

```sh
# Open live window with file-change auto-reload
rp2350sim-ui --board geek --tab lcd --watch app.elf

# Headless UI snapshot (runs synchronously for 0.6 virtual seconds, renders PNG, exits)
rp2350sim-ui --board touch-lcd2 --tab lcd --scenario tap-centre --run 1.0 --png out.png app.elf

# Headless scope FFT / rise-fall snapshot
rp2350sim-ui --board pico2-analog --tab scope --fft --measure --run 0.2 --png scope.png app.elf
```
Key UI flags: `--board`, `--tab` (`board`, `lcd`, `dvi`, `eth`/`wifi`, `ws`, `sensors`, `gps`, `scope`, `logic`, `audio`, `midi`, `hid`, `ble`, `otp`, `bus`, `plugins`, `uart`, `can`, `nrf24`, `debug`, `profile`, `trace`, `bootsel`, `console`), `--run SECONDS`, `--png PATH`, `--paused`, `--turbo`, `--fps N`, `--watch`, `--flash PATH`, `--otp PATH`, `--snapshot-load PATH`, `--snapshot-save PATH`, `--input ID=VAL`, `--scenario NAME`, `--do ACTION`, `--touch x,y`, `--lcd-targets`, `--break SPEC`, `--debug-tab registers|memory|variables`, `--gdb ADDR`, `--xip-latency CYCLES`, `--profile`, `--fft`, `--measure`, `--logic-trigger any|uart|i2c|spi`, `--logic-pause`, `--bus-connect`, `--bus-answer i2c=...|spi=...`, `--mcp-http ADDR`, `--mcp-stdio`.

---

## 7. Custom Boards & Scripted Device Plugins (No Recompile Needed)

If the firmware talks to custom I2C, SPI, or UART peripherals not present on a built-in board:

1. **Create a local `boards.yaml`:**
   - Validate schema/pins/buses with `rp2350sim -check-boards custom.yaml` (or MCP `validate_board_yaml`).
   - Run with `rp2350sim -boards custom.yaml -board my-board ...` or `RP2350SIM_BOARDS=./custom.yaml rp2350sim-ui`.
   - Useful board fields: `flash_size_mb` (1/2/4/8/16/32), `sd: {spi, cs, dir, format: fat16|fat32}`, ST7701 `lcd.kind: st7701rgb`, GT911 `touch.kind: gt911`, I2S `audio: {kind: i2s, bclk, lrclk, data, format: i2s|left, bits: 0, rate: 0}`, `nrf24: {...}`, and `ble: {...}`.
2. **Script peripherals in Lua (`.lua`) or compiled WebAssembly (`.wasm`):**
   - Attach via `-i2c-plugin bus:addr=file.lua`, `-spi-plugin bus:cs=file.lua`, `-uart-plugin uart=file.lua`, or `i2c_plugins`/`spi_plugins`/`serial_plugins` in `boards.yaml`.
   - **Lua contract** (executed by the embedded Lua 5.4 runtime): return `{ new = function(config) ... return dev end }` implementing `i2c_begin(addr)` / `i2c_write(b)->ack` / `i2c_read()->byte,ack` / `i2c_end()`, `spi_select(active)` / `spi_transfer(tx)->byte`, `uart_tx(b)`, and optional `tick(us)` (1 ms grid) / `reset()`. Helpers: `print(...)`, `uart_send(str)`, `gpio_write(pin, bool)`, `gpio_read(pin)`, `now_us()`. Standard libs are sandboxed (`base`, `table`, `string`, `math`, `utf8`, `coroutine`; no `os`/`io`/`debug`).

---

## 8. Common Gotchas for Agents

1. **Always bound virtual runs with `-wall-timeout` (CLI) or `wall_timeout` (MCP):** A bug or unexpected loop can stall if left unbounded.
2. **Do not confuse `stdout` and `stderr`:** Assert against firmware output on `stdout` (`read_console` in MCP); read emulator diagnostics, hang reports, and network listening ports from `stderr` (or `sim_status` / `read_peripherals`).
3. **Networked firmware uses host ports/loopback:**
   - W5500/W6300/CH9120 listeners bind on the host; check the `network` log record (`host=...`) or `read_peripherals(kind="network")` for the reachable `127.0.0.1:<port>`.
   - CYW43439 (`-cyw43439` / `pico2w-cyw` / `plusw`) provides a virtual AP (`10.0.2.15/24`, gateway `10.0.2.2` -> host loopback, DNS `10.0.2.3`) with gVisor TCP/UDP NAT and shared-bus BLE. Stock Pico SDK BTstack BLE uses the separate `-ble` symbol-hook path (`pico2-w-ble`).
   - USB CDC-NCM/ECM firmware has no host sockets: `read_peripherals(kind="usb").net` reports the deterministic internal DHCP/ARP/TCP/HTTP probe (`http_status`, `http_body`); USB MSC reports LUN capacity/read results.
4. **Hang detector vs intentional blocking:** If firmware legitimately busy-polls a peripheral (e.g., blocking `uart_getc` waiting for input) for >0.2 s virtual time, pass `-hang-cycles 0` (CLI). Otherwise, treat `HANG` output seriously — it identifies the exact SVD peripheral register/bit keeping the core stuck (e.g., `PLL_SYS_PWR.PD is set`).
5. **Low-power firmware looks parked:** In `dormant`/`pstate` the cores do not execute instructions while virtual time fast-forwards to an alarm or GPIO wake. Check `sim_status.power.mode` (or `alarm_wake_at_cycle`) before calling it a hang; use `sim_run_for` long enough to reach the wake.
6. **USB CDC input timing:** USB enumeration takes ~150–200 ms of virtual time. In CLI mode, keep `-input-at 200ms` (or higher for slow boot paths). MSC/NCM/ECM host probes are validation clients, not general USB network/storage backends.
7. **PIO/PWM programs that return from `main`:** If firmware configures PIO/PWM and exits `main`, core 0 halts; pass `-continue-after-halt` if you want peripherals to keep running for `-logic-out` or `-audio-out`.
8. **Snapshots do not persist host-side sockets or LCD pixels:** Restoring a `.gob` resumes flash, SRAM, PSRAM, cores, NVIC/MPU, peripheral engines (including low-power/USB host state) and pending CPU fault plans at the exact saved cycle, while host devices rebuild from board/flags and the LCD stays blank until repainted. Snapshot restore does not rewrite a host-backed SD directory; use `peripheral_control(action="sync_sd")` (or the CLI exit sync) for that.
9. **Board YAML schema is enforced by MCP `create_board`:** `sd.format: fat32` and `flash_size_mb` are valid board fields; `-sd-format`/`-sd-dir` can override a board at CLI runtime, while MCP uses board YAML or `load_board`/`create_board`.

---

For complete flag details, `boards.yaml` syntax, debugging, profiling, Zephyr/C/TinyGo notes, and peripheral recipes, see the full documentation at <https://github.com/akhenakh/rp2350sim/tree/main/docs>.

