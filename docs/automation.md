# Scripted automation

The emulator has a Playwright-style automation layer for touchscreens, board
controls and console I/O. Actions run on the virtual clock, so a scenario is
deterministic and the same program runs from the CLI, from a headless UI
snapshot, or from the desktop UI.

Two pieces make a scenario:

- `touch.targets` in `boards.yaml` name rectangles on the logical display.
- `scenarios:` in `boards.yaml` list ordered steps.

The UI can record a scenario for you and copy it back as YAML or `-do` flags.

## Quick start

```yaml
  - id: touch-lcd2
    # ... lcd, touch, imu ...
    touch:
      bus: 0
      addr: 0x15
      int: 29
      rst: 20
      width: 240
      height: 320
      rotation: 90
      targets:
        - { id: centre, label: Centre, x: 140, y: 100, w: 40, h: 40 }
    scenarios:
      - name: tap-centre
        description: Tap the centre target after the demo boots
        steps:
          - wait_console: "touchlcd lcd ready"
          - tap: { target: centre, hold: 150ms }
          - wait: 100ms
          - assert_console: "touchlcd touch"
```

```sh
rp2350sim -board touch-lcd2 -fw build/touchlcd.elf -seconds 3 -scenario tap-centre
```

`-list-scenarios` prints the names. `-scenario` runs a named list; `-do` adds
one inline action per flag:

```sh
rp2350sim -board touch-lcd2 -fw build/touchlcd.elf -seconds 2 \
  -do "wait-console:touchlcd lcd ready" \
  -do "tap:centre,hold=150ms" \
  -do "wait:150ms" \
  -do "assert-console:touchlcd touch"
```

A failed assertion or a script that does not finish within the run budget exits
6 (see [cli.md](cli.md#exit-codes)); `-summary-file` adds `scenario`,
`scenario_steps`, `scenario_position`, `scenario_done` and `scenario_failed`.

## Targets

Target `x`/`y`/`w`/`h` are in the logical display frame: the `lcd` width and
height **after** its rotation. The UI maps them to the touch controller through
the same rotation path as a mouse click, so one board file works for 0/90/180/
270 panels. A target must fit inside the display and its id must be unique.

`tap: centre` presses the target's centre. Without a target, points are display
pixels; prefix `native:` to address the controller frame directly:

```yaml
- tap: "160,120"
- tap: { x: 119, y: 160, native: true }
```

## Steps

Durations are Go durations (`150ms`, `1.5s`) or bare milliseconds. Steps run in
order; a duration step delays the next one.

| step | value | meaning |
|---|---|---|
| `wait` | duration | sleep for that much virtual time |
| `wait_console` | text or `{text, timeout}` | wait until the text appears **after this step starts** |
| `wait_frame` | N | wait for N new LCD draw commands |
| `wait_pixels` | N | wait for N new stored LCD pixels |
| `wait_pixel` | `{x, y, color, tolerance, timeout}` | wait until a display pixel matches |
| `tap` | target, `x,y`, or `{target/x/y, native, hold, gesture}` | press and release; default hold 80 ms |
| `drag` / `swipe` | `{from, to, duration, interval, gesture}` | interpolated contact across the panel |
| `press` / `release` | input id | hold or release a button/BOOTSEL |
| `button` | id or `{id, hold}` | press and release a button |
| `switch` | `{id, on}` | set a slide switch |
| `encoder` | `{id, steps, interval}` | one quadrature phase per step; four make a detent |
| `adc` | `{id, volts}` | set the pot/slider voltage |
| `bootsel` | `on`/`off`/`{hold}` | latch or pulse BOOTSEL |
| `console` | text | send bytes to USB CDC and UART0 (`\n`, `\r`, `\xNN`) |
| `screenshot` | path | write the current LCD frame as PNG |
| `assert_console` | text | fail unless the whole console buffer contains the text |
| `assert_pixel` | `{x, y, color, tolerance}` | fail unless the pixel matches |
| `assert_pin` | `{pin, level}` | fail unless a GPIO is `high` or `low` |
| `nrf24` | `{op: rx, pipe, data}` or `{op: ack, enabled, data}` | inject a radio packet, or set the peer's ACK/payload |
| `wait_nrf24` | `{tx, rx, failed, timeout}` | wait until the given counters reach **at least** the supplied values |
| `assert_nrf24` | `{tx, rx, failed, tx_payload, rx_payload}` | fail unless the supplied counters **equal** the values and/or the last payloads match |
| `fault` | `{pc, kind, core, nth, reg, bit, when}` | arm a deterministic CPU fault trigger when this step runs |
| `trap` | `{pc, core, label}` | arm a sentinel/trap address when this step runs |
| `log` | text | write a line to the scenario log |

`gesture` is `click`, `double`, `long`, `up`, `down`, `left` or `right`. Plain
taps and drags do **not** set the CST816D gesture register; request one when the
firmware reads it. A `long` gesture raises the default hold to 500 ms.

Input ids are the `inputs:` ids from the board (`btn1`, `sw1`, `enc1`, `pot1`,
`bootsel`). Encoder `steps` are quadrature phases, matching `--input enc=+N` and
the UI's per-click stepping; four steps make one detent.

### nRF24 steps

`nrf24` drives the board's scripted radio peer. `op: rx` puts a packet on the
air on `pipe` 0-5 (up to 32 bytes); the receiver must already be in RX mode or
the packet is lost, exactly like real RF. A firmware that has just raised CE
needs the 130 us PLL settle, so a 1-5 ms `wait` after the "listening" line
keeps the scenario deterministic. `op: ack` sets whether the peer
acknowledges the next transmission; `data` attaches an ACK payload (needs the
firmware's `EN_ACK_PAY`/`DPL` bits).

```yaml
- wait_console: { text: "nrf24: listening", timeout: 2s }
- wait: 5ms                 # let the 130 us RX settle complete
- nrf24: { op: rx, pipe: 0, data: "04 de ad be ef 00 00 00" }
- wait_console: "nrf24: tx ok"
- nrf24: { op: ack, enabled: false }
- wait_nrf24: { failed: 1, timeout: 2s }
- assert_nrf24: { tx: 1, failed: 1 }
```

`tx` counts completed transmissions (`TX_DS`), `failed` counts `MAX_RT`
exhaustions and `rx` counts packets accepted into the RX FIFO. In `wait_nrf24`
the supplied counters are minimums; in `assert_nrf24` they are exact, so
`failed: 0` is a real assertion. Payload fields use the same hex spelling. A
board without an `nrf24` block fails the step with "board has no nRF24 radio".

### Fault steps

A `fault` step arms one deterministic CPU trigger at that point in the
scenario, adding it to any triggers declared by the board's `faults:` list or
the CLI `-fault` flags. See the [fault and trap guide](faults.md#fault-injection)
for all fault kinds, field constraints, windows/skew and summary output. The `nth` count starts from zero when the step runs, so
the step must target a PC the firmware reaches after the step, not one already
executed earlier. Use an ELF symbol (resolved from the loaded firmware) or a
hex address. A bad symbol, invalid spec or duplicate `(core, pc, nth)` fails
the scenario with exit code 6 instead of silently continuing.

```yaml
- wait_console: "ready"
- fault: { pc: main.worker, kind: reg-bitflip, reg: r3, bit: 7, when: after }
- wait: 100ms
- assert_console: "recovered"
```

The same spec fields apply as `-fault`, including `skew`/`window` and the
`pc-skew`/`fetch-skew` effect models; these are architectural abstractions with
no pipeline or sub-cycle timing simulation. A `skip`/`opcode-bitflip` window is
cancelled by exception entry or return.

### Trap steps

A `trap` step arms a sentinel address that normal execution should never reach.
The board-level `traps:` list and CLI `-trap` flags are installed at boot; a
scenario `trap:` step adds its sentinel when the step runs. See the
[fault and trap guide](faults.md#trapsentinel-oracle) for trap semantics, logs, summary
and MCP fields. If execution reaches
any armed sentinel, the chip stops before executing it, logs `trap hit`, and the
CLI exits 7. A bad symbol, invalid address or duplicate overlapping trap fails
the scenario with exit code 6.

```yaml
- wait_console: "ready"
- trap: { pc: main.commit_sled_end, core: 0, label: commit_guard }
- wait: 100ms
```

### Inline actions

`-do` accepts one action per flag:

```text
wait:150ms
wait-console:TEXT
wait-frame:2
wait-pixels:153600
wait-pixel:10,20,#22cc55,tol=8,timeout=2s
tap:centre,hold=150ms,gesture=click
tap:160,120
swipe:240,120->40,120,dur=150ms,gesture=left
press:btn1   release:btn1
button:btn1,hold=100ms
switch:sw1=on
encoder:enc1=2
adc:pot1=2.5
bootsel:hold=200ms
console:status\n
screenshot:/tmp/opencode/step.png
assert-console:ready
assert-pixel:10,20,#22cc55,tol=8
assert-pin:0=high
nrf24:rx,pipe=0,data=04 DE AD BE EF
nrf24:ack,on=false
wait-nrf24:tx=1,timeout=2s
assert-nrf24:tx=1,failed=0
fault:pc=main.worker,kind=reg-zero,reg=r0,when=after
trap:pc=main.commit_sled_end,core=0,label=commit_guard
log:checkpoint
```

The `nrf24` action takes a positional `rx` or `ack`; `data`/`payload` is hex.
`wait-nrf24` and `assert-nrf24` take `tx`, `rx`, `failed`, `tx-payload`,
`rx-payload` and (for the wait) `timeout`. `fault:` accepts the same
comma-separated `key=value` spec as `-fault`; `trap:` accepts
`pc=ADDR|SYMBOL[,core=0|1][,label=NAME]`. See
[faults.md](faults.md) for the complete guide.

## Waits versus assertions

`wait_console` only scans output produced after the step begins. That makes
repeated waits meaningful (wait for the next `ready`). Output the firmware
already printed — for example a log line emitted during a held tap — must be
checked with `assert_console`, which scans the whole buffered console. The
bundled `touchlcd` demo prints its touch report while the contact is down, so
its scenario taps then asserts.

`wait_frame` counts LCD `RAMWR` commands (one per driver flush or rectangle),
not video frames. `wait_pixels` counts stored pixels, which is precise for a
full-screen refresh (240×320 = 76,800 pixels).

Pixel comparisons use a per-channel tolerance (default 8) to absorb RGB565
quantisation and backlight scaling. Colours are `#rgb`, `#rrggbb` or `0xRRGGBB`.

## UI automation

The LCD tab turns the panel into a live touch surface and adds the automation
controls under it.

![LCD automation controls: targets, gesture buttons and the recorder](images/ui-automation.png)

- **Hover readout** — the LCD header shows the display pixel, its native touch
  coordinate and the rendered `#rrggbb` under the pointer.
- **Targets / Hide targets** — toggle the target boxes over the panel. Boards
  with `touch.targets` get one chip per target; a click taps its centre with a
  150 ms hold.
- **`← → ↑ ↓`** — swipe across the panel with the matching CST816D gesture
  code (left, right, up, down).
- **Double** — two 60 ms taps 80 ms apart at the panel centre; the second
  carries the `double` gesture.
- **Long** — a 700 ms hold at the panel centre with the `long` gesture.
- **Record / Stop recording** — arm or disarm the recorder.
- **Play** — run the recorded steps on the current machine.
- **Reset & Play** — reset the machine, then run the recording from step one.
- **Copy CLI** — copy the recording as repeatable `-do` flags.
- **Copy YAML** — copy the recording as a `scenarios:` block ready to paste
  into a board file.
- **Clear** — drop the recorded steps.
- **Stop** — cancel a running scenario (shown while it is playing).
- **Status** — the scenario name, current step, failure reason and the last log
  lines appear under the chips.
- **Contact ring** — the live finger position is drawn on the panel, and the
  target boxes are coloured.

Each target chip and gesture button reports what it sent (`tapped Centre`,
`sent right swipe`, `sent double tap`, `sent long press`). A board that cannot
accept the action shows the compile error in the same line, for example
`drag needs an LCD and touch controller on the board`.

The recorder is shared by the LCD and Board tabs:

- **Record** captures LCD taps and drags plus board buttons, switches, encoder
  clicks and ADC releases, with the virtual-time gaps between them.
- A tap is recorded as one `tap` with its measured hold; a drag as one `drag`
  with its duration; an encoder click as one phase; a slider records one `adc`
  step when the drag ends.
- While recording the row shows `recording · N steps`; after stopping it shows
  `recorded · N steps`.
- **Play** compiles the steps against the selected board, so an unknown target,
  an out-of-range point or a missing input is reported under the controls
  instead of failing silently.
- Pressing **Play** before anything was recorded reports `nothing recorded —
  record a touch or board input first`.

The gesture row only appears on boards with a touch controller. A board with
no touch shows the recorder with a note to record board controls from the Board
tab; use a touch board (for example `touch-lcd2` or `pico2-lcd-lab`) to
exercise the target and gesture buttons. The sensor-lab firmware does not read
the touch controller, so on `pico2-lcd-lab` the visible effects are the contact
ring and the recorded steps; `firmware/touchlcd` prints the touch report.

Starting a board or resetting the machine replays the current scenario from
step one. `--lcd-targets` shows the target overlay in headless screenshots,
and `--scenario` / `--do` run the same steps without the window.

## Pitfalls

- **Slow firmware polls.** `firmware/touchlcd` reads the controller every
  100 ms; a tap held for 80 ms can fall entirely between polls. Wait for a boot
  line and use a hold of at least one poll period (150 ms in the bundled
  examples).
- **Shared reset.** On the Touch-LCD-2 the panel and touch controller share a
  reset line. A finger that is already down when firmware pulses reset is
  re-reported afterwards, so a tap at virtual time zero works; an extremely
  short tap before the controller is configured can still be missed.
- **Screenshots** write a host path. The browser build has no filesystem, so a
  `screenshot` step fails there.
- **Nothing runs while paused.** Scenario steps advance only when the machine
  steps; press Run (or use `-seconds`/`sim_run_for`) after loading.

## Bundled examples

- `pico2-inputs` / `demo` — wait for `inputs:`, press BTN 1, close SW 1, turn
  the encoder two steps, move the pot to 2.5 V and assert `enc=2`.
- `touch-lcd2` / `tap-centre` — wait for the demo, tap the centre target and
  assert the touch report.
- `touch-lcd2` / `swipe` — horizontal swipe with the `right` gesture.

Run them headlessly:

```sh
rp2350sim -board pico2-inputs -fw firmware/c/build/inputs.elf -seconds 5 -scenario demo
rp2350sim -board touch-lcd2 -fw build/touchlcd.elf -seconds 3 -scenario tap-centre
```
