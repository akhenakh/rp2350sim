# BLE controller shim — architecture and symbol-hook notes

Status: **implemented.** The virtual controller (`internal/devices/ble`), CYW43
symbol binding, scripted GATT server and peripheral-role client probe, LE
Secure Connections Just Works pairing, stock client/server fixtures, CLI flags,
pcapng capture and `pico2-w-ble` UI board are in place. On the gSPI side,
`internal/devices/cyw43439` models the radio at its pins (see
[boards.md](boards.md)) and its Bluetooth shared-memory ring carries HCI for
the TinyGo `soypat/cyw43439` driver (`firmware/pico2wble`). The stock Pico SDK
BTstack firmware still uses the symbol hooks documented here because the C
SDK's own PIO/DMA gSPI driver is not modelled. Bonding persistence, legacy or
MITM pairing and RF/PHY timing remain out of scope.

This page records the symbol-hook seam, the exact symbols bound, and the HCI
subset the controller implements.

## Scope

The host stack is real firmware: btstack's GAP/GATT/ATT/SM/L2CAP code runs
unmodified on the Cortex-M33. The emulator owns the controller below the HCI
boundary: advertising, scanning, initiating, connection events, supervision,
LE Secure Connections pairing and the logical ATT peers.

| Layer | Owner |
|---|---|
| App, GATT/ATT, SM, L2CAP | firmware (stock btstack) |
| HCI transport | firmware, plus the emulator's bus hooks (or gSPI shared ring for TinyGo) |
| Link layer | `internal/devices/ble` |
| PHY, 2.4 GHz timing, whitening, CRC, hopping | not modelled |

**Non-goals:** BR/EDR Classic, mesh, LE Audio/isochronous, 2M/Coded PHY timing,
Wi-Fi coexistence, legacy/MITM/OOB/passkey pairing, bonding persistence and RF
capture.

## Seam decision

**Use symbol hooks at the CYW43 low-level bus boundary, not at the
`cyw43_bluetooth_hci_*` wrappers.** For TinyGo (`soypat/cyw43439`), Bluetooth
HCI shares the real gSPI backplane rings (`internal/devices/cyw43439/bt.go`).
The symbol hooks remain for the stock Pico SDK BTstack firmware because the C
SDK's PIO/DMA gSPI driver is not modelled.

The stock Pico W example calls `cyw43_arch_init()` before `btstack_main()`.
That path is:

```
cyw43_arch_init()
  -> cyw43_driver_init()          // state + HOST_WAKE IRQ, no chip I/O yet
  -> btstack_cyw43_init()         // btstack_run_loop_init + hci_init
hci_power_control(HCI_POWER_ON)
  -> hci_transport_cyw43_open()
     -> cyw43_bluetooth_hci_init()
        -> cyw43_ensure_bt_up()
           -> cyw43_ensure_up()   // WL_REG_ON, 20+50 ms, cyw43_ll_bus_init
           -> cyw43_btbus_init()  // BT firmware download
```

`cyw43_driver_init()` initialises `cyw43_state` and installs the HOST_WAKE
falling-edge IRQ, but does not touch the bus. The first bus traffic is
`cyw43_ensure_up()`, reached from the HCI transport open. After the bus-init
hook, `CYW43_USE_OTP_MAC=1` makes `cyw43_ensure_up()` call
`cyw43_ll_wifi_get_mac()`, so that symbol is part of the hook set as well.

Hooking the three public `cyw43_bluetooth_hci_*` wrappers would leave
`cyw43_state.bt_loaded` false; `cyw43_poll_func()` only calls
`cyw43_bluetooth_hci_process()` when `bt_loaded` is set. Bypassing the wrappers
therefore breaks the poll path. Hooking the lower bus functions keeps that
state machine real and gives the emulator the same 4-byte CYW43 header the
stock driver uses.

## Hookable symbols

Verified against pico-sdk 2.3.1 (`/usr/share/pico-sdk`) and its bundled
btstack 1.6.2. All of these are non-static, cross-translation-unit symbols, so
they survive `-O2` but not LTO. `cyw43_gpio_set` is optional; the rest are
required.

| Symbol | Signature | Emulator behaviour |
|---|---|---|
| `cyw43_ll_bus_init` | `int(cyw43_ll_t *, const uint8_t *)` | return 0; skip chip reset/test register |
| `cyw43_ll_bus_sleep` | `void(cyw43_ll_t *, bool)` | no-op |
| `cyw43_ll_wifi_get_mac` | `int(cyw43_ll_t *, uint8_t *)` | copy the board MAC; `CYW43_USE_OTP_MAC=1` otherwise reads the backplane |
| `cyw43_btbus_init` | `int(cyw43_ll_t *)` | return 0; no BT firmware download |
| `cyw43_btbus_write` | `int(uint8_t *, uint32_t)` | parse HCI at `buf+4`, type at `buf[3]` |
| `cyw43_btbus_read` | `int(uint8_t *, uint32_t, uint32_t *)` | fill header + HCI event, set `*size` |
| `cyw43_ll_bt_has_work` | `bool(cyw43_ll_t *)` | true when an HCI event is queued |
| `cyw43_ll_has_work` | `bool(cyw43_ll_t *)` | false; no Wi-Fi backplane traffic |
| `cyw43_gpio_set` | `int(cyw43_t *, int, bool)` | return 0 (no-op) |

Sources:

- `lib/cyw43-driver/src/cyw43_ctrl.c` — `cyw43_init`, `cyw43_ensure_up`,
  `cyw43_poll_func`, `cyw43_bluetooth_hci_*`, `cyw43_gpio_set`.
- `lib/cyw43-driver/src/cyw43_ll.c` — `cyw43_ll_bus_init`,
  `cyw43_ll_bus_sleep`, `cyw43_ll_has_work`, `cyw43_ll_bt_has_work`.
- `lib/cyw43-driver/src/cyw43_btbus.h` — `cyw43_btbus_init/read/write`.
- `src/rp2_common/pico_cyw43_driver/btstack_hci_transport_cyw43.c` — the
  transport that prepends the 4-byte header (`buf[3]` is the HCI packet type).
- `src/rp2_common/pico_cyw43_driver/btstack_chipset_cyw43.c` — the only vendor
  command, `0xFC06` set BD_ADDR.

Wire format at this seam:

```
write: buf[0..2] CYW43 header, buf[3] HCI packet type, buf[4..] HCI packet
read:  buf[3] HCI packet type, buf[4..] HCI event; *size includes 4
```

## Symbol-hook binding

`Chip.InstallSymbolHook` in `internal/rp2350/symbolhook.go` registers handlers
by entry address. `Chip.stepCore` checks `c.symbolHooks` before fetching,
calls the handler with the CPU at the function entry, and returns to
`LR &^ 1`. Handlers read arguments from `R0`–`R3`, write `R0`, and leave
`R4`–`R11` untouched.

`ble.BindCYW43` (`internal/devices/ble/cyw43.go`) resolves every symbol from
`*debug.Info` after the ELF is loaded and fails loudly if any required symbol
is missing (for example due to LTO or a stripped image), preventing a hang in
the real bus path.

## Event delivery

`cyw43_poll_func` runs from the HOST_WAKE falling-edge IRQ and calls
`cyw43_bluetooth_hci_process` only when `cyw43_ll_bt_has_work` is true. The BLE
model drives the board's HOST_WAKE pin low while an HCI event is queued and
releases it once the queue drains; the firmware's existing GPIO IRQ does the
rest without a polling timer or per-cycle hook.

`cyw43_ll_has_work` is forced false so the same poll cannot enter the Wi-Fi
backplane path. `cyw43_ll_bt_has_work` is answered from the event queue.

BLE timers (scan interval, outgoing/incoming connection, update, remote
features, disconnect, GATT notifications and peripheral-role probe steps) use
`chip.AddDeadline`, so an idle fast-forward lands directly on the next
scheduled event.

## Implemented HCI subset

| Command | Opcode | Reply |
|---|---|---|
| HCI Reset | `0x0C03` | Command Complete, status 0 |
| Read Local Version Information | `0x1001` | HCI 4.2, Broadcom (`0x000F`) |
| Read Local Supported Commands | `0x1002` | 64-byte bitmap |
| Read Local Supported Features | `0x1003` | 8-byte LMP page 0 |
| Read Buffer Size | `0x1005` | ACL 251 B × 3 |
| Read BD_ADDR | `0x1009` | board host address |
| Set Event Mask | `0x0C01` | status 0 |
| LE Set Event Mask | `0x2001` | status 0 |
| Host Buffer Size | `0x0C33` | status 0 |
| Set Controller To Host Flow | `0x0C31` | status 0 |
| Host Number of Completed Packets | `0x0C35` | status 0 |
| Write LE Host Supported | `0x0C6D` | status 0 |
| LE Read Buffer Size | `0x2002` | LE ACL 251 B × 3 |
| LE Read Local Supported Features | `0x2003` | 8-byte LE feature bitmap |
| LE Set Random Address | `0x2005` | status 0 |
| LE Set Advertising Parameters | `0x2006` | status 0 |
| LE Set Advertising Data | `0x2008` | status 0 (also Scan Response Data `0x2009`) |
| LE Set Advertising Enable | `0x200A` | status 0; schedules a virtual central when enabled |
| LE Set Scan Parameters | `0x200B` | status 0 |
| LE Set Scan Enable | `0x200C` | status 0 + periodic Advertising Reports |
| LE Create Connection | `0x200D` | Command Status + LE Connection Complete (handles `0x0040`+) |
| LE Read White List Size | `0x200F` | 16 |
| LE Connection Update | `0x2013` | Command Status + LE Connection Update Complete |
| LE Read Remote Features | `0x2016` | Command Status + LE Read Remote Features Complete |
| LE Encrypt | `0x2017` | status 0 + 16-byte AES-128 ECB result |
| LE Rand | `0x2018` | status 0 + 8 deterministic random bytes |
| LE Start Encryption | `0x2019` | Command Status + Encryption Change (key checked) |
| LE Long Term Key Request Reply | `0x201A` | Command Complete status + handle; Encryption Change |
| LE Long Term Key Negative Reply | `0x201B` | Command Complete status + handle; failure event |
| Disconnect | `0x0406` | Command Status + Disconnection Complete (by handle) |
| Vendor Set BD_ADDR | `0xFC06` | status 0 |

Unsupported opcodes return `Command Complete` with `statusUnknownCommand`
(`0x01`) rather than silently succeeding.

## Notes on implementation constraints

- **Deterministic PRNG:** `internal/devices/ble` seeds a private `rand.Rand`
  from `-ble-seed` / `ble.seed` (never global `math/rand`).
- **Pin and board conflicts:** `pico2-w-ble` keeps `wifi` absent because the
  board validator rejects declaring both `wifi: {kind: cyw43439}` and `ble:`
  together (the CYW43439 gSPI device already carries its own shared-bus BLE
  controller).
- **LTO / stripped ELFs:** Symbol-hook mode requires an unstripped ELF.
