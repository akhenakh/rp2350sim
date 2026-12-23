# MCP server

`rp2350sim` and `rp2350sim-ui` can expose the live machine over the
[Model Context Protocol](https://modelcontextprotocol.io), so an LLM or agent
can load firmware, run it, inspect registers and memory, read the console,
drive touch and board controls, take screenshots and manage boards.

Both binaries share the same tool implementation (`internal/simmcp`) and the
same GUI-free machine (`internal/sim`). The CLI keeps its one-shot run loop
when no MCP flag is set; the UI keeps its Shirei window and applies MCP board
and tab changes on the UI thread.

## Starting a server

```sh
# stdio: the MCP client owns the process (Claude Desktop, an editor, ...)
rp2350sim -mcp-stdio

# HTTP: Streamable HTTP at /mcp, legacy SSE at /sse and /message
rp2350sim -mcp-http 127.0.0.1:8899
rp2350sim-ui --board touch-lcd2 --mcp-http 127.0.0.1:8899 firmware.elf
```

`127.0.0.1:0` binds a free port; the resolved URLs are logged to stderr:

```text
MCP HTTP server ready streamable=http://127.0.0.1:33205/mcp sse=http://127.0.0.1:33205/sse
```

A fixed port is incremented when it is already in use (up to 20 consecutive
ports), so an MCP client config normally keeps pointing at the same URL. The
resolved URL is always logged.

`rp2350sim-ui` also has an **MCP** button next to **GDB**. It starts
Streamable HTTP on `127.0.0.1:8899`, incrementing the port when it is busy,
logs the URL and shows it in the status line; the button then reads **Stop
MCP**. `--mcp-http HOST:PORT` starts the same listener at launch (the button
stops it), and restarting from the button reuses the stable port. `--mcp-stdio`
is independent and keeps sharing the same tool server.

`-board`/`-boards` and `-fw` seed the machine. Without a board the CLI starts
on `pico2` (switch with `load_board`); without firmware the machine is paused
until `load_firmware`/`load_flash` runs. The standalone CLI MCP machine runs in
turbo mode by default, so `sim_run_for` advances as fast as the host allows;
`sim_control set_turbo false` restores real-time pacing. The UI-hosted server
keeps the UI's pacing. `-mcp-stdio` cannot be combined with `-stdin` or
`-mcp-http`.

### Client configuration

A stdio client entry is just the command:

```json
{
  "mcpServers": {
    "rp2350sim": {
      "command": "rp2350sim",
      "args": ["-mcp-stdio"]
    }
  }
}
```

For HTTP, point a Streamable HTTP client at `http://127.0.0.1:8899/mcp`.

## Stdout contract

The normal CLI writes firmware console bytes to stdout. In `-mcp-stdio` mode
that path is disabled: firmware output stays in the machine's console/UART/trace
buffers and is read with `read_console`, `read_uart` and `read_traces`. Only
JSON-RPC frames go to stdout; `slog` diagnostics remain on stderr. The HTTP
transport does not use stdout at all.

## Tools

Every list, log and ring tool returns the newest 100 entries by default and
honours an explicit `limit` (and `offset` where it makes sense). The response
envelope always includes `returned`, `total` and `truncated`, so a model knows
when older data exists. Higher limits can return a lot of data.

### Simulation

| tool | purpose |
|---|---|
| `sim_status` | cycles, virtual time, PC/SP, run/halt, `trapped`/`trap_hit`, `faults`, hang explanation, board, firmware, flash size, reset reason, boot entry/type, `tbyb_pending`, low-power `power` state, PSRAM, XIP latency, BOOTSEL, GDB |
| `sim_control` | `run`, `pause`, `reset`/`reboot`, `set_turbo`, `set_xip_latency` (`xip_latency_cycles`), `stop_script` |
| `sim_run_for` | advance virtual seconds/cycles, optional `expect`, wall timeout, console tail; leaves the machine paused and reports `stalled` on halt/breakpoint/hang |
| `load_firmware` | `.elf`/`.uf2`/`.bin` or `.gob`, optional flash backing; UF2 accepts RP2350 Arm-S and absolute-family blocks |
| `load_flash` | boot a raw flash image, including PT25 or picobin `PARTITION_TABLE` boot-slot selection |
| `read_partitions` | parsed PT25/picobin table entries (including `tbyb_pending`), boot slot/offset, boot entry, reset reason and picobin `IMAGE_DEF` |
| `snapshot_save` / `snapshot_load` | full machine snapshots |
| `drive_input` | button/switch/ADC/encoder/BOOTSEL by board input id |
| `inject_touch` | tap, hold, swipe, named target, gesture |
| `run_scenario` | list/start/stop/status, `boards.yaml` scenario or inline DSL |
| `ui_select_tab` | switch the desktop UI tab (CLI reports unsupported) |
| `gdb_server` | start/stop/status the RSP listener |

### Boards

| tool | purpose |
|---|---|
| `list_boards` | ids, names, packages, scenario names |
| `get_board_spec` | full definition plus the original YAML |
| `get_board_schema` | the `boards.yaml` JSON Schema |
| `list_presets` | built-in I2C/SPI device presets |
| `validate_board_yaml` | line/column diagnostics and fixes |
| `create_board` | validate, save and/or load a board (in-memory when no path) |
| `load_board` | select and attach a board |

### Screenshots

`screenshot_lcd` (optionally with target boxes and the contact ring),
`screenshot_dvi`, `screenshot_scope` and `screenshot_logic` return an MCP image
content (`image/png`) plus a JSON metadata block (dimensions, lanes, pins,
measurements, trigger state). `save_path` also writes the PNG. When a board
declares several tapped buses, pass `protocol: uart|i2c|spi|pins` to
`screenshot_logic`; the default `auto` renders the first protocol with traffic.
The rendering code lives in `internal/devices/plot.go`, so headless and UI
captures use the same rasteriser. `configure_logic` can also export the current
capture as VCD or the portable text trace.

### I/O and buses

`read_console` / `send_console`, `read_uart` / `send_uart`, `read_otp`,
`read_gpio`, `get_bus_state`, `read_bus_events`, `bus_control`,
`read_traces`, `read_unhandled_mmio`.

### Analyzers

`configure_logic`, `read_logic`, `configure_scope`, `read_scope_data`. Scope
measurements use the same 10–90% rise/fall and duty code as the UI.

### Debugger and profiler

`debugger_state`, `debugger_control`, `debugger_breakpoints`,
`debugger_variables`, `debugger_symbols`, `read_memory`, `write_memory`,
`profiler_control`, `read_profiler`. Memory reads are side-effect free through
`Chip.PeekBytes`; writes go through the live bus.

### Peripherals

`read_peripherals` covers sensors/SD, network, USB, BLE, CAN, nRF24, GPS,
HID, MIDI, WS2812 and audio. Pass `kind="usb"` for the USB host enumeration,
MSC LUN probe results and CDC-NCM/ECM DHCP/ARP/TCP/HTTP probe state;
`kind="audio"` includes the detected I2S framing, slot width and rate;
`kind="sensors"` includes the microSD filesystem format. `peripheral_control`
sends HID/MIDI, updates GPS fields, injects nRF24 packets or ACK settings,
saves pcapng/WAV artifacts and flushes a host-backed SD directory with
`sync_sd`.

`sim_status.power` reports `active`, `pstate-pending`, `pstate` or `dormant`
mode with the dormant source and AON/Pstate wake deadlines.
`sim_status.trapped` and `sim_status.trap_hit` ({core, pc, cycle, label})
distinguish a sentinel stop from a halt; `sim_status.faults` lists configured
fault triggers with `core`, `pc`, `kind`, `nth`, `seen`, `fired` and any
register/bit/when/skew/window fields. Both also appear in `sim_run_for`'s
`status` object. See [faults.md](faults.md) for how to configure fault and trap
triggers and what their logs and summary entries mean.
`sim_status.tbyb_pending` and `read_partitions` expose an unbought TBYB slot
from the A/B OTA path (`firmware/c/ota_ab`). `load_board` /
`create_board` accept the documented board device blocks (`flash_size_mb`,
`sd.format: fat32`, `lcd.kind: st7701rgb`, `touch.kind: gt911`, nRF24, I2S
audio, `ble`, `otp`, `onewire`, `dht`, `ultrasonic`, `gps` and `can`);
`lcd4`, `touch-lcd4` and `pico2-pcm5102a` are built in.

## UI thread safety

The UI reads `selectedBoard`, `activeTab` and `boards` on the Shirei thread.
MCP handlers never touch them directly: board selection and tab changes are
queued with `uiDo` and drained at the top of `RootView`, then the handler waits
for completion (with a 2 s safety timeout). Machine state itself is protected by
`sim.Machine`'s mutex, so simulator tools can run while the UI paints.

The browser build (`GOOS=js GOARCH=wasm`) compiles `cmd/simui/mcp_js.go` instead
of the native transport file; `net/http` and `mcp-go` never enter the page.

## Tests

`internal/simmcp/server_test.go` drives the server with mcp-go's in-process
client (board lookup/validation/creation, GPIO and status, scope screenshots,
debugger/GDB, pagination, audio/USB peripheral views, partitions and SD
sync) and with a real Streamable HTTP client. The machine tests moved to
`internal/sim`, so both front ends are covered by the same package.
