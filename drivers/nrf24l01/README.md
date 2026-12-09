# nrf24l01

A small nRF24L01+ driver for TinyGo. It is adapted from the driver proposed in
[tinygo-org/drivers#873](https://github.com/tinygo-org/drivers/pull/873) by
freaksplayground and the `nrf24l01` package in
[StarkovOleksandr/drivers](https://github.com/StarkovOleksandr/drivers/tree/dev/nrf24l01),
both BSD-3-Clause (see `LICENSE`).

Changes from the upstream proposal:

- current `machine.SPI` API (`Transfer` returns `(byte, error)`);
- corrected `RF_SETUP` data-rate bits (`RF_DR_LOW` bit 5, `RF_DR_HIGH` bit 3);
- `Send` has a bounded wait and clears `MAX_RT`/flushes the TX FIFO on failure;
- address setup is explicit for the listener and sender roles;
- no machine-specific pin type: `machine.Pin` and `machine.SPI` satisfy the
  small interfaces below.

## Wiring

| signal | TinyGo |
|---|---|
| SCK/MOSI/MISO | an SPI bus (1-4 MHz, mode 0) |
| CSN | output, idle high |
| CE | output, idle low |
| IRQ | input with pull-up (optional) |

```go
dev, err := nrf24l01.New(nrf24l01.Config{
    SPI: machine.SPI0, CE: machine.GPIO20, CSN: machine.GPIO17,
    IRQ: machine.GPIO21,
    SPIConfig: nrf24l01.SPIConfig{
        Channel:         76,
        SenderAddress:   []byte{0xE7, 0xE7, 0xE7, 0xE7, 0xE7},
        ListenerAddress: []byte{0xE7, 0xE7, 0xE7, 0xE7, 0xE7},
        Sender:          false,
        Bandwidth:       nrf24l01.Bandwidth_1Mbps,
        PowerOutput:     nrf24l01.PowerOutput_0dBm,
        PackageSize:     8,
        ACK:             true,
    },
})
```

`Send` prefixes the application data with its length inside the fixed packet,
and `ReadPayload` returns that framed buffer (the first byte is the length).
For auto-ACK, the sender's `TX_ADDR` must equal its `RX_ADDR_P0`; use the same
address for both roles.
