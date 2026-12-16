# Bluetooth LE

`rp2350sim` can run stock **Pico W BTstack firmware** against a virtual BLE
controller, and **TinyGo `soypat/cyw43439`** BLE firmware over the emulated
gSPI shared-memory rings. The host stack is real: GAP, GATT, ATT, SM and
L2CAP run unmodified on the emulated Cortex-M33. The emulator answers below
the HCI transport, so there is no 2.4 GHz PHY.

This is a logical controller, not a packet-level radio: advertising, scanning,
connections, LE Secure Connections pairing and the scripted ATT peers are
deterministic and driven by virtual time.

## Transports

- **Symbol hooks (`-ble` / `pico2-w-ble`)**: the stock Pico SDK BTstack
  firmware keeps its own `cyw43_btbus` driver; the emulator replaces
  `cyw43_ll_bus_init`, `cyw43_btbus_read/write` and the has-work checks. This
  is the path the `pico2-w-ble` board and `-ble` use.
- **gSPI shared bus (`-cyw43439` / `pico2w-cyw`, `plusw`)**: the TinyGo
  `soypat/cyw43439` driver performs the real BT firmware download and HCI
  exchange through the chip's shared-memory rings (`host2bt` / `bt2host`).
  `firmware/pico2wble` validates an HCI Reset and `Read BD_ADDR` over that
  transport (`task run:pico2wble`). The C SDK's own PIO/DMA gSPI driver is not
  modelled, so the stock BTstack fixtures still use the symbol hooks.

## What works

- HCI initialisation, controller reset, buffer sizes, LE feature exchange and
  host/controller flow-control commands.
- Up to four simultaneous LE links (handles `0x0040` and up), each with its own
  scripted ATT/SMP peer state, L2CAP reassembly, MTU and notification timer.
- **Central role**: LE scanning, initiating, connection complete, disconnect
  and connection parameter update. The scripted GATT server exposes:
  - Generic Access (`0x1800`, device name `rp2350sim`),
  - Environmental Sensing (`0x181A`) with Temperature (`0x2A6E`, default
    `23.45 °C`) and CCCD at the stable handles `0x0010..0x0014`,
  - Battery Service (`0x180F`, 87 %) and Device Information (`0x180A`, with a
    28-byte manufacturer name),
  - a vendor characteristic (`0xFF00`/`0xFF01`) for writes and prepared
    writes.
  ATT covers MTU exchange, Find Information, Find By Type Value, Read By Type,
  Read By Group Type, Read, Read Blob, Read Multiple, Write Request/Command,
  Prepare/Execute Write, CCCD updates, notifications and indications.
- **Peripheral role**: enabling host advertising connects a virtual central
  (`C1:DE:12:34:56:78`) after 5 ms. It runs a real ATT client against the
  host's ATT server: MTU exchange, Environmental Sensing discovery,
  characteristic discovery, read, CCCD write and notification tracking. The
  host's `ble_temp_server` and `ble_secure_temp_server` examples therefore run
  unmodified.
- **LE Secure Connections (Just Works)**: P-256 ECDH and AES-CMAC f4/f5/f6
  in the virtual peer, both as responder to a host central
  (`ble_secure_temp_client`) and as central initiator against a host
  peripheral (`ble_secure_temp_server`). The controller implements
  `HCI_LE_Rand`, `HCI_LE_Encrypt`, `HCI_LE_Start_Encryption`, the encryption
  change event and `HCI_LE_Long_Term_Key_Request` reply/negative reply; link
  keys are checked on both sides. Security setting 0 (NoInputNoOutput, Just
  Works) is validated.
- HCI traffic export as a pcapng file that Wireshark dissects as Bluetooth HCI
  H4 (`LINKTYPE_BLUETOOTH_HCI_H4`, 187).
- The headless runner logs a `"msg":"ble"` summary line with connection count,
  role, encrypted/paired state, notification state and pending HCI packets;
  the UI **BLE** tab shows the same fields alongside the recent HCI packet
  list.

Not modelled: Classic/BR-EDR, LE Legacy Pairing, OOB/numeric-comparison/passkey
MITM pairing, bonding persistence and key distribution, resolvable private
addresses, 2M/Coded PHY, extended advertising, mesh, LE Audio and Wi-Fi
coexistence.

## Run the stock Pico W examples

The fixtures are built from the Pico W `ble_temp_reader`, `ble_temp_server` and
`ble_secure_temp_sensor` examples (SDK 2.3.1, commit `0d62f75b`) under their
BSD-3-Clause licence. Only UART stdio is enabled in `CMakeLists.txt`; the C
sources are unmodified. Build them with the Pico SDK (the SDK checkout must
include the btstack submodule):

```sh
task firmware:ble
```

Central client:

```sh
./build/rp2350sim -fw build/ble-c/ble_temp_reader.elf -ble -seconds 3
```

Expected output:

```
Connecting to device with addr C0:DE:12:34:56:78.
Read temp 23.45 degc
Read temp 23.45 degc
...
```

The client scans for the Environmental Sensing service, connects, discovers
the temperature characteristic, enables notifications and prints each value.

Peripheral server:

```sh
./build/rp2350sim -fw build/ble-c/ble_temp_server.elf -ble -seconds 1
```

The virtual central connects with handle `0x0040`, discovers the host's
Environmental Sensing service, reads the temperature and enables
notifications. The emulator's summary line shows
`"role":"peripheral"` and `"notifications":true`.

LE Secure Connections Just Works (client and server both select setting 0; the
stock examples wait for a console digit, so preload it):

```sh
./build/rp2350sim -fw build/ble-c/ble_secure_temp_client.elf -ble -seconds 1 \
  -input $'0\n' -input-at 0s
./build/rp2350sim -fw build/ble-c/ble_secure_temp_server.elf -ble -seconds 1 \
  -input $'0\n' -input-at 0s
```

The client prints `Just works requested` and then `read temp 23.45 degc`; the
server prints `ATT write: handle=0x000a value=0x0001`,
`Notifications enabled` and `Sending notification: temp=2002`. Both summary
lines report `"encrypted":true,"paired":true`.

Or open the UI **BLE** tab:

```sh
task ui:ble
# or render a headless snapshot
task ui:ble:png
```

| flag | meaning |
|---|---|
| `-ble` | attach the virtual controller and bind the CYW43 HCI symbols |
| `-ble-addr ADDR` | advertised peer address (default `C0:DE:12:34:56:78`) |
| `-ble-host-wake GPIO` | CYW43 HOST_WAKE pin (default 24, Pico W wiring) |
| `-ble-seed N` | controller PRNG seed for deterministic runs |
| `-ble-hci-log PATH` | write HCI commands, events and ACL data as pcapng |

For the gSPI shared-bus path (`-cyw43439`), use `-cyw43439-ble-addr`,
`-cyw43439-ble-seed`, `-cyw43439-ble-log` and `-cyw43439-no-ble` instead.

`-ble` requires an ELF with a symbol table: the implementation binds
`cyw43_ll_bus_init`, `cyw43_ll_bus_sleep`, `cyw43_ll_wifi_get_mac`,
`cyw43_btbus_init/read/write` and the two has-work checks by address. A
stripped or LTO-inlined image fails at startup with the missing symbol name
instead of hanging in the real bus driver.

## Wireshark

```sh
./build/rp2350sim -fw build/ble-c/ble_secure_temp_client.elf -ble \
  -input $'0\n' -input-at 0s -seconds 1 -quiet \
  -ble-hci-log ble.pcapng
tshark -r ble.pcapng -Y 'btle || btatt || btsmp'
```

The capture uses virtual microseconds, so replaying the same firmware produces
the same capture. HCI commands/events, SMP pairing (public keys, confirm,
random, DHKey check), encryption change, ATT discovery/read/CCCD writes and
notifications are visible in the `btle`, `btsmp` and `btatt` dissectors.

## How it is wired

```
firmware (stock btstack)
  HCI transport (cyw43 HCI)
    cyw43_ll_bus_init / cyw43_btbus_read/write   <- symbol hooks
      internal/devices/ble.Controller             <- HCI codec, link layer, L2CAP
        internal/devices/ble.Peer                 <- central-role ATT/GATT server
        internal/devices/ble.centralProbe         <- peripheral-role GATT client
        internal/devices/ble.smpSession           <- LESC P-256/AES-CMAC peer
```

The controller drives the board's HOST_WAKE pin low while an HCI event is
queued. The firmware's existing falling-edge IRQ runs `cyw43_poll_func`, the
transport reads the event and btstack processes it. Controller timers use
`Chip.AddDeadline`, never a per-cycle hook, so an idle board can still
fast-forward between connection events.

See [ble-shim.md](ble-shim.md) for the seam analysis and the exact hook set.
