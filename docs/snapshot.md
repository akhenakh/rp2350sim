# Save and restore snapshots

The emulator is deterministic and runs on virtual time, so the entire
machine state can be serialized to a file and restored byte-for-byte. This
enables regression testing of firmware, "rewind" debugging, CI golden
tests and crash reproduction.

## API

```go
// Save the current machine state.
err := chip.SaveSnapshot("state.gob")

// Restore into an existing chip (replaces all state).
err := chip.LoadSnapshot("state.gob")
```

Both methods are on `*rp2350.Chip` and use Go's `gob` encoding, so the
file is portable across runs on the same architecture.

## What is captured

- Virtual time (`Cycles`), flash, SRAM, PSRAM and their configuration.
- Both cores: registers, APSR, IPSR, PRIMASK/FAULTMASK/BASEPRI, MSP/PSP,
  CONTROL, FPCCR/FPCAR, VFP and DCP state, sleep/park/halt state, ITSTATE.
- All peripheral register blocks (by base address).
- Pin state (levels, directions, pulls, analog).
- Partition table selection, BOOTSEL, package, unhandled-access map.

## What is not captured

- Host-side device state: network sockets (W5500/W6300/CH9120/CYW43439),
  SD directory backing, UART/SPI/I2C TCP bridges, GPS/CAN device state.
- Scripted device plugins (Lua/WASM instances) are not serialized; they
  re-initialise on restore.
- The instruction predecode cache is invalidated and rebuilt lazily, so the
  first instructions after restore pay a small fetch cost.

## Notes

- Restore applies to an already-constructed `*Chip` (peripherals and their
  read/write hooks stay intact); only the register values and core state
  change.
- Because time is virtual, a restored snapshot resumes at exactly the
  cycle it was taken. Combine with `-seconds`/`-wall-timeout` for scripted
  capture points.