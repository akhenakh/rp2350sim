# Supported boards and peripherals

The emulated CPU is the ARM Cortex-M33 (`thumbv8m.main`), matching both
`tinygo build -target=pico2` and Pico SDK C `PICO_BOARD=pico2` output. Board
wiring below matches the headless flags and the UI board definitions.

[peripherals.md](peripherals.md) maps each board to its headless flags, UI tab
and reference firmware. In short:

| UI board | Headless flag |
|---|---|
| `pico2` | none |
| `pico2-inputs` | none (CLI uses board controls via `-boards`/`-board`) |
| `pico2-lcd` | `-lcd` |
| `pico2-onewire` | `-onewire 6` |
| `pico2-dht` | `-dht 6` |
| `pico2-ultrasonic` | `-ultrasonic 6:7` |
| `pico2-gps` | `-gps 1` |
| `pico2-can` | `-can 17:20` |
| `pico2-lcd-lab` | `-onewire 2 -dht 3 -ultrasonic 5:6 -gps 1 -can 13:14` |
| `pico2-dvi` | `-dvi-png PATH` |
| `pico2b` | `-rp2350b` |
| `pico2-adc` | `-board pico2-adc` (generated analog sources are board-defined) |
| `pico2-audio` | `-audio-pwm 0 -audio-out PATH` |
| `pico2-pcm5102a` | `-audio-i2s 3,4,2,format=left -audio-out PATH` |
| `pico2-midi` | `-usb-midi -midi-monitor` |
| `pico2-midi-uart` | `-midi-uart 1 -midi-monitor` |
| `pico2-ws2812` | `-ws2812 0` |
| `pico2-nrf24` | `-nrf24 17:20:21` |
| `geek` | `-lcd -sd` (or `-sd-dir`) |
| `touch-lcd2` | `-touch-lcd2` (plus `-touch`, `-sensors`, `-lcd-png`) |
| `touch-lcd2-plugins` | `-touch-lcd2` plus `-i2c-plugin` / `-uart-plugin` |
| `lcd4` | `-board lcd4` (plus `-lcd-png`) |
| `touch-lcd4` | `-board touch-lcd4` (plus `-touch`, `-lcd-png`) |
| `pico2-w5500` | `-eth` |
| `poe-eth` | `-w6300` |
| `pico2-w-ble` | `-ble` (virtual CYW43 BLE controller) |
| `rp2350-eth` | `-ch9120` |
| `pico2w` | `-ch9120` (legacy virtual Wi-Fi transport) |
| `pico2w-cyw` | `-cyw43439` (on-board CYW43439 gSPI radio) |
| `plusw` | `-rp2350b -cyw43439 -cyw43439-pins plusw` (Waveshare RP2350B-Plus-W) |
| `pico2w-lcd` | `-board pico2w-lcd` (CYW43439 + 320×240 ST7789; `-cyw43439` alone has no panel) |
| `pico2-serial` | `-serial-tcp 1:127.0.0.1:0` |
| `pico2-bus` | `-i2c-tcp`, `-spi-tcp` |
| `pico2-presets` | `-i2c-preset`, `-spi-preset` |
| `pico2-devicelab` | `-i2c-preset`, `-spi-preset` with options (see [peripherals.md](peripherals.md)) |
| `pico2-plugins` | `-i2c-plugin`, `-spi-plugin`, `-uart-plugin` |
| `pico2-analog` | `-board pico2-analog` (generated sine plus logic pins) |
| `pico2-psram` | `-psram 8 -psram-cs 8 -psram-latency 6` |

## Raspberry Pi Pico 2 (RP2350A)

No device flags are needed. The core brings up the RP2350 peripherals the
TinyGo and Pico SDK runtimes use: GPIO/IO_BANK0/PADS, SIO (FIFOs, doorbells,
spinlocks and both interpolators), NVIC/SCB, timers,
clocks/PLL/XOSC, watchdog, UART0/1, SPI0/1, I2C0/1, PWM, ADC, DMA, USB device
(CDC, MIDI, HID, Mass Storage, CDC-NCM/ECM), TRNG/SHA-256, POWMAN/AON, HSTX and
PIO0/1/2. TinyGo `-scheduler=cores` and Pico SDK
`multicore_launch_core1` both boot core 1. Sub-word peripheral register writes
replicate across the 32-bit register as on silicon (with `+0x4000` zero-fill
qualifiers); SIO/SCS priority bytes and USB DPRAM/boot RAM keep their
lane-oriented memory writes.

## Waveshare RP2350-GEEK

- ST7789VW 240×135 on SPI1: CS GP9, DC GP8, RST GP12, backlight GP25.
- microSD on SPI0: SCK GP18, MOSI GP19, MISO GP20, CS GP23. The card is backed
  by the real host directory `sdcards/geek` by default: files are packed into
  a FAT16 image at startup (or FAT32 with `-sd-format fat32` / `format: fat32`)
  and firmware writes are mirrored back. `-sd-dir` changes the directory;
  `-sd-image` uses a raw image instead. Use `-sd` (runner) or the `geek` UI
  board.
- The 3-pin SWD/UART and 4-pin I2C headers are pass-through connectors to the
  target board, not on-board devices.
- Use `-lcd` (runner) or the `geek` UI board; `-lcd-png out.png` exports the
  framebuffer.
- Reference firmware: `firmware/lcd`, a font splash using
  `tinygo.org/x/tinyfont` and `freesans`. The accent line and subtitle cycle
  through the palette; the static splash is painted once and only those regions
  are repainted, so the demo exercises text rendering and partial updates
  without wasting SPI bandwidth on an unchanged background.

## Waveshare RP2350-Touch-LCD-2

- ST7789T3 240×320 IPS on SPI0: SCK GP18, MOSI GP19, CS GP17, DC GP16,
  RST GP20 (shared with touch), backlight GP15.
- CST816D touch on I2C0 at `0x15`: SDA GP12, SCL GP13, INT GP29, RST GP20.
  Reports finger count and raw X/Y at `0x02..0x06`; chip ID `0xA7` = `0xB6`.
- QMI8658 6-axis IMU on I2C0 at `0x6B`: INT1 GP14. Accelerometer defaults to
  ±8 g (4096 LSB/g) with +1 g on Z; the range follows CTRL2. Data-ready INT1
  is a level that clears when the output or status register is read.
- Battery monitor: GP28/ADC2 through a ÷3 divider (3.9 V battery ≈ 1.3 V).
- microSD on SPI1: SCK GP26, MOSI GP27, MISO GP24, CS GP25. Backed by
  `sdcards/touch-lcd2` by default (a real host directory, see below);
  `-sd-dir` or `-sd-image` override it.
- The camera connector (DVP on GP0-GP11, SCCB on I2C1 GP22/GP23) is a
  connector for an optional OV2640/OV5640 module and is not emulated.
- Use `-touch-lcd2` (runner) or the `touch-lcd2` UI board. `-lcd-png` exports
  the 320×240 rotated frame; `-touch x,y` injects a tap (native panel
  coordinates), and `-touch-at`/`-touch-hold` place it in virtual time.
- Reference firmware: `firmware/touchlcd`, which initialises the panel, touch,
  IMU, backlight and ADC, prints deterministic values and draws touch points.

## Waveshare RP2350-LCD-4 / RP2350-Touch-LCD-4

- RP2350B (QFN-80), 16 MB flash. The two boards are the same hardware; the
  non-touch `lcd4` (SKU 32701) omits the touch panel/controller.
- ST7701S 480×480 IPS panel in RGB mode, not SPI: a 16-bit parallel bus
  (DE GP20, VSYNC GP21, HSYNC GP22, PCLK GP23, data GP24-39 carrying
  RGB565, B1 first) driven by two PIO blocks, plus a bit-banged 9-bit init
  link (CS GP18, SCK GP2, SDA GP3, RST GP19). The init link shares
  GP2/GP3 with the CAN controller's SPI0. Backlight GP40 is PWM into the
  LED driver's FB pin: a low duty is full brightness
  (`backlight_inverted: true`).
- GT911 touch (touch version only) on I2C1 at `0x5D`: SDA GP6, SCL GP7,
  INT GP17 (active low), RST GP16. Five-point reports are modelled as the
  single point the automation host injects.
- QMI8658 IMU on I2C1 at `0x6B` (SA0 grounded): INT1 GP41. INT2 shares
  GP42 with the charger CHRG status through a 0Ω jumper and is not wired
  in the board definition.
- PCF85063 RTC on I2C1 at `0x51` (INT GP0), attached as the `pcf85063`
  bus preset.
- XL2515 CAN controller (MCP2515 register clone) on SPI0: SCK GP2,
  MOSI GP3, MISO GP4, CS GP5, INT GP44, behind a SIT65HVD230 transceiver.
- RS485 (SP3485, hardware auto-direction) on UART1: TX GP8, RX GP9.
- Buzzer on GP1 (PWM audio tab). BOOTSEL is the usual QSPI_CS button.
- The microSD slot is wired for 1-bit SDIO over PIO (CMD GP11, DAT0 GP12,
  CLK GP10), not SPI, so the SPI SD card model does not apply and no `sd:`
  block is attached. The Waveshare BSP's battery helper reads GP41 as an
  ADC, but the schematic wires GP41 to IMU_INT1 and fits no divider; there
  is no battery-voltage input on this board (CHRG GP42 / DONE GP43 are
  digital charger-status inputs).
- Use `-board lcd4` / `-board touch-lcd4` (runner) or the UI boards.
  `-lcd-png` exports the 480×480 frame; `-touch x,y` injects a tap.
  Reference firmware: `firmware/c/lcd4` (Pico SDK C: ST7701 init and
  PIO/DMA panel streaming, GT911 touch marker; this is what
  `task ui:touchlcd4` runs) and `firmware/touchlcd4` (TinyGo: GT911,
  QMI8658C, PCF85063 and the CAN controller; the ST7701 panel has no
  TinyGo driver yet). The Waveshare Pico SDK demos (`lcd_image`,
  `lcd_touch`, LVGL) also run against the emulated panel, touch, RTC
  and CAN.

## PSRAM

QMI chip select 1 can carry a QSPI PSRAM device at `0x11000000`. The
`pico2-psram` UI board attaches an 8 MiB part on GP8 with a 6-cycle access
stall; the headless equivalent is:

```sh
rp2350sim -fw firmware/c/build/psram.elf -seconds 2 \
  -psram 8 -psram-cs 8 -psram-latency 6
```

The RP2350A QMI CS1 pin must be GP0, GP8 or GP19 (the RP2350B adds GP47).
`-psram` writes the `FLASH_DEVINFO` boot-RAM field the SDK reads, sets up the
QMI window and answers the APS6404 JEDEC ID. Window 1 is read-only until
firmware enables `XIP_CTRL.WRITABLE_M1`; the cached (`0x11000000`) and uncached
(`0x15000000`) views honour QMI `ATRANS4..7` pane translation, `0x1d000000`
bypasses translation, and `0x19000000` is the cache-maintenance window (writes
are operations, reads are not data). `latency` is the extra virtual time per
access; raise it to model a slower part, or use 0 for SRAM-like timing. The C
example `firmware/c/psram` verifies the size and a 1 MiB pattern.


## microSD backing

A card can be backed by a host directory (`sd.dir` in `boards.yaml`, or
`-sd-dir PATH`). The directory is packed into a 16 MiB FAT16 image by default,
or a 64 MiB FAT32 image with `format: fat32` in the board or `-sd-format fat32`
on the runner, and the image is mirrored back after firmware writes settle
(about 50 ms of virtual time). Drop files into the directory before starting, or read files
the firmware creates while it runs; files deleted on the card are removed
from the directory too. Host files that were not part of the card are never
deleted, and symlinks are skipped. Startup rejects host trees whose regular
files total more than 16 MiB. Synchronization stays inside the backing
directory even if a parent directory is replaced by a symlink. Host edits made
while the emulator is running are picked up on the next start, not live.

The UI uses `sdcards/<board>` relative to its working directory by default.
`-sd-image PATH` uses a raw FAT16/FAT32 image instead for that run (detected by
reading its boot sector); `image` and `dir` are mutually exclusive. Directory
backing in FAT32 mode uses the FAT32 builder and write-back parser, while the
default FAT16 mode uses the FAT16 one.

## Network endpoints

Ethernet and Wi-Fi sockets are backed by host sockets. A server firmware's
listener binds the host's wildcard address on the guest's source port, so it is
reachable at `127.0.0.1:<port>` (or a LAN address); the configured guest IP
(`10.0.2.15` in the examples) is an emulated identity, not a host route. The
runner logs `host=` and `guest=` addresses whenever the state changes, and the
Ethernet/Wi-Fi tab shows the same per socket with the host address to connect
to.

## Waveshare RP2350-POE-ETH (W6300)

- W6300 on SPI0: SCK GP18, MOSI GP19, MISO GP16, CS GP17.
- Use `-w6300` for the fitted controller.
- The in-tree TinyGo netdev driver is `drivers/w6300`; the chip model is
  `internal/devices/w6300.go`.
- Reference firmware: `firmware/w6300` (TCP client/server, UDP client/server).
  UDP sockets bind the guest `Sn_PORT`; each queued datagram is stored with the
  WIZnet 8-byte peer header (peer IPv4/port, payload length). `Recv` returns one
  datagram per call and advances the read pointer by the header plus that
  datagram's length, truncating a datagram larger than the caller's buffer. TCP
  advances only by the bytes copied, so a short read leaves the rest of the
  stream queued for the next call.
- TinyGo's `net.DialUDP` loses the destination address on its second netdev
  call in this build; UDP firmware should use the driver's
  `Socket`/`Bind`/`Connect`/`Send` directly (TCP through `net` is fine).

## W5500 (breadboard)

- W5500 on SPI0: SCK GP18, MOSI GP19, MISO GP16, CS GP17.
- Use `-eth` (runner) or the `pico2-w5500` UI board.
- The stock `tinygo.org/x/drivers/w5500` netdev driver runs unmodified; the
  chip model is `internal/devices/w5500.go`.
- Reference firmware: `firmware/w5500` (TCP client/server, UDP client/server).
  UDP clients bind the guest source port and received datagrams carry the
  WIZnet 8-byte peer header, as on hardware. The stock TinyGo driver's `Recv`
  does not skip that header; use the socket API directly for UDP receives.
  The stock driver rejects the 16-byte IPv4-mapped address that `net.IPv4`
  returns, so the client passes a 4-byte `net.IP{127,0,0,1}`. TinyGo's
  `net.Dial("tcp", "host:port")` also needs `LookupPort`, which is absent in
  this build; construct a `net.DialTCP` address with an explicit port.

## Waveshare RP2350-ETH (CH9120, non-PoE)

- CH9120 UART-to-Ethernet module:
  - CH9120 RXD ← RP GP21 (UART1 TX)
  - CH9120 TXD → RP GP20 (UART1 RX)
  - TCPCS → GP17 (low = TCP connected)
  - CFG0 ← GP18 (low = serial configuration mode)
  - RSTI ← GP19 (active low)
- Use `-ch9120` or the `rp2350-eth` UI board.
- The module speaks a serial command set (`0x57 0xab …`, `0xaa` replies); the
  TinyGo driver is `drivers/ch9120`, and `firmware/ch9120` configures a TCP
  client against the host echo server.
- The emulator's module proxies TCP/UDP client/server sockets to the host
  network stack; TCPCS and the status line are visible in the UI.

## Raspberry Pi Pico 2 W (CYW43439 gSPI)

The on-board Infineon CYW43439 is modelled at its host pins: GP23 `WL_REG_ON`,
GP24 `WL_D` (bidirectional, also `HOST_WAKE`), GP25 `WL_CS` and GP29 `WL_CLK`.
`internal/devices/cyw43439` speaks the gSPI command/status protocol, so the
stock `github.com/soypat/cyw43439` driver (PIO `spi3w` + DMA) runs unmodified.

What works:

- Reset through `WL_REG_ON`, the bus test registers, backplane windowing and
  chip identity.
- Firmware and CLM/NVRAM download into the emulated SOCRAM, the core
  reset/clock sequence and the ALP/HT clock handshake.
- SDPCM/CDC control requests: the WLC init sequence (`cur_etheraddr`, CLM
  chunks, `bus:txglom`, power management, …) and `gpioout`, which drives the
  on-board `WL_GPIO0` LED.
- Join and async events: `bsscfg:ssid`/`WLC_SET_SSID` schedules the
  SET_SSID/AUTH/JOIN/PSK_SUP event sequence, so the driver's `Join` completes
  and `IsLinkUp` reports true. The virtual AP accepts any SSID unless the board
  config names one (`ssid`, `password`).
- The data path is a real L2 interface behind the gSPI transport. The guest
  gets `10.0.2.15/24` over DHCP; gateway `10.0.2.2` maps to the host loopback
  and DNS `10.0.2.3` answers from the board `hosts` map or the host resolver.
  ARP, ICMP, TCP and UDP are NATed through a gVisor netstack; NTP is answered
  locally unless `-cyw43439-ntp-passthrough` sends it through the NAT. The DNS
  responder returns every A/AAAA record and a `hosts` entry may list several;
  `-cyw43439-host NAME=IP` (repeatable) adds entries, `-cyw43439-dns` sets the
  DHCP option 6 list and `-cyw43439-dns-fault` injects per-server failures.
- The Wi-Fi tab shows the guest IP/mask/gateway, the live and recently closed
  TCP/UDP NAT flows with guest and peer addresses, and a frame counter with
  **Save pcapng**. `-cyw43439-pcap PATH` writes the same Ethernet capture
  live (Wireshark reads the direction from the EPB flags). DHCP, DNS, join and
  socket events are also written to the panel log.
- Bluetooth uses the chip's shared-memory ring over the same gSPI backplane:
  the host downloads the BT firmware, exchanges HCI through the host2bt and
  bt2host rings, and the virtual controller handles commands, events and ACL.
  `firmware/pico2wble` initializes Bluetooth and exchanges an HCI Reset;
  `task run:pico2wble` runs it. `-cyw43439-ble-log PATH` writes HCI H4 pcapng.
- `firmware/pico2w` runs the bring-up, joins `rp2350sim` and toggles the LED;
  `firmware/pico2wnet` uses the lneto stack to get DHCP, resolve `app.lan` and
  echo through a host TCP server. `task run:pico2w` / `task run:pico2wnet`
  execute them, and the `pico2w-cyw` UI board shows the radio, link, NAT and
  BLE state in the Wi-Fi tab. `firmware/wificlock` adds the `pico2w-lcd` board:
  after DHCP it resolves `pool.ntp.org`, sets the clock from the NTP reply and
  draws the UTC time on a 320x240 ST7789 panel (`task ui:wificlock`).

The legacy `pico2w` board still uses the CH9120 serial netdev for TinyGo `net`
socket offload. The stock Pico SDK BTstack firmware is still served by the
separate `-ble` symbol-hook controller; the C SDK's own PIO/DMA gSPI driver is
not supported, while the TinyGo `soypat/cyw43439` driver uses the real bus.

CLI: `-cyw43439` with
`-cyw43439-{reg-on,data,cs,clk,pins,mac,ssid,password,host,dns,dns-rotate,
dns-fault,no-hairpin,ntp-passthrough,no-net,pcap}` and
`-cyw43439-{no-ble,ble-addr,ble-seed,ble-log}` controlling the radio, data
path and Bluetooth. `-cyw43439-pins pico2w|plusw` replaces the four pin flags.

### Waveshare RP2350B-Plus-W

The Plus-W moves the same radio to an RP2350B QFN-80 (48 GPIOs, 16 MB flash):
GPIO36 `WL_REG_ON`, GPIO37 `WL_D`, GPIO38 `WL_CS`, GPIO39 `WL_CLK`. Use the
`plusw` UI board, or the headless preset:

```sh
rp2350sim -rp2350b -cyw43439 -cyw43439-pins plusw -fw firmware.elf
```

Everything above applies unchanged. The radio itself is the same chip; only
the pins differ, so a Pico 2 W build driven against a Plus-W board fails with
`failed to init bus` / `spi test failed` — the same failure the real board
shows with the wrong firmware. The smoke suite keeps that negative case.

The guest may drive the radio from PIO with `GPIOBASE=16` (the upstream driver
uses PIO window-relative pin indices and then remaps the pads); `firmware/plusw`
covers that path with `-target=pico-plus2`.

## Device lab (MCP23017, PCA9685, SHT4x, AT24C, DS3231, MCP3008, W25Q16)

The `pico2-devicelab` board attaches seven built-in I2C/SPI models, driven by
the stock `tinygo.org/x/drivers` packages:

| Device | Bus | Address | What it exercises |
|---|---|---|---|
| MCP23017 | I2C0 | 0x20 (INT GP21) | 16-bit ports, pull-ups, interrupt-on-change, INT pin |
| PCA9685 | I2C0 | 0x40 | MODE1/2, prescaler, 16 PWM channels, RESTART |
| SHT4x | I2C0 | 0x44 | command-only measurements, CRC-8, measurement window |
| AT24C32 | I2C0 | 0x50 | two-byte addressing, page wrap, write-cycle address NACK |
| DS3231 | I2C1 | 0x68 (SQW GP22) | BCD time on virtual time, alarms, INT/SQW |
| MCP3008 | SPI0 CS 20 | — | start/SGL/DIFF framing, 10-bit results |
| W25Q16 | SPI0 CS 17 | — | 2 MiB JEDEC SPI NOR flash (EF 40 15) |

The PCF85063 RTC preset is used on the LCD-4 boards (see above).
`firmware/presets` probes the device-lab models and prints
`at24c: devicelab-at24c`,
`mcp23017: intf 01`, `pca9685: on 307 off 0`, `sht4x: 24.5 C 45.0 %`,
`mcp3008: ch0 4992` and a DS3231 alarm. `task run:devicelab` runs the headless
demo; `task ui:devicelab` opens the Bus tab, which shows each model's live
state and toggles MCP23017 inputs.

The models follow the datasheets where it matters for firmware: AT24Cxx page
writes wrap inside the page and NACK their address during the self-timed write
cycle; MCP23017 implements BANK/SEQOP, IPOL, DEFVAL/INTCON, INTF/INTCAP and
the open-drain INT pin; DS3231 keeps time from the virtual clock, with alarm
mask bits, OSF and the square-wave/INT selection; PCA9685 blocks PRE_SCALE
writes while awake and enforces the minimum value; MCP3008 accepts leading
zeros before the start bit and repeats the result LSB-first after the frame;
SHT4x NACKs reads while measuring and encodes both words with CRC-8.

## Breadboard W5500

- W5500 on SPI0 CS GP17; use `-eth` or the `pico2-w5500` UI board.
- The stock `tinygo.org/x/drivers/w5500` netdev driver works unchanged.

## WS2812B

- Single-wire GRB, 24 bits per LED, 1.25 µs bits, T0H ~0.4 µs / T1H ~0.8 µs,
  >50 µs reset. TinyGo drives it through PIO.
- Use `-ws2812 GPIO` or the `pico2-ws2812` UI board; the last frame is decoded
  into colours. Reference firmware: `firmware/ws2812`.

## RP2350B (QFN-80)

- `-rp2350b`, or `package: qfn80` in `boards.yaml`, selects the QFN-80 variant:
  `SYSINFO.PACKAGE_SEL` reads 0 and the Board tab lists 48 GPIOs. The default
  is the RP2350A QFN-60 with 30 GPIOs.
- PIO's block-wide `GPIOBASE` register selects a 0-31 or 16-47 pin window, so
  programs that need GP32-47 use `pio_set_gpio_base(pio, 16)`. The UI boards
  `pico2b` and `plusw` and the `-rp2350b` flag expose the extra pins in the
  scope and GPIO table.

![RP2350B board with 48 GPIOs](images/rp2350b.png)

## HSTX and DVI

The RP2350 HSTX block is modelled at `0x400C0000` (control) and `0x50600000`
(FIFO). The model decodes the command expander's RAW/TMDS command stream into
pixels and renders complete DVI frames; it does not model the serial TMDS
output or bit timing.

- `-dvi-png PATH` writes the last frame headlessly. The **DVI** tab shows it
  live and offers **Save PNG**.
- The `pico2-dvi` UI board enables the tab. The reference firmware is the
  stock `pico-examples` `hstx/dvi_out_hstx_encoder` (640x480 RGB332 on
  GP12-19); `task picoexamples:build` builds it and the smoke suite asserts a
  640x480 frame. `task ui:dvi` opens the board and tab, and `task ui:dvi:png`
  renders it headlessly.
- Frame height is inferred from the active width (640→480, 320→240, 800→600,
  1280→720); HSTX itself carries no vertical timing.
- The command expander expands RAW/RAW_REPEAT and TMDS/TMDS_REPEAT commands,
  including multi-word counts and repeat rotations. Serial TMDS output and bit
  timing remain unmodelled; the DVI tab consumes assembled frames.

![DVI tab with the stock HSTX example](images/dvi.png)

## TRNG, SHA-256 and the AON timer

- TRNG at `0x400F0000`: deterministic splitmix64 EHR words, valid/busy flags
  and interrupt clear. `pico_rand` and the `system/rand` example pass their
  distribution checks.
- SHA-256 at `0x400F8000`: START/BSWAP, WDATA (word/byte/halfword writes,
  including DMA_SIZE_8), SUM0-7. The pico-examples `sha/sha256` vector and
  1 MB NIST test pass with and without DMA. `DREQ_SHA256` is paced.
- POWMAN at `0x40100000`: the AON 1 kHz millisecond timer, set/read time,
  alarm, timer IRQ (45), LPOSC/XOSC source selection, GPIO `PWRUPx` wake and
  the sleep/dormant/Pstate power-sequencer states. `firmware/c/aontimer`
  exercises `pico_aon_timer`; pico-examples `low_power_sleep`, `low_power_dormant`
  and `low_power_pstate` cover the low-power paths (see
  [peripherals.md](peripherals.md)).

## Audio, MIDI and HID

Audio, MIDI and HID are host-side taps on GPIO or USB; no board wiring is needed
beyond the pins the firmware drives.

- **Audio:** `-audio-pwm PIN`, `-audio-i2s bclk,lrclk,data[,bits][,format=...]`
  or `-audio-pdm data,clock[,decimation]`, plus `-audio-out out.wav` and/or
  `-audio-play`. UI boards `pico2-audio` (`audio: {kind: pwm, pin: 0}`) and
  `pico2-pcm5102a` (`audio: {kind: i2s, bclk: 3, lrclk: 4, data: 2,
  format: left}`) plus any `audio:` key in `boards.yaml`. Reference firmware:
  `firmware/audio` (GP0 square wave) and `firmware/pcm5102a` (PCM5102A stereo
  I2S tone).
- **MIDI:** `-usb-midi` for the USB-MIDI class endpoint, `-midi-uart N` for a
  31250-baud UART, `-midi-monitor` and `-midi-udp ADDR` for the bridge. UI
  boards `pico2-midi` (USB-MIDI) and `pico2-midi-uart` (UART1 GP4/GP5).
  Reference firmware: `firmware/midi` (USB note traffic plus UART echo).
- **HID:** `-usb-hid` decodes keyboard, mouse and gamepad reports;
  `-hid-out HEX` sends one host-to-device output report such as keyboard LEDs.
  HID is firmware-driven, so no board YAML key is needed. Reference firmware:
  `firmware/hid` (keyboard + mouse) and `firmware/hidgamepad` (TinyGo joystick).

![Audio tab](images/audio.png)

![MIDI tab](images/midi.png)

## UART over TCP

Any board can expose UART0/UART1 as a TCP server for interactive work. The
headless form is `-serial-tcp 1:127.0.0.1:0` (the assigned port is printed on
stderr); the UI board key is `serial: [{uart: 1}]`.

## Current limitations

- **Clock, bootrom and partition model:** virtual time is fixed at 150 MHz;
  register-derived PLL/VCO timing and reset gating are not simulated. The
  bootrom is a synthetic service subset, not executable ROM code. Real RP2350
  picobin `PARTITION_TABLE`/`IMAGE_DEF` blocks are parsed for A/B selection and
  the partition query services (validated by pico-examples `partition_info`);
  TBYB A/B buy and failing-update rollback are modelled; signed picobin,
  secure boot and OTP anti-rollback are not implemented.
- **CYW43439 & BLE:** `-cyw43439` / `pico2w-cyw` / `plusw` model the gSPI
  radio, virtual AP (DHCP/DNS/NTP/ARP/NAT), and shared-bus BLE HCI for
  TinyGo's `soypat/cyw43439` driver. The Pico SDK C driver's PIO/DMA gSPI
  Wi-Fi transport is not supported; stock Pico W BTstack BLE firmware uses the
  separate `-ble` symbol-hook controller (`pico2-w-ble`), and the legacy
  `pico2w` board uses the CH9120 UART netdev. See [ble.md](ble.md).
- **Core 1:** works with `-scheduler=cores` (SIO launch, WFE/SEV, tasks on both
  cores). The default TinyGo tasks scheduler is single-core. `machine.AssignCore`
  keeps a goroutine pinned to a core across sleeps and channel wakeups (see
  `firmware/assigncore`). The SCS page is
  banked per core: VTOR, NVIC enable/pending/priority state, SysTick and the
  system-exception pending bits are private, and shared peripheral IRQs are
  replicated to both cores. The launch handshake validates the bootrom's
  0/0/1 prefix and resyncs on a truncated sequence, and PSM.FRCE_OFF.PROC1
  hard-resets core 1 for `multicore_reset_core1`.
- **Exceptions and nesting:** preemptive priority nesting, 4 priority bits,
  tail-chaining, PendSV, SysTick (CPU clock and 1 MHz reference), SVC (with
  HardFault escalation when masked), NMI, PRIMASK/FAULTMASK/BASEPRI and the
  enforced MSPLIM/PSPLIM stack limits are supported. Software pends set through
  NVIC_ISPR/STIR survive a peripheral line deassert and are cleared by ICPR or
  exception entry. A Zephyr/FreeRTOS-style
  supervisor kernel (PSP tasks, SVC first-task launch, PendSV switching) runs; see
  `firmware/c/rtosctx` and the [Zephyr guide](zephyr.md). Zephyr v4.5.0
  `rpi_pico2/rp2350a/m33` builds boot, and the context, scheduler, threads,
  FPU-sharing, philosophers, watchdog and mbox tests pass.
- **Floating point exceptions:** extended frames, eager and lazy (ASPEN/LSPEN,
  LSPACT) stacking are modelled, including handlers that save EXC_RETURN before
  their first FP instruction.
- **Memory protection:** the Cortex-M33 MPU is enforced on CPU fetches and data
  accesses (AP/XN, `PRIVDEFENA`, `MMFAR`, MemManage with escalation to
  HardFault); DMA, host devices and the debugger bypass it, as they are not
  core accesses. See [mpu.md](mpu.md).
- **Stack limits:** `MSPLIM`/`PSPLIM` are enforced on every SP write
  (POP/STM/LDM, `VPUSH` and `STRD`/T4/`LDMDB` writebacks) and exception entry;
  a violation sets `UFSR.STKOF` and raises UsageFault (HardFault or lockup at
  priority < 0 unless `CCR.STKOFHFNMIGN` is set). `MSR` stack updates are
  exempt.
- **Not enforced:** CPACR gating and SAU/TrustZone partitioning (the SAU
  registers are stored but no isolation is applied).
  TrustZone/ACCESSCTRL/security isolation and the full interrupt matrix are
  outside the model. Fault escalation beyond masked SVC, MemManage and
  stack-limit UsageFault is not generated.
- **Peripheral interrupts:** NVIC lines are wired for DMA (10-13), both timers
  (0-7), SPI0/1 (31/32), UART0/1 RX and TX (33/34), ADC FIFO (35), I2C0/1
  (36/37), USB (14), PIO (15-20), TRNG (39), POWMAN (45), SIO FIFO (25),
  doorbell (26), PWM wrap (8/9) and IO_BANK0 GPIO events (21).
- **BOOTSEL:** the Board tab's BOOTSEL control (and a YAML `bootsel` input)
  pulls the QSPI chip-select line low. It latches so it can stay held through a
  Reset; the board diagram button is momentary. Firmware reads the line through
  `SIO_GPIO_HI_IN` bit 27 (QSPI_CSN), as the TinyUSB BSP does, and the reset
  sample is recorded (`Chip.BootselAtBoot`). The synthetic bootrom does not
  enter USB picoboot mode (though the UI offers a virtual **BOOTSEL** UF2
  drive tab). On real
  hardware a held BOOTSEL also jams QSPI CS and breaks XIP execution; the
  emulator deliberately keeps flash readable so firmware that polls the pin
  still runs.
- **PIO OUT:** an empty OSR is refilled from the TX FIFO even when autopull is
  disabled, because TinyGo's `SetX`/`SetY` rely on it. Treat this as more
  permissive than hardware when porting hand-written PIO.
- **VFP/DSP:** `VFMA`/`VFMS`/`VFNMA`/`VFNMS` compute intermediate products in
  `float64` rather than single-precision hardware FMA rounding. The parallel
  16-bit and 8-bit add/sub DSP instructions (`SADD`/`SSUB`/`QADD`/`QSUB`/
  `SHADD`/`SHSUB`/`UADD`/`USUB`/`UQADD`/`UQSUB`, `SASX`/`SSAX`) and
  `SSAT`/`USAT` are implemented; `SEL` halts because `APSR.GE` is not tracked.
- **USB host:** the emulated host enumerates the device from its configuration
  descriptor, follows the DPRAM buffer addresses in `EP_CONTROL`, and pumps
  CDC (TinyGo and TinyUSB), USB-MIDI, USB HID (keyboard, mouse, media,
  gamepad), Mass Storage BOT (single/dual LUN SCSI probe) and CDC-NCM/ECM
  Ethernet (NTB framing plus a DHCP/ARP/TCP/HTTP probe); RNDIS, arbitrary USB
  classes and isochronous endpoints are not supported.
- **DMA:** round-robin one-transfer-per-cycle scheduling, live/reload counts,
  pause/abort, chaining, AL1/AL2/AL3 aliases, ring/reverse/BSWAP addressing and
  completion interrupts. DREQ pacing covers PIO TX/RX, SPI, UART, I2C, PWM
  wrap, ADC, HSTX and SHA-256; the DMA pacing timers, CRC sniffer and
  XIP/coresight requests are not modelled.
- **Timers:** the 64-bit read pair is latched and PAUSE/SOURCE/LOCKED/DBGPAUSE
  are honoured. TIMEHW/TIMELW writes set the counter (TIMELW is latched until
  TIMEHW is written).
- **ADC:** paced 96-ADC-clock conversions (300 cycles at `DIV=0`, scaled by
  `DIV`), 8-entry FIFO, `START_ONCE`/`START_MANY`, round-robin `AINSEL`
  (including the temperature channel), `FCS` overrun/underflow flags,
  `DREQ_ADC` (48) and threshold IRQ 35.
- **Package/pins:** SYSINFO reports the selected package: RP2350A QFN-60 by
  default, RP2350B QFN-80 with `-rp2350b` or `package: qfn80`. The GPIO model
  always covers 48 pins and the coprocessor can touch GP32-47; the board and
  scope expose 30 pins for the A and 48 for the B. Treat the pin model as a
  superset; the QMI CS1 constraint (GP0/GP8/GP19) is documented, not enforced.
- **High-speed peripheral buses:** UART/SPI/I2C traffic is tapped at the
  controller-model level for the logic analyzer; the emulated GPIO pins do not
  toggle at bus bit rates. PIO/bit-banged traffic is decoded from pins.
- **PSRAM/QSPI:** the QMI CS1 PSRAM model covers memory-mapped data,
  `ATRANS4..7` and the SDK setup/ID path; it is not a cycle-accurate QSPI bus,
  and PSRAM is only attached when a board or `-psram` asks for it.
- **Network tests** depend on host servers and wall-clock timing; see
  [ci.md](ci.md).
- **CAN FD and RMII/MII Ethernet** are not modelled. The MCP2515 model is
  classic CAN 2.0B; the W5500/W6300/CH9120 SPI/UART MACs cover Ethernet. A PIO RMII
  PHY needs a specific reference firmware and a 50 MHz pin model, so it stays a
  future spike until one is validated.
- **nRF24L01+** is a register/packet model with a scripted air peer; PA/LNA
  gain, RF propagation, channel scanning and on-air collision timing are not
  modelled. A packet injected while the receiver is not listening is lost.
- **SWO** is debugger-side ITM/DWT only; the physical SWO pin bitstream is not
  decoded.

## Firmware examples in this repository

| firmware | demonstrates |
|---|---|
| `firmware/blinky` | GPIO and timing |
| `firmware/lcd` | ST7789 over SPI |
| `firmware/sdcard` | microSD over SPI with the stock TinyGo driver: card identity, FAT16 boot sector and root directory (long names included) |
| `firmware/touchlcd` | Touch-LCD-2: ST7789, CST816D, QMI8658, ADC, microSD |
| `firmware/piotest` | PIO API conformance (FIFOs, autopush/pull, IRQ, side-set) |
| `firmware/ws2812` | WS2812B strip over PIO |
| `firmware/audio` | GPIO square wave for the audio decoder and WAV export |
| `firmware/pcm5102a` | PCM5102A left-justified stereo I2S tone |
| `firmware/midi` | USB-MIDI traffic and UART MIDI echo |
| `firmware/hid` | USB HID keyboard + mouse reports |
| `firmware/hidgamepad` | USB HID gamepad reports |
| `firmware/touchlcd4` | Touch-LCD-4 I2C/SPI devices (`GT911`, `QMI8658`, `PCF85063`, CAN; no TinyGo ST7701 driver) |
| `firmware/cores` | `-scheduler=cores` and core 1 |
| `firmware/assigncore` | `machine.AssignCore` pins goroutines to both cores |
| `firmware/c/ble` | stock Pico W BTstack BLE client/server and LESC fixtures on the virtual controller |
| `firmware/echo` | USB CDC console input |
| `firmware/uart` | UART output for the logic analyzer |
| `firmware/onewire` | bit-banged DS18B20 |
| `firmware/dht` | bit-banged DHT22 |
| `firmware/ultrasonic` | HC-SR04 echo timing |
| `firmware/gps` | NMEA parser on UART1 |
| `firmware/can` | MCP2515 classic CAN peer exchange |
| `firmware/nrf24` | nRF24L01+ packet exchange with a scripted ACK/MAX_RT peer |
| `firmware/lab` | LCD sensor lab: 1-Wire, DHT, ultrasonic, GPS and CAN |
| `firmware/itm` | TinyGo ITM stimulus writes |
| `firmware/pluginlcd` | Lua I2C + WASM UART dashboard on Touch-LCD-2 |
| `firmware/protocols` | UART/I2C/SPI traffic for the logic analyzer |
| `firmware/serialbridge` | UART1 echoed over TCP |
| `firmware/busmaster`, `firmware/busdevice` | I2C/SPI Bus Pirate bridges |
| `firmware/presets` | built-in I2C/SPI presets and device-lab checks |
| `firmware/debugvars` | DWARF locals and globals for the Debug tab |
| `firmware/w5500` | W5500 TCP client/server and UDP (stock driver) |
| `firmware/w6300` | W6300 TCP client/server and UDP |
| `firmware/ch9120` | CH9120 TCP client |
| `firmware/wifi` | virtual Wi-Fi through `netdev` |
| `firmware/pico2w` | CYW43439 gSPI bring-up (`soypat/cyw43439`) |
| `firmware/pico2wnet` | CYW43439 DHCP, DNS and TCP NAT (lneto stack) |
| `firmware/pico2wble` | CYW43439 Bluetooth shared-bus HCI (soypat driver) |
| `firmware/plusw` | Waveshare RP2350B-Plus-W CYW43439 with PIO GPIOBASE 16 |
| `firmware/wificlock` | Wi-Fi DHCP + NTP clock on ST7789 |
| `firmware/c/lcd4` | Pico SDK C Touch-LCD-4 panel/touch demo (ST7701 PIO+DMA stream, GT911) |
| `firmware/c/sdfat` | Pico SDK FatFs mount/read/write/unlink on FAT16 and FAT32 SD backing |
| `firmware/c/*` | the other Pico SDK C examples (see [c.md](c.md)) |
