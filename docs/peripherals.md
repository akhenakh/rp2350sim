# Peripherals from the CLI and the UI

Every emulated peripheral is reachable from both surfaces:

- the **headless runner** (`rp2350sim`), driven by flags and a firmware image;
- the **desktop UI** (`rp2350sim-ui`), driven by the selected board definition
  and its tabs.

The table below is the quick map. The sections that follow give the exact
commands and UI steps; the register-level wiring lives in
[boards.md](boards.md), and the complete flag list in [cli.md](cli.md).

| Peripheral | Headless runner | UI board key / tab | Reference firmware |
|---|---|---|---|
| GPIO/SIO, PWM, ADC | `-trace-pins`, `-logic-pins` | Board, Scope | `blinky`, `pico-examples` |
| Board controls (inputs) | `inputs` in `-boards` YAML | `inputs`, Board | `firmware/c/inputs` |
| UART0/1 | console, `-serial-tcp`, `-logic-uart` | `serial`, Console, Logic, UART | `uart`, `serialbridge` |
| SPI0/1 | `-logic-spi` | Logic | `protocols` |
| I2C0/1 | `-i2c-tcp`, `-i2c-preset`, `-logic-i2c` | `i2c_tcp` / `i2c_presets`, Bus, Logic | `busmaster`, `presets` |
| PIO | `-logic-pins`, `-continue-after-halt` | Logic, Scope | `piotest`, `ws2812` |
| USB CDC (TinyGo, TinyUSB) | `-input`, `-stdin`, `-expect` | Console | `echo`, `firmware/c/usbhello` |
| USB-MIDI / UART MIDI | `-usb-midi`, `-midi-uart`, `-midi-udp` | `midi`, MIDI | `midi` |
| USB HID (keyboard/mouse/gamepad) | `-usb-hid`, `-hid-out` | `hid` (auto-appears) | `hid`, `hidgamepad` |
| USB Mass Storage (MSC BOT) | automatic probe, `usb msc` log | no tab | pico-examples TinyUSB `cdc_msc`, `msc_dual_lun` |
| USB network (CDC-NCM/ECM) | automatic DHCP/ARP/HTTP probe, `usb net` log | no tab | pico-examples TinyUSB `net_lwip_webserver` |
| Audio (I2S/PDM/PWM) | `-audio-i2s`, `-audio-pdm`, `-audio-pwm`, `-audio-out`, `-audio-play` | `audio`, Audio | `audio` |
| PCM5102A I2S DAC | `-audio-i2s 3,4,2,format=left,bits=auto -audio-rate 0` | `audio: {kind: i2s, format: left, bits: 0, rate: 0}`, Audio | `pcm5102a` |
| HSTX / DVI | `-dvi-png` | `hstx`, DVI | pico-examples DVI |
| RP2350B QFN-80 | `-rp2350b` | `package: qfn80` | `pico-examples`, `plusw` |
| TRNG / SHA-256 | no user flag | no tab | pico-examples `rand`, `sha256` |
| POWMAN AON timer | no user flag | no tab | `firmware/c/aontimer`, pico-examples `low_power_*` |
| Low-power sleep/dormant/Pstate | no user flag | no tab | pico-examples `low_power_sleep/dormant/pstate` |
| FPv5-SP FPU / DCP (CP4) | no user flag | no tab | `firmware/c/floatdemo`, `firmware/c/dcp` |
| MPU / `MSPLIM`/`PSPLIM` | no user flag | no tab | [mpu.md](mpu.md), Zephyr, FreeRTOS-style kernels |
| GDB remote | `-gdb ADDR` | Debug, toolbar GDB | any ELF |
| DMA, timers, watchdog, SysTick/NVIC | no user flag | no tab | `pico-examples` |
| ST7789 LCD | `-lcd`, `-touch-lcd2`, `-lcd-png` | `lcd`, LCD | `lcd`, `touchlcd` |
| CST816D touch | `-touch-lcd2`, `-touch` | `touch`, LCD, Sensors | `touchlcd` |
| ST7701 RGB LCD | `-board lcd4` / `-board touch-lcd4`, `-lcd-png` | `lcd: {kind: st7701rgb}`, LCD | `firmware/c/lcd4`; Waveshare `lcd_image` / LVGL demos |
| GT911 touch | `-board touch-lcd4`, `-touch` | `touch: {kind: gt911}`, LCD, Sensors | Waveshare `lcd_touch`; TinyGo `touchlcd4` via `drivers/gt911` |
| PCF85063 RTC | `-board lcd4` / `-board touch-lcd4` | `i2c_presets: pcf85063`, Bus | `firmware/touchlcd4` via `drivers/pcf85063`; Waveshare `rtc_pcf85063` |
| QMI8658 IMU | `-touch-lcd2`, `-board touch-lcd4`, `-sensors` | `imu`, Sensors | `touchlcd`, `touchlcd4` |
| Battery monitor | `-touch-lcd2`, `-sensors` | `battery`, Sensors | `touchlcd` |
| microSD / FAT16–FAT32 | `-sd`, `-sd-dir`, `-sd-image`, `-sd-format` | `sd: {..., format: fat16\|fat32}`, Sensors | `sdcard`, `firmware/c/sdfat` |
| W5500 Ethernet | `-eth` | `ethernet: w5500`, Ethernet | `w5500` |
| W6300 Ethernet | `-w6300` | `ethernet: w6300`, Ethernet | `w6300` |
| CH9120 Ethernet | `-ch9120` | `ethernet: ch9120`, Ethernet | `ch9120` |
| CYW43439 Wi-Fi + BLE | `-cyw43439` | `wifi: {kind: cyw43439}`, Wi-Fi | `pico2w`, `pico2wnet`, `pico2wble`, `plusw`, `wificlock` |
| Virtual Wi-Fi (legacy CH9120) | `-ch9120` transport | `wifi`, Wi-Fi | `wifi` |
| BLE (BTstack symbol hooks) | `-ble` | `ble`, BLE | `firmware/c/ble` |
| WS2812B strip | `-ws2812 GPIO` | `ws2812`, LEDs | `ws2812` |
| QSPI PSRAM | `-psram 8 -psram-latency 6` | `psram`, Board status | `firmware/c/psram` |
| OTP fuses | `-otp`, `-otp-dump` | OTP | `firmware/c/otp` |
| Flash, OTA, A/B TBYB, flash size, XIP cache | `-flash`, `-flash-out`, `-xip-latency` | `flash_size_mb`, `--flash`, `--xip-latency`, Board banner | `firmware/c/ota`, `firmware/c/ota_ab` |
| Logic analyzer | `-logic-*`, `-vcd` | Logic | `protocols` |
| Oscilloscope | pin trace + `pincheck` | Scope | `pico2-analog`, `pico2-adc` |
| Bus Pirate target | `-i2c-tcp`, `-spi-tcp` | `i2c_tcp` / `spi_tcp`, Bus | `busmaster`, `busdevice` |
| Built-in bus presets (11) | `-i2c-preset`, `-spi-preset`, `-list-presets` | `i2c_presets` / `spi_presets`, Bus | `presets`, `touchlcd4` |
| Scripted I2C/SPI/UART devices | `-i2c-plugin`, `-spi-plugin`, `-uart-plugin` | `i2c_plugins` / `spi_plugins` / `serial_plugins`, Plugins and UART | `plugins/examples` |
| 1-Wire DS18B20 | `-onewire PIN[:C]` | `onewire`, Bus (Device logs) | `onewire` |
| DHT11/DHT22 | `-dht PIN[:KIND[:HUM[:TEMP]]]` | `dht`, Bus (Device logs) | `dht` |
| HC-SR04 ultrasonic | `-ultrasonic TRIG:ECHO[:CM]` | `ultrasonic`, Bus (Device logs) | `ultrasonic` |
| GPS / NMEA 0183 | `-gps UART[:LAT:LON]` | `gps`, GPS | `gps` |
| CAN 2.0B / MCP2515 | `-can CS[:INT[:PEER_ID]]` | `can`, CAN | `can` |
| nRF24L01+ radio | `-nrf24 CS:CE[:IRQ]` | `nrf24`, nRF24 | `nrf24` |
| ITM / DWT trace | `-itm` | Trace | `firmware/c/itmdemo`, `itm` |
| Sensor lab dashboard | all of the above | LCD, Scope, Bus, GPS, CAN, Trace | `lab` |

Build the demo firmware once with:

```sh
task firmware:blinky firmware:lcd firmware:touchlcd firmware:touchlcd4 \
  firmware:piotest firmware:ws2812 firmware:w5500 firmware:w6300 firmware:ch9120 \
  firmware:wifi firmware:pico2w firmware:pico2wnet firmware:pico2wble \
  firmware:wificlock firmware:protocols firmware:serialbridge firmware:busmaster \
  firmware:busdevice firmware:presets firmware:cores firmware:assigncore \
  firmware:sdcard firmware:audio firmware:pcm5102a firmware:midi firmware:hid \
  firmware:hidgamepad firmware:nrf24 firmware:onewire firmware:dht \
  firmware:ultrasonic firmware:gps firmware:can firmware:lab firmware:itm
```

## GPIO, PWM and ADC

**Headless.** `-trace-pins 25,15` logs every level change as a `slog` record.
For a real waveform, capture raw samples and measure them:

```sh
rp2350sim -fw build/blinky.elf -seconds 2 \
  -logic-pins 25 -logic-rate 1e3 -logic-board pico2 -logic-out blink.txt
pincheck -pin 25 -freq 2 -min-edges 4 blink.txt
```

PWM is a GPIO with a hardware duty cycle: `task run:blinky` checks the LED,
and the pinned pico-examples PWM test uses the same `pincheck` mechanism for
frequency and duty cycle. ADC inputs are GP26–GP29 on RP2350A and GP40–GP47 on
RP2350B, with the on-die temperature sensor on channel 4 or 8 respectively.
Conversions are paced (96 ADC clocks scaled by `DIV`) with an 8-entry FIFO,
`START_ONCE`/`START_MANY`, round-robin `AINSEL`, `DREQ_ADC` (48) and IRQ 35.
On the Touch-LCD-2 the battery divider is on GP28/ADC2.

**UI.** The **Board** tab shows the live GPIO view (function, direction,
level) as uniform fixed-width cards. The **Scope** pin picker offers every GPIO
(GP0–GP47; RP2350A packages bond GP0–29), uses width-aware rows so all pins fit
inside the window, and supports 1 MHz sampling with up to eight channels. The
`pico2-analog` board drives a 1 kHz sine on GP26 so the scope and the ADC have
a known signal.

The **Board** tab can also host virtual controls declared in `boards.yaml`:
pushbuttons, slide switches, rotary encoders, ADC pots/sliders and BOOTSEL.
`task ui:inputs` opens the `pico2-inputs` demo; see [ui.md](ui.md#board-inputs).

Reference boards: `pico2`, `pico2-analog`, `pico2-adc`, `pico2-inputs`. Tasks:
`task run:blinky`, `task ui:scope`, `task ui:inputs`.

## UART

**Headless.** UART0 is part of the firmware console and goes to stdout.
Expose either UART as a TCP server:

```sh
rp2350sim -fw build/serialbridge.elf -seconds 30 \
  -serial-tcp 1:127.0.0.1:0
# stderr: msg="uart bridge listening" uart=1 addr=127.0.0.1:39479
nc 127.0.0.1 39479
```

The format is `uart:host:port`, repeatable and comma-separated. Port `0`
picks a free port and logs it. Bytes written to the socket enter the UART RX
FIFO; firmware TX returns on the same connection. Connect promptly: virtual
time runs fast, so use `task ui:serial` for an interactive session.

`-logic-uart tx[,rx],baud` decodes a pin trace. Hardware UART traffic is also
tapped automatically in the logic trace. A Lua/WASM `serial_plugins` entry (or
`-uart-plugin`) can act as the device on a UART, with `uart_tx`/`uart_send`
for request/response framing; see [device plugins](plugins.md).

**UI.** Add a `serial` entry to a board and connect with `nc`; the assigned
address is listed in the **Console** tab and stays stable across firmware
resets. The **Logic** tab decodes UART frames with the board's `logic.uart`
pins, and the **UART** tab logs raw TX/RX byte streams. Reference board:
`pico2-serial`; task: `task ui:serial`.

## SPI and I2C buses

**Headless.** There is no generic "attach a chip on SPI" flag: real devices get
their own flag (`-lcd`, `-sd`, `-eth`, `-w6300`). To observe arbitrary traffic,
decode the pins:

```sh
rp2350sim -fw build/protocols.elf -seconds 0.5 \
  -logic-pins 18,19,16,17,4,5 \
  -logic-spi 18,19,16,17 -logic-i2c 4,5 \
  -logic-out protocols.txt
```

`-logic-spi SCK,MOSI[,MISO[,CS]]` and `-logic-i2c SDA,SCL` use the same
decoders as the UI. To make an external program act as the target instead, use
the [Bus Pirate bridges](#bus-pirate-i2c-and-spi-targets), or attach a Lua/WASM
`i2c_plugins`/`spi_plugins` model with `-i2c-plugin`/`-spi-plugin`; see
[device plugins](plugins.md).

**UI.** The **Logic** tab synthesises waveforms from the controller models
(no pin-rate sampling needed) and falls back to pin decoding for PIO or
bit-banged traffic. The **Bus** tab shows board devices, device logs,
built-in presets and Bus Pirate terminals. Devices may share an I2C bus when
their addresses differ, and an SPI bus when their chip selects differ; a
duplicate address or `bus`/`cs` pair is rejected when the board loads.

Reference boards: `pico2-analog`, `pico2-bus`. Task: `task ui:logic`.

## PIO

The PIO0/1/2 interpreter runs state machines per cycle. Firmware that starts a
PIO engine and returns from `main` halts the core while the engine keeps
running; add `-continue-after-halt` so the capture remains valid (it implies
`-allow-halt`).

**Headless.**

```sh
rp2350sim -fw build/piotest.elf -seconds 0.3
rp2350sim -fw build/ws2812.elf -seconds 1.7 -ws2812 0
```

**UI.** PIO output appears on the **Scope**; bit-banged protocols are decoded
by the **Logic** tab from pin traces. Reference firmware: `piotest`, `ws2812`.

## USB CDC console

**Headless.** USB CDC and UART0 share the console. Send input with `-input`,
`-input-file` or `-stdin`; assert output with `-expect` and
`-stop-on-expect`:

```sh
printf 'hello\r' | rp2350sim -fw build/echo.elf -seconds 1 -stdin
```

Both the TinyGo CDC console and stock Pico SDK TinyUSB CDC stdio work. The
emulated host follows the configuration descriptor, the DPRAM buffer addresses
in `EP_CONTROL`, the control status stage and host OUT data PIDs.

**UI.** The **Console** tab shows USB CDC + UART output. Click it to focus,
then type; Enter, Backspace, Tab and the arrow keys reach the firmware. UART0
receives input immediately; USB bytes wait until CDC is enumerated and its OUT
endpoint is armed. UART bridges and Bus Pirate status lines are listed in the
same tab.

![Console tab with TinyUSB CDC output](images/console.png)

Reference firmware: `echo` (TinyGo), `firmware/c/usbhello` and
`firmware/c/usbecho` (TinyUSB). Tasks: `task ui`, `task c:usbhello`,
`task c:usbecho`.

## ST7789 LCD

**Headless.** Two wirings exist:

```sh
# RP2350-GEEK / pico2-lcd wiring: SPI1, CS GP9, DC GP8, RST GP12
rp2350sim -fw build/lcd.elf -seconds 1 -lcd -lcd-png lcd.png

# Touch-LCD-2: SPI0, CS GP17, DC GP16, RST GP20, rotated 90°
rp2350sim -fw build/touchlcd.elf -seconds 1 -touch-lcd2 -lcd-png touch.png
```

**UI.** The **LCD** tab renders the framebuffer at panel resolution. Boards
declare `lcd` with `spi`, `cs`, `dc`, `rst`, `width`, `height`, `rotation` and
an optional `backlight` pin. Clicking or dragging the panel injects a touch on
boards that also declare `touch`; the UI maps the rotated view back to native
panel coordinates.

![LCD tab on the RP2350-GEEK board](images/lcd.png)

Reference boards: `geek`, `pico2-lcd`, `touch-lcd2`, `pico2w-lcd`. Tasks:
`task lcd`, `task ui:lcd`, `task ui:touchlcd`.

## Touch, IMU and battery

**Headless.** Use `-touch-lcd2`, then inject a deterministic tap and print the
sensor state:

```sh
rp2350sim -fw build/touchlcd.elf -seconds 3 -touch-lcd2 \
  -touch 120,200 -touch-at 1s -touch-hold 500ms -sensors
```

`-touch` uses native panel coordinates; `-touch-at`/`-touch-hold` place the
down event in virtual time. `-sensors` logs the last touch, acceleration,
temperature, card size and the battery/backlight values at exit.

**UI.** The **Sensors** tab shows the live touch point (X, Y, contact), QMI8658
acceleration/rate and die temperature, battery voltage with the ADC raw value
and divider, PWM backlight duty and card size. The card state is read-only;
inject touches by clicking or dragging the **LCD** panel.

![Sensors tab on the RP2350-Touch-LCD-2](images/sensors.png)

Reference board: `touch-lcd2`. Task: `task ui:touchlcd`.

## ST7701 RGB LCD, GT911 and PCF85063 (LCD-4 boards)

`lcd4` and `touch-lcd4` model Waveshare's RP2350-LCD-4 / RP2350-Touch-LCD-4
(RP2350B, 480×480 IPS). The ST7701S panel is a 16-bit RGB parallel bus driven
by PIO (DE, VSYNC, HSYNC, PCLK, data GP24–39) with a bit-banged 9-bit init
link; it has no GRAM, so the model captures the streamed RGB565 frame. The
touch version adds a GT911 controller on I2C1 at `0x5D` (multi-point reports
are collapsed to the single point the host injects). Both boards also carry a
QMI8658 IMU, an MCP2515/XL2515 CAN controller, a PCF85063 RTC on I2C1 at
`0x51` (INT GP0, the `pcf85063` preset), RS485 on UART1 and a PWM buzzer on
GP1.

**Headless.** The boards carry board-specific panel and bus wiring:

```sh
rp2350sim -fw firmware/c/build/lcd4.elf -seconds 1 -board touch-lcd4 -lcd-png lcd4.png
rp2350sim -fw build/touchlcd4.elf -seconds 4 -board touch-lcd4 \
  -touch 240,240 -touch-at 2s -touch-hold 800ms -sensors
```

`-lcd-png` exports the captured frame; `-touch` uses native 480×480
coordinates. The ST7701 panel has no TinyGo display driver yet:
`firmware/touchlcd4` exercises GT911, QMI8658, PCF85063 and the CAN
controller, while `firmware/c/lcd4` drives the panel over its PIO/DMA RGB
stream. Waveshare's Pico SDK `lcd_image`, `lcd_touch`, `rtc_pcf85063` and LVGL
demos also run against these models. The 1-bit SDIO microSD slot is not
emulated (`sd:` is intentionally absent).

**UI.** Boards declare `lcd: {kind: st7701rgb, ...}` and, on the touch model,
`touch: {kind: gt911, ...}`; the PCF85063 is an `i2c_presets` entry. The LCD
tab renders the captured frame and accepts taps, the Sensors tab reports
GT911/QMI8658 state, and the Bus tab shows the RTC preset state. Use
`--board lcd4` or `--board touch-lcd4` (tasks `task ui:touchlcd4`,
`task run:touchlcd4`).

## HSTX and DVI

**Headless.** The HSTX command expander and TMDS encoder are decoded into a
framebuffer. `-dvi-png PATH` writes the last complete frame:

```sh
rp2350sim -fw build/pico-examples/build/dvi_out_hstx_encoder/dvi_out_hstx_encoder.elf \
  -seconds 0.5 -dvi-png dvi.png
```

The reference firmware is the stock pico-examples `hstx/dvi_out_hstx_encoder`
(640×480 RGB332 on GP12–19); `task picoexamples:build` builds it. Frames are
captured at the active width; the height is inferred from the common DVI modes
(640×480, 320×240, 800×600, 1280×720). RAW/RAW_REPEAT and TMDS/TMDS_REPEAT
commands, including multi-word counts and repeat rotation, are expanded. Serial
TMDS output timing is not modelled.

**UI.** The `pico2-dvi` board enables the **DVI** tab, which shows the last
frame and offers **Save PNG**. `task ui:dvi` opens it; `task ui:dvi:png`
renders it headlessly.

![DVI tab with the stock HSTX example](images/dvi.png)

## microSD and FAT16/FAT32

**Headless.** `-sd` attaches the GEEK-wiring card; `-touch-lcd2` includes the
Touch-LCD-2 card. Back it with a host directory or a raw image:

```sh
rp2350sim -fw build/sdcard.elf -seconds 4 \
  -sd -sd-dir build/sdcard-host
```

A directory is packed into FAT16 at startup (FAT32 with `-sd-format fat32` or
`format: fat32` in the board) and firmware writes are mirrored back after they
settle (~50 ms of virtual time). Files the firmware deletes are removed from
the host directory; host files that were never on the card are not deleted, and
symlinks are skipped. `-sd-dir` and `-sd-image` are mutually exclusive; without
either, a built-in FAT16 card is used. A raw FAT16/FAT32 image is served as
blocks for the run (detected as FAT16 or FAT32); images built from a host
directory sync back to that directory through the matching FAT16 or FAT32
parser. The Pico SDK FatFs fixture (`firmware/c/sdfat`) validates
mount/read/write/unlink on both formats.

**UI.** Boards use `sd: {spi, cs, dir, [format]}` (or `image`), with
`format: fat16` (default) or `format: fat32`; `-sd-format fat32` overrides a
board's format for one run. The **Sensors** tab shows the card size and source
directory, and MCP `read_peripherals(kind="sensors")` reports the detected
format (and `sync_sd` flushes host-backed writes immediately). Distributed
boards use `sdcards/geek` and `sdcards/touch-lcd2` relative to the UI's working
directory. Firmware writes
sync back on the next interval; host edits are picked up on the next start.

Reference board: `geek`, `touch-lcd2`. Task: `task run:sdcard`.

## Ethernet: W5500, W6300 and CH9120

All three modules proxy sockets to the host network stack, so the firmware can
reach servers running on this machine.

**Headless.**

```sh
# W5500 or W6300 on SPI0 CS GP17
build/ethhost &
rp2350sim -fw build/w5500.elf -seconds 4 -eth
rp2350sim -fw build/w6300.elf -seconds 4 -w6300

# CH9120 UART-to-Ethernet on UART1 (GP20/21), CFG0 GP18, RST GP19, TCPCS GP17
rp2350sim -fw build/ch9120.elf -seconds 2 -ch9120
```

`-eth` and `-w6300` are mutually exclusive. The runner logs each state change:

```json
{"msg":"network","status":"W5500 ip=10.0.2.15 ... tcp/9002 listen host=127.0.0.1:9002 guest=10.0.2.15:9002"}
```

`host=` is the address to connect to from this machine; the guest IP is an
emulated identity, not a host route. The summary JSON contains the same data
under `network`.

W5500/W6300 sockets support TCP client/server and UDP client/server. A UDP
client binds the guest `Sn_PORT` as its host source port; a UDP server binds it
on the first `RECV` (or `LISTEN`). Received datagrams include the WIZnet 8-byte
peer header, matching the chip; `drivers/w6300` strips it on receive. TCP
listeners bind the host wildcard so another machine can connect; use the
advertised `host=` address.

**UI.** The **Ethernet** or **Wi-Fi** tab shows the guest identity, one row per
socket with the reachable host address, and a live device log.

![Ethernet tab on the CH9120 board](images/ethernet.png)

Reference boards: `pico2-w5500`, `poe-eth`, `rp2350-eth`. Tasks:
`task run:w5500`, `task run:w6300`, `task run:ch9120`.

## Pico 2 W: CYW43439 Wi-Fi, BLE and legacy virtual Wi-Fi

There are three radio paths depending on the driver your firmware uses:

1. **CYW43439 gSPI (`-cyw43439`, boards `pico2w-cyw`, `plusw`,
   `pico2w-lcd`).** The stock `soypat/cyw43439` driver downloads firmware and
   runs WLC ioctls against the model; join/events, the virtual AP (DHCP, DNS,
   NTP, ARP) and the gVisor NAT data path run on top. `firmware/pico2wnet`
   validates DHCP, DNS and TCP.
2. **Virtual BLE symbol hooks (`-ble`, board `pico2-w-ble`).** Runs stock Pico
   SDK BTstack BLE firmware against the virtual controller: up to four links,
   a scripted Environmental Sensing GATT server for the central role, a
   scripted GATT client probe for the peripheral role, ATT reads/blob/writes
   and LE Secure Connections Just Works pairing. The C SDK's PIO/DMA gSPI
   Wi-Fi transport is not modelled. See [ble.md](ble.md).
3. **Legacy virtual Wi-Fi netdev (`-ch9120`, board `pico2w`).** Attaches a
   host-backed serial netdev over CH9120 for TinyGo `netdev.UseNetdev` demos
   (`firmware/wifi`):

   ```sh
   build/ethhost &
   rp2350sim -fw build/wifi.elf -seconds 3 -ch9120
   ```

**Headless.** `task run:pico2wnet` and `task run:pico2wble` exercise the
CYW43439 Wi-Fi and BLE shared-bus paths.

**UI.** `pico2w-cyw` and `pico2w` show the socket state under **Wi-Fi**;
`pico2-w-ble` shows the controller under **BLE**. The CH9120 firmware prints
`wifi echo: hello wifi`.

![Wi-Fi tab](images/wifi.png)

Reference boards: `pico2w-cyw`, `pico2w`, `pico2-w-ble`. Task: `task ui:wifi`.

## WS2812B

**Headless.** `-ws2812 GPIO` decodes the wire timing (GRB, T0H/T1H split,
reset gap) into colours:

```sh
rp2350sim -fw build/ws2812.elf -seconds 1.7 -ws2812 0
```

**UI.** The **LEDs** tab paints the last latched frame as swatches with their
hex values. Boards declare `ws2812: {pin}`.

![LEDs tab](images/ws2812.png)

Reference board: `pico2-ws2812`. Task: `task ui:ws2812`.

## QSPI PSRAM

**Headless.** Attach the optional QMI chip-select-1 device with `-psram`; the
size is in MiB and `-psram-latency` is the extra virtual time per access:

```sh
rp2350sim -fw firmware/c/build/psram.elf -seconds 2 \
  -psram 8 -psram-cs 8 -psram-latency 6 \
  -expect 'psram: ok' -stop-on-expect
```

The Pico SDK sees the device through boot RAM `FLASH_DEVINFO`, so
`psram_is_available()` and `psram_get_size()` work; window 1 stays read-only
until the SDK sets `XIP_CTRL.WRITABLE_M1`. `-psram-latency 0` makes it
SRAM-fast, while higher values slow the virtual clock for every access (timers
and DMA see the stall too). Accesses past the configured size are reported as
unmapped.

The cached (`0x11000000`) and uncached (`0x15000000`) window-1 views honour the
QMI `ATRANS4..7` pane translation, so firmware can map PSRAM anywhere in the
16 MiB window; `0x1d000000` bypasses translation and addresses the device
directly. Writing a translation register drops the instruction predecode
cache, like a real cache flush after a remap.

**UI.** The `pico2-psram` board declares `psram: {size_mb: 8, cs: 8, latency:
6}`; the Board status line shows `PSRAM 8 MB · 6 cyc`. `task ui:psram` loads
the C demo.

![PSRAM board](images/psram.png)

Reference firmware: `firmware/c/psram`. Tasks: `task c:psram`,
`task ui:psram`. After the pattern and timing check the fixture idles in
`WFI`, so a finished run fast-forwards instead of spinning and tripping the
hang detector.

## RP2350B (QFN-80)

**Headless.** `-rp2350b` models the QFN-80 package: SYSINFO reports package
select 0 and the pin model exposes GP0–GP47. PIO `GPIOBASE` 0/16 gives its
32-pin window access to GP32–47.

**UI.** Set `package: qfn80` in `boards.yaml`; the `pico2b` board does this.
The Board tab and GPIO table list all 48 pins, and the scope offers GP0–GP47.
Pass `--board pico2b` (or select it in the picker).

![RP2350B board with 48 GPIOs](images/rp2350b.png)

The RP2350A default remains 30 GPIOs; `rp2350sim -rp2350b` is the headless
equivalent. See [boards.md](boards.md#rp2350b-qfn-80) for the package limits.

## OTP fuses

**Headless.** The OTP array is 4096 rows of 24 bits with fuse semantics and
Hamming ECC. Seed it and dump the result as JSON:

```sh
rp2350sim -fw firmware/c/build/otp.elf -seconds 0.3 \
  -otp-dump otp.json -expect "OTP demo: ok" -stop-on-expect
rp2350sim -fw firmware/c/build/otp.elf -seconds 0.3 -otp otp.json
```

Rows with `raw` are restored verbatim (corrupted ECC round-trips); rows with
only `data` get fresh ECC.

**UI.** The **OTP** tab shows 64 pages of 64 rows, programmed counts and the
effective secure/non-secure and software locks. Click a page to inspect data,
raw 24-bit values and ECC status. It follows the last programmed row until you
pick a page. A board can carry pre-burnt fuses with the `otp:` key in
`boards.yaml` (`file`, inline `rows`, optional `persist`); `rp2350sim-ui --otp
PATH` overrides the board file for the session. The header names the seed
source and row count, so factory rows are distinguishable from firmware
writes. Reset, Load and `--watch` keep the programmed rows; selecting a board
starts from that board's seed. With `persist`, a fuse written by firmware is
saved to a `-otp-dump`-format file after the change and that file wins over
`file` on the next start.

![OTP tab after the C OTP example](images/otp.png)

Reference firmware: `firmware/c/otp`. Task: `task c:otp`.

## TRNG, SHA-256 and the AON timer

The RP2350 crypto and always-on blocks are functional; they have no UI tab, so
the runner console is the interface:

```sh
# SHA-256 vector + 1 MB NIST test, with and without DMA
rp2350sim -fw build/pico-examples/build/sha256/hello_sha256.elf \
  -seconds 3 -expect Success -stop-on-expect

# pico_rand distribution test through the TRNG
rp2350sim -fw build/pico-examples/build/rand/rand.elf \
  -seconds 3 -expect 'All done' -stop-on-expect

# POWMAN 1 kHz timer, alarm and IRQ 45 through pico_aon_timer
rp2350sim -fw firmware/c/build/aontimer.elf -seconds 2 \
  -expect 'aon alarm 1001' -stop-on-expect
```

The TRNG produces deterministic EHR words from a seeded stream; reading the
last EHR word starts a new 192-bit sample. SHA-256 supports word, halfword and
byte WDATA writes (including DMA_SIZE_8), BSWAP and SUM0–7. POWMAN models the
millisecond counter, set/read time, alarm, timer IRQ, LPOSC/XOSC tick-source
selection and the low-power modes below.

Reference firmware: pico-examples `sha/sha256` and `system/rand`,
`firmware/c/aontimer`. Tasks: `task c:aontimer`, `task picoexamples:build`.

## Flash and OTA

**Headless.** `-flash PATH` loads a raw flash image (16 MiB by default; a board
sets `flash_size_mb` to 1, 2, 4, 8, 16 or 32 MiB) and writes the full configured
array back after a reset and at exit; `-flash-out PATH` only writes the final
image. A flat image
is the default; a raw image may carry a real RP2350 picobin
`PARTITION_TABLE`/`IMAGE_DEF` block loop or the emulator's `PT25` A/B table
(see [cli.md](cli.md)). The synthetic bootrom serves the real table through
`rom_get_partition_table_info`, `get_b_partition`, `pick_ab_partition` and
`explicit_buy`; signed boot and OTP anti-rollback policy are not implemented.

```sh
rp2350sim -fw firmware/c/build/ota.elf -flash build/ota.bin -seconds 2 \
  -expect "ota v2 running" -stop-on-expect
rp2350sim -flash build/ota.bin -seconds 0.2 -quiet
```

**A/B Try-Before-You-Buy.** `firmware/c/ota_ab` demonstrates an A/B update:
slot A embeds a TBYB slot B image, writes it at the slot B offset found via the
partition-table bootrom APIs, and performs a `FLASH_UPDATE` reboot. The good
payload passes its self-test, calls `rom_explicit_buy` (clearing the TBYB flag
and erasing slot A's first sector), and survives a normal reboot on slot B. The
failing payload does not buy and lets its shortened watchdog reset: the next
normal boot skips the TBYB slot and returns to slot A. `task c:ota-ab` runs
both fixtures.

**UI.** Pass `--flash` to load and persist a raw backing image. When a firmware
file is also supplied, the backing image is restored first and the firmware
segments are applied over it; a missing backing file starts erased. After a
reset the **Board** tab shows a banner naming the flash image, its boot number
and entry point; the status line changes the ELF name to `(flash)`. `task ui:ota` and
`task ui:ota-png` run/render the demo.

![Board banner after an OTA self-update](images/ota.png)

Raw flash images can also carry a real RP2350 picobin `PARTITION_TABLE` and
`IMAGE_DEF` block loop (or the simpler PT25 table): the bootrom-style loader
picks the highest-version executable slot (preferring non-TBYB on a normal
boot), maps its storage into the `0x10000000` window, and
`rom_reboot(FLASH_UPDATE)` prefers the slot just written for exactly one boot.
`rom_explicit_buy` commits a TBYB image; without it a watchdog reset returns to
the other slot. Pico-examples `flash/partition_info` validates the ROM partition
query path. See [cli.md](cli.md#flash-and-self-update).

**XIP cache and flash latency.** The cached `0x10000000` window is backed by the
RP2350's 16 KiB, two-way set-associative, 8-byte-line XIP cache (1024 sets).
Each miss charges `-xip-latency` virtual cycles (default 16) and a hit is free;
accesses that straddle two lines pay for both. The `0x14000000` no-cache and
`0x1c000000` no-translate aliases bypass the cache and always pay the raw
latency, cache-maintenance writes at `0x18000000` invalidate lines, and the
streaming FIFO reads external memory without allocating, so large streams do
not evict code. PSRAM on QMI CS1 keeps its separate `-psram-latency` path.

Reference firmware: `firmware/c/ota` (single slot) and `firmware/c/ota_ab`
(A/B TBYB update and rollback). Tasks: `task c:ota`, `task c:ota-ab`.

## Logic analyzer

**Headless.** Capture hardware UART/SPI/I2C taps, raw pin samples, or both:

```sh
rp2350sim -fw build/protocols.elf -seconds 0.5 \
  -logic-pins 0,1,4,5,18,19,16,17 \
  -logic-uart 0,1,115200 -logic-i2c 4,5 \
  -logic-spi 18,19,16,17 -logic-out trace.txt
```

`-logic-rate` sets the sample rate (2 MHz default) and `-logic-depth` the ring
depth (16384). Without `-logic-out` the file is
`logic-analyze-trace-<date>-<board>.txt` in the current directory; set the
board name with `-logic-board`. The text includes complete UART/SPI/I2C tap
logs for every bus. `-vcd PATH` writes the digital pin window as an IEEE 1364
value change dump for GTKWave or PulseView. Capturing pins installs a periodic
sampler on the requested grid, which keeps idle fast-forward available.

**UI.** The **Logic** tab shows synthesised waveforms, decoded UART/I2C/SPI/USB
sections and **Save trace**/**Save VCD** buttons. Save trace writes the same
text format (with a USB CDC section and full event logs); Save VCD writes
`logic-trace-<date>-<board>.vcd`.

![Logic tab](images/logic.png)

Reference board: `pico2-analog`. Task: `task ui:logic`.

## Audio

GPIO/PWM audio, I2S and PDM can be decoded into a WAV file, played on the
host, and shown in the UI. The decoder samples pins on every emulated cycle,
so it needs no firmware support.

**Headless.** Exactly one source, plus `-audio-out` and/or `-audio-play`:

```sh
rp2350sim -fw build/audio.elf -seconds 1 -audio-pwm 0 -audio-out tone.wav
rp2350sim -fw fw.elf -seconds 2 -audio-i2s 4,5,6,16 -audio-out i2s.wav
rp2350sim -fw fw.elf -seconds 2 -audio-pdm 6,7,64 -audio-out mic.wav
# PCM5102A left-justified I2S, auto bits and rate, then play it
rp2350sim -fw build/pcm5102a.elf -seconds 2 \
  -audio-i2s 3,4,2,format=left,bits=auto -audio-rate 0 -audio-play
```

`-audio-pwm` averages the pin's high time over one output sample period, which
works for both hardware PWM (the duty becomes the sample) and a plain GPIO
square wave (TinyGo's `time.Sleep` toggle). A disabled PWM slice parks at the
low rail, so its raw capture is DC; playback removes that offset.

I2S follows the PCM5102A: `format=i2s` is Philips framing (LRCK low = left,
one delay bit), `format=left` is left-justified (LRCK high = left, MSB at the
LRCK edge, the PCM5102A FMT pin high). `bits=auto` measures the slot width
from the BCLK/LRCK ratio (16/20/24/32 bits) and `-audio-rate 0` measures LRCK,
so a firmware that does not state its format still decodes. PDM averages one
bit density over the decimation window. `tools/wavcheck` asserts rate,
channels, RMS and the fundamental; `-channel N` analyses one channel of a
stereo capture:

```sh
tools/wavcheck -rate 44100 -rate-tol 50 -channels 2 -channel 0 \
  -freq 440 -freq-tol 20 -min-rms 0.1 pcm5102a.wav
```

**UI.** The **Audio** tab shows the capture as a waveform with **Save WAV**,
**Play** and **Stop**. Playback removes the DC offset and applies fixed
headroom before handing the file to a host player: a decoded GPIO square wave
is full scale, and a pin parked high is pure DC, which can damage speakers or
hearing at system volume. The saved WAV is the unmodified capture.

![Audio tab](images/audio.png)

Reference boards: `pico2-audio` (PWM on GP0) and `pico2-pcm5102a` (PCM5102A
DIN GP2, BCK GP3, LRCK GP4, left-justified); firmware `audio` and
`pcm5102a`. Tasks: `task run:audio`, `task run:pcm5102a`,
`task audio:test`, `task audio:test:pcm5102a`, `task ui:audio`,
`task ui:pcm5102a`.

## MIDI

USB-MIDI (TinyGo `machine/usb/adc/midi`) and 31250-baud UART MIDI are
supported headlessly and in the UI.

**Headless.** `-usb-midi` enables the class endpoint; `-midi-uart` taps a UART;
`-midi-monitor` logs parsed messages; `-midi-udp` exposes a bidirectional
UDP-MIDI endpoint.

```sh
rp2350sim -fw build/midi.elf -seconds 5 -usb-midi -midi-monitor \
  -midi-udp 127.0.0.1:5004
```

A datagram of raw MIDI bytes is parsed (running status included) and delivered
to the firmware on endpoint 3 or the UART receive FIFO. Firmware messages are
logged and sent back to the last UDP sender. The UART tap watches TX only, so
an echo firmware cannot feed itself. When both `-usb-midi` and `-midi-uart` are
set, host messages are delivered to both transports. The emulated host accepts
the composite CDC+MIDI descriptor (`descriptor.CDCMIDI`) and enumerates endpoint
3 alongside the CDC console. System Exclusive (`F0`..`F7`) is not reassembled
or forwarded; the monitor reports the parsed channel and system messages only.

**UI.** The **MIDI** tab lists messages newest first with raw bytes and cycle
time, and provides a two-octave piano keyboard across the full panel width
with octave buttons and **Panic** (Note Off for held keys plus All Notes Off
on all channels). A key sends Note On on press and Note Off on release;
clicking or dragging plays a glissando, and keys the firmware plays light up.
Board changes flush those release messages to the old endpoint before switch.

![MIDI tab](images/midi.png)

Reference boards: `pico2-midi` (USB) and `pico2-midi-uart`; firmware `midi`.
Tasks: `task run:midi`, `task run:midi:uart`, `task ui:midi`,
`task ui:midi:uart`.

## USB HID

The emulated host enumerates USB HID keyboard, mouse and gamepad interfaces,
follows the configuration descriptor for interrupt endpoints, fetches the HID
report descriptor and sends `SET_IDLE`. Reports are decoded from that descriptor,
so composite devices (for example TinyGo's keyboard + mouse + media descriptor)
and custom gamepad layouts work without a hardcoded report format.

**Headless.** `-usb-hid` logs every decoded report; `-hid-out HEX` sends one
host-to-device output report once the interrupt OUT endpoint is armed (keyboard
LEDs are `02 01` for NumLock in TinyGo's descriptor).

```sh
rp2350sim -fw build/hid.elf -seconds 3 -usb-hid
rp2350sim -fw build/hid.elf -seconds 3 -usb-hid -hid-out 0201
rp2350sim -fw build/hidgamepad.elf -seconds 3 -usb-hid
```

Reports appear as `kind=keyboard|mouse|gamepad` with decoded text (`keys=A`,
`buttons=left dx=12`, `buttons=1 hat=right x=-12000`) and raw hex. The host
supports multiple HID interfaces and report IDs; the descriptor request uses the
class-specific length from the HID descriptor. `-bootsel` holds QSPI CS low,
which pico-sdk's HID composite example uses as its report trigger.

**UI.** The **HID** tab appears once an interface enumerates. It lists reports
newest first, shows the interface endpoints, and offers keyboard LED toggles plus
a generic output-report hex field for gamepad feedback. The firmware is the USB
device; the emulator is the host, so the monitor shows device-to-host reports and
the controls send host-to-device output reports.

Full page: [USB HID](hid.md).

Reference firmware: `hid` (TinyGo keyboard + mouse), `hidgamepad` (TinyGo
joystick). Tasks: `task run:hid`, `task run:hidgamepad`,
`task ui:hid`, `task ui:hidgamepad`, and `task ui:hid:composite` for pico-sdk's
keyboard/mouse/media/gamepad example (BOOTSEL latched). `task ui:hid:png`
renders the tab headlessly to `build/ui-hid.png`.

## USB Mass Storage and network classes

The emulated host follows the configuration descriptor beyond CDC/MIDI/HID.
Two class groups get an automatic functional probe once enumeration finishes,
so stock TinyUSB firmware can be exercised headlessly with no extra flags:

- **Mass Storage (BOT):** the host sends `GET_MAX_LUN`, then runs Bulk-Only
  Transport on the discovered bulk pair with `TEST UNIT READY`, `INQUIRY`,
  `READ CAPACITY(10)` and a one-block `READ(10)` (checking the FAT signature).
  LUN 1 is probed only when `GET_MAX_LUN` reports it. A summary line is logged
  as `"msg":"usb msc"` with `lun0`/`blocks0`/`block_size0`/`read0` and the
  matching `lun1` fields plus the INQUIRY strings. The host consumes the
  512-byte transfer packet by packet and handles full-speed SOF pulses for the
  TinyUSB RP2040 bulk-IN timing workaround.
- **CDC networking:** CDC-NCM (subclass `0x0D`) and CDC-ECM (subclass `0x06`)
  data interfaces are selected with `SET_INTERFACE` alternate setting 1. NCM
  reads NTB parameters, wraps Ethernet frames in 16-bit NTH16/NDP16 transfer
  blocks and reassembles incoming NTBs; ECM carries raw Ethernet frames over
  the bulk pair. An interrupt notification endpoint is drained silently.
  After enumeration a deterministic host client performs DHCP
  DISCOVER/OFFER/REQUEST/ACK, ARP, a TCP handshake to the DHCP server on port
  80 and `GET / HTTP/1.1`, then logs `"msg":"usb net"` with the lease
  (`ip`, `mask`, `router`, `dns`), `arp`, `http_status`, `http_bytes` and `ok`.
  The probe assumes a DHCP/HTTP server on the device (as in pico-examples
  TinyUSB `net_lwip_webserver`, whose lwIP example serves `192.168.7.1`);
  firmware without one logs a timeout summary instead.

RNDIS, isochronous endpoints and USB hubs are not modelled. Mass storage and
network host probes are validation/diagnostic clients, not a general USB
networking bridge to host sockets.

## Low-power modes

The POWMAN power manager and oscillator models support the stock Pico SDK
`pico_low_power` modes on RP2350 without firmware changes:

- **Sleep:** `low_power_sleep_for_ms`/`until_*_pin_state` use the normal timer
  alarm, WFI deep sleep, clock-gating registers (`CLKS_*_SLEEP_EN`) and the
  IO_BANK0 processor IRQ path. Smoke runs the full awake → sleep → wake cycle
  for `low_power_sleep_timer`.
- **Dormant:** writing the ROSC/XOSC `DORMANT` key freezes both cores with the
  oscillators stopped; the AON timer keeps counting from LPOSC (or the selected
  source) and wakes on its alarm (`PWRUP_ON_ALARM`) or a GPIO edge/level. GPIO
  wake uses either IO_BANK0 `DORMANT_WAKE` (modeled alongside the processor IRQ
  destinations) or POWMAN `PWRUP0-3`; firmware resumes inside
  `rosc_set_dormant`/`xosc_dormant`'s stability poll and reinitialises clocks.
  `low_power_dormant_timer` is smoke-tested through a complete dormant/wake
  cycle; GPIO wake is covered by unit tests and a scripted board scenario.
- **Pstate (switched-core power-down):** `powman_set_power_state` with the
  switched-core domain off records the sleep/wakeup state and waits for both
  cores to sleep; the AON alarm or a `PWRUP` GPIO edge wakes the chip and
  restarts firmware from the flash vector table (not a full reset). Virtual
  time, the AON timer/alarm state, POWMAN scratch registers (including the
  `pico_low_power` resume state) and `CHIP_RESET.HAD_SWCORE_PD` survive, as do
  SRAM power domains left on in the requested Pstate; powered-off SRAM banks
  are cleared. Persistent `__persistent_data` therefore survives when its
  bank is kept on. `low_power_pstate_timer` validates the full awake → pstate
  → reboot → persistent counter cycle in smoke.

`low_power_dormant` and `low_power_pstate` from pico-examples are built by
`tools/picoexamples.sh`; their timer variants are asserted in `task ci`.

## Oscilloscope

There is no headless oscilloscope. Use `-trace-pins`/`-logic-pins` for edges
and `tools/pincheck` for frequency/duty measurements.

The UI **Scope** has up to eight channels, each with its own colour, 1 MHz
sampling and a ~16 ms window. Any GPIO 0–47 can be added (RP2350A packages
only bond 0–29). The legend shows the latest voltage and live
frequency/duty/period readouts via the same edge measurement as `pincheck`. A
per-channel **10–90** toggle reports the 10–90% rise and 90–10% fall times from
the analog samples, or `rise/fall n/a` when an edge is too fast to contain both
thresholds.
**Trigger** supports Off/Rise/Fall/High/Low on a chosen GPIO; the trigger pin
is added to the channels if it is not already selected. A match freezes the
window with a quarter of post-trigger data and marks the trigger instant.
**Time Zoom** changes the window from 1× to 64×, **Range** selects 0.5, 1, 1.65,
2, 3.3 or 5 V full scale, and **Reset** restores 1×/3.3 V. `analog:` board
entries drive generated sine, square or triangle sources.

**Show FFT** adds a Hann-windowed, one-sided real FFT of the visible window below
the time trace; the button toggles to **Hide FFT**. The display is dBFS (the
selected range is 0 dB), defaults to a log frequency axis with a Log/Lin toggle,
and shows the selected channel and interpolated peak. With multiple channels the
GP −/+ selector chooses the analyzed trace. `--fft` starts with the spectrum
shown for headless renders.

![Scope with the 1 kHz sine on GP26](images/scope.png)

![Scope FFT of the same sine](images/scope-fft.png)

Reference board: `pico2-analog`. Tasks: `task ui:scope`,
`task ui:scope:fft`, `task ui:scope:png`, `task ui:scope:fft:png`.

## Bus Pirate I2C and SPI targets

The token reference, transcripts and fake-peripheral recipes are in
[bus-pirate.md](bus-pirate.md). The summary here is the peripheral guide.

**Built-in presets.** `-i2c-preset` and `-spi-preset` attach an embedded
device model directly, with no external process: `bme280`, `ssd1306`,
`mpu6050`, `at24cx`, `mcp23017`, `pca9685`, `sht4x`, `ds3231` and `pcf85063`
(I2C); `w25q16` and `mcp3008` (SPI). `-list-presets` prints the registry. For
example:

```sh
rp2350sim -fw build/blinky.elf -seconds 2 \
  -i2c-preset 0:bme280@0x76 -i2c-preset 0:mpu6050@0x68 \
  -spi-preset 0:w25q16@17
```

**Headless.** `-i2c-tcp` and `-spi-tcp` expose the controller to an external
program acting as the device. The wire format is Bus Pirate tokens:

```text
I2C: [0xA0 → ACK, 0x00 → ACK, [0xA1 r:1 → 0x12, r:1 → 0x34, ] 
SPI: [0x9F → 0xEF, 0x9F → 0x40, 0x9F → 0x18, ]
```

```sh
# listen: a script connects
rp2350sim -fw build/busmaster.elf -seconds 5 \
  -i2c-tcp 0:0x50@127.0.0.1:0 -spi-tcp 0:17@127.0.0.1:0

# connect: the emulator dials a device server
rp2350sim -fw build/busmaster.elf -seconds 5 \
  -i2c-tcp 0:0x50=127.0.0.1:9000 -spi-tcp 0:17=127.0.0.1:9001
```

The address byte is `addr << 1`. `-bus-timeout` (1 s) bounds a request;
`-bus-wait` (2 s) waits once for the first client, then a missing client
NAKs/returns `0xff`. `tools/busfake` is a ready-made EEPROM/JEDEC device.

The demo `firmware/presets` probes the original four models and, with the
device lab presets, its six models; `pcf85063` is exercised by the LCD-4
boards and `firmware/touchlcd4`. `task run:presets` and `task run:devicelab`
print each result. **UI.** The **Bus** tab lists built-in presets and TCP bridges. A board with
`i2c_presets`/`spi_presets` (for example `pico2-presets`) shows the attached
models and needs no terminal. For a bridge, select it, press **Connect
terminal**, queue `ACK`/`NAK`/hex tokens, then run the firmware. Each bridge
keeps its own terminal. The UI timeout is 500 ms, so `task ui:bus` starts
paused: connect both terminals, queue the answers, then press **Run**.
**Reset firmware** restarts the current image after queueing.

![Bus Pirate tab](images/bus.png)

Reference boards: `pico2-bus`; firmware `busmaster` and `busdevice`. Tasks:
`task ui:bus`, `task ui:bus:png`.

## Scripted I2C, SPI and UART devices

A device model can be a `.lua` script or a compiled `.wasm` file. The Lua
interpreter is bundled as WebAssembly and both formats run under wazero, so the
same board works on the desktop, in the runner and in the browser. The full
model, ABI, examples and limits are in [plugins.md](plugins.md).

```sh
rp2350sim -fw build/presets.elf -seconds 1   -i2c-plugin 0:0x76=plugins/examples/bme280.lua   -spi-plugin 0:17=plugins/examples/w25q16.lua   -uart-plugin 1=plugins/examples/uart-modem.lua
```

In a board:

```yaml
i2c_plugins:
  - { bus: 0, addr: 0x76, file: plugins/examples/bme280.lua }
spi_plugins:
  - { bus: 0, cs: 17, file: plugins/examples/w25q16.lua }
serial_plugins:
  - { uart: 1, file: plugins/examples/uart-modem.lua }
```

The **Bus** tab lists loaded plugin instances and their `print`/`host_log`
output, so a script's debug lines are visible without a separate console. The
CLI writes the same lines as `plugin` log records. `pico2-plugins` is a
ready-made board; `task ui:plugins` opens it.

## 1-Wire and DS18B20

A DS18B20 can be attached to any GPIO with a bit-banged or PIO 1-Wire master.
The model implements reset/presence, Skip/Read/Match/Search ROM, Convert T and
Read Scratchpad with the Dallas CRC8; timing runs on the virtual clock. One
device per wire is attached; the search/Match path is covered by
`TestDS18B20SearchAndMatch`, while multiple sensors on one bus remain a
follow-up.

```sh
rp2350sim -fw build/onewire.elf -seconds 2 -onewire 6:22.5
```

```yaml
onewire:
  - { pin: 6, type: ds18b20, temperature: 22.5 }
```

`type` defaults to `ds18b20`; `temperature` is in Celsius. The reference
firmware is `firmware/onewire`, and `task run:onewire` runs it with a 22.5 °C
sensor on GP6. The stock `pico-examples` `pio/onewire` ROM-search example is
also exercised in the smoke suite (GP15, ROM search and Match ROM). The board
`pico2-onewire` is the UI equivalent.

## DHT11/DHT22 and HC-SR04

Both use the same timed-wire layer as 1-Wire. The DHT model answers the 1 ms
start pulse with the 40-bit frame; the HC-SR04 drives echo high for
`distance_cm * 58 us`.

```sh
rp2350sim -fw build/dht.elf -seconds 2 -dht 6:dht22:45:23
rp2350sim -fw build/ultrasonic.elf -seconds 2 -ultrasonic 6:7:100
```

```yaml
dht:
  - { pin: 6, kind: dht22, humidity: 45, temperature: 23 }
ultrasonic:
  - { trig: 6, echo: 7, distance_cm: 100 }
```

Reference firmware: `firmware/dht`, `firmware/ultrasonic`; boards
`pico2-dht` and `pico2-ultrasonic`; tasks `run:dht` and `run:ultrasonic`.

## GPS and NMEA 0183

The GPS model emits GGA and RMC sentences on a hardware UART receive FIFO,
with valid NMEA checksums. Position, altitude, speed, course, satellites and
fix state are configurable; the time advances deterministically.

```sh
rp2350sim -fw build/gps.elf -seconds 2 -gps 1
```

```yaml
gps:
  uart: 1
  lat: 45.5017
  lon: -73.5673
  altitude: 82
  speed_mps: 3.2
  course: 270
  satellites: 9
  rate_ms: 1000
```

Reference firmware: `firmware/gps`; board `pico2-gps`; tasks `run:gps`,
`ui:gps` and `ui:gps:png`. The GPS tab reads the model directly, the logic
analyzer decodes the same UART stream, and `ParseNMEA` in `internal/devices`
validates checksums. The stock `pico-examples` `uart/gps_uart` GPRMC parser is
also run against the model in the smoke suite; it blocks in `uart_getc`
between sentences, so that run passes `-hang-cycles 0`.

## CAN / MCP2515

An MCP2515 SPI controller is attached to a small in-process CAN bus with one
responding peer. The controller model implements reset, register read/write,
TX/RX buffers, RTS, status and bit-modify, and an optional active-low INT pin.

```sh
rp2350sim -fw build/can.elf -seconds 2 -can 17:20:0x123
```

```yaml
can:
  bus: 0
  cs: 17
  int: 20
  peer_id: 0x123
  reply_id: 0x124
```

The peer answers a request frame by incrementing each data byte. This is
classic CAN 2.0B; CAN FD needs an MCP2518FD-class controller and is a separate
model. Reference firmware: `firmware/can`; board `pico2-can`; tasks `run:can`,
`ui:can` and `ui:can:png`. The CAN tab shows the controller registers and the
bus frames. `-can-bus 1` attaches the controller to SPI1; an ID above `0x7FF`
selects a 29-bit peer and reply frame. The controller accepts every RX filter;
the RXF/RXM registers and BUKT rollover are not modelled.

## nRF24L01+ radio

An nRF24L01+ transceiver is attached on SPI with separate CE and IRQ pins. The
model implements the register file, SPI command set, TX/RX FIFOs, automatic
retransmission, dynamic payloads, ACK payloads and the IRQ pin. The radio air is
a scripted peer: `nrf24` automation steps inject packets and control whether the
peer acknowledges transmissions.

```sh
rp2350sim -fw build/nrf24.elf -seconds 2 -nrf24 17:20:21
```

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

Reference firmware: `firmware/nrf24` (using `drivers/nrf24l01`), board
`pico2-nrf24`; tasks `run:nrf24`, `ui:nrf24` and `ui:nrf24:png`. The nRF24 tab
shows the register snapshot, FIFO levels, counters and the recent radio log.
`-nrf24-bus 1` attaches the chip to SPI1. The PA/LNA gain and RF propagation are
not modelled; a packet sent while the receiver is not in RX mode is lost, as on
real hardware.

## ITM and DWT trace

Cortex-M33 ITM stimulus writes and the DWT cycle/PC registers are modelled.
`-itm` prints stimulus bytes to stdout; DWT `CYCCNT` follows the virtual clock
and `PCSR` returns the current PC.

```sh
rp2350sim -fw firmware/c/build/itmdemo.elf -seconds 1 -quiet -itm
```

The C fixture `firmware/c/itmdemo` writes a string to ITM stimulus port 0
without UART or USB stdio. The TinyGo fixture `firmware/itm` does the same with
`runtime/volatile` byte stores:

```sh
rp2350sim -fw build/itm.elf -seconds 1 -quiet -itm
task run:itm
```

The chip exposes the same events through `Chip.OnTrace`; the UI Trace tab
groups them into lines (`task ui:trace`, `ui:trace:png`). SWO pin decoding is
a separate follow-up.

## LCD sensor lab

`pico2-lcd-lab` combines every timed device on one RP2350-Touch-LCD-2:
DS18B20 on GP2, DHT22 on GP3, HC-SR04 trigger/echo on GP5/GP6, GPS on UART1
GP8/GP9 and an MCP2515 on SPI0 CS GP13. The ST7789 stays on SPI0 CS GP17, so
the CAN controller shares the bus with the panel. The board also attaches the
CST816D touch controller on I2C0 (0x15, INT GP29, shared RST GP20) with the
standard targets, so `ui:lab` exposes the LCD automation controls.

`firmware/lab` paints the readings on the LCD and mirrors them on UART0. It
also writes ITM stimulus lines, so the same run feeds the Trace tab. Each
device is optional: a missing sensor leaves its row at `n/a`.

```sh
rp2350sim -fw build/lab.elf -seconds 4 \
  -onewire 2:22.5 -dht 3:dht22:45:23 -ultrasonic 5:6:100 \
  -gps 1 -can 13:14:0x123 -itm
```

```yaml
onewire:
  - { pin: 2, type: ds18b20, temperature: 22.5 }
dht:
  - { pin: 3, kind: dht22, humidity: 45, temperature: 23 }
ultrasonic:
  - { trig: 5, echo: 6, distance_cm: 100 }
gps: { uart: 1 }
can: { bus: 0, cs: 13, int: 14 }
```

Reference firmware: `firmware/lab`; board `pico2-lcd-lab`; tasks `run:lab`,
`ui:lab` and `ui:lab:png`.

## Board-to-flag map

| UI board | Headless flags | Task |
|---|---|---|
| `pico2` | none | `task ui:blinky` |
| `pico2-inputs` | `-board pico2-inputs` (controls; no device flag) | `task ui:inputs`, `task c:inputs` |
| `pico2-lcd` | `-lcd` | `task ui:lcd` |
| `pico2-ws2812` | `-ws2812 0` | `task ui:ws2812` |
| `pico2-psram` | `-psram 8 -psram-cs 8 -psram-latency 6` | `task ui:psram` |
| `geek` | `-lcd -sd -sd-dir build/sdcard-host` | `task ui:lcd`, `task run:sdcard` |
| `touch-lcd2` | `-touch-lcd2 -touch x,y` | `task ui:touchlcd` |
| `touch-lcd2-plugins` | `-touch-lcd2 -i2c-plugin ... -uart-plugin ...` (or `-board touch-lcd2-plugins`) | `task ui:pluginlcd` |
| `lcd4` / `touch-lcd4` | `-board lcd4` / `-board touch-lcd4 -touch x,y` | `task run:touchlcd4`, `task ui:touchlcd4` |
| `pico2-dvi` | `-dvi-png PATH` | `task ui:dvi`, `task ui:dvi:png` |
| `pico2b` | `-rp2350b` | — (48-GPIO package) |
| `pico2-adc` | `-board pico2-adc` (generated analog sources are board-defined) | `task ui:adc`, `task ui:adc:png` |
| `pico2-w5500` | `-eth` | `task ui:w5500` |
| `poe-eth` | `-w6300` | `task ui:w6300` |
| `rp2350-eth` | `-ch9120` | `task ui:ch9120` |
| `pico2w` | `-ch9120` (Wi-Fi transport) | `task ui:wifi` |
| `pico2w-cyw` | `-cyw43439` | `task run:pico2w`, `task run:pico2wnet` |
| `plusw` | `-rp2350b -cyw43439 -cyw43439-pins plusw` | `task run:plusw` |
| `pico2w-lcd` | `-board pico2w-lcd` (CYW43439 + 320×240 ST7789; `-cyw43439` alone lacks the panel) | `task ui:wificlock`, `task ui:wificlock:png` |
| `pico2-w-ble` | `-ble` | `task run:ble`, `task ui:ble` |
| `pico2-serial` | `-serial-tcp 1:127.0.0.1:0` | `task ui:serial` |
| `pico2-bus` | `-i2c-tcp`, `-spi-tcp` | `task ui:bus` |
| `pico2-presets` | `-i2c-preset`, `-spi-preset` | — (built-in models) |
| `pico2-devicelab` | `-i2c-preset`, `-spi-preset` with options | `task run:devicelab`, `task ui:devicelab` |
| `pico2-plugins` | `-i2c-plugin`, `-spi-plugin`, `-uart-plugin` | `task ui:plugins`, `task wasm:plugins` |
| `pico2-onewire` | `-onewire 6` | `task run:onewire` |
| `pico2-dht` | `-dht 6` | `task run:dht` |
| `pico2-ultrasonic` | `-ultrasonic 6:7` | `task run:ultrasonic` |
| `pico2-gps` | `-gps 1` | `task run:gps` |
| `pico2-can` | `-can 17:20` | `task run:can` |
| `pico2-nrf24` | `-nrf24 17:20:21` | `task run:nrf24`, `task ui:nrf24` |
| `pico2-lcd-lab` | all timed devices | `task ui:lab`, `task run:lab` |
| `pico2-analog` | `-board pico2-analog` (analog source; `-logic-*` for captures) | `task ui:scope`, `task ui:logic` |
| `pico2-audio` | `-audio-pwm 0 -audio-out PATH` | `task run:audio`, `task ui:audio` |
| `pico2-pcm5102a` | `-audio-i2s 3,4,2,format=left,bits=auto -audio-rate 0 -audio-out PATH` | `task run:pcm5102a`, `task ui:pcm5102a` |
| `pico2-midi` | `-usb-midi -midi-monitor` | `task run:midi`, `task ui:midi` |
| `pico2-midi-uart` | `-midi-uart 1 -midi-monitor` | `task run:midi:uart`, `task ui:midi:uart` |

See [ui.md](ui.md) for the UI controls and [boards.md](boards.md) for wiring.
