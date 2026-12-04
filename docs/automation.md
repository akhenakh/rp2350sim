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
| `log` | text | write a line to the scenario log |

`gesture` is `click`, `double`, `long`, `up`, `down`, `left` or `right`. Plain
taps and drags do **not** set the CST816D gesture register; request one when the
firmware reads it. A `long` gesture raises the default hold to 500 ms.

Input ids are the `inputs:` ids from the board (`btn1`, `sw1`, `enc1`, `pot1`,
`bootsel`). Encoder `steps` are quadrature phases, matching `--input enc=+N` and
the UI's per-click stepping; four steps make one detent.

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
log:checkpoint
```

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

The LCD tab shows the display pixel, its native touch coordinate and the
rendered `#rrggbb` under the pointer. Boards with `touch.targets` get:

- **Targets** — draw the boxes over the panel.
- One chip per target — tap its centre with a 150 ms hold.
- `← → ↑ ↓` — directional swipes with the matching gesture code.
- **Double** / **Long** — gesture taps at the panel centre.

The recorder is on the LCD tab and the Board tab:

- **Record** captures LCD taps/drags and board buttons, switches, encoder clicks
  and ADC releases, with the virtual-time gaps between them.
- **Play** runs the recording on the current machine; **Reset & Play** resets
  first.
- **Copy CLI** emits `-do` flags; **Copy YAML** emits a `scenarios:` block ready
  to paste into a board file.
- A tap is recorded as one `tap` with its measured hold; a drag as one `drag`
  with its duration; an encoder click as one phase; a slider records one `adc`
  step when the drag ends.

The scenario name, current step, failure reason and last log lines are shown
under the chips. **Stop** cancels a running scenario. Starting a board or
resetting the machine replays the current scenario from step one.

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
