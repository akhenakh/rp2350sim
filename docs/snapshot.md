# Save and restore snapshots

The emulator is deterministic and runs on virtual time, so the captured state
can be serialized to a file and resumed at the same cycle. This enables
regression testing of firmware, "rewind" debugging, CI golden tests and crash
reproduction.

## API

```go
// Save the current machine state.
err := chip.SaveSnapshot("state.gob")

// Restore into an existing chip (overwrites the captured state).
err := chip.LoadSnapshot("state.gob")
```

Both methods are on `*rp2350.Chip` and use Go's `gob` encoding, so the
file is portable across runs of the same emulator build.

## Example

A snapshot serializes the chip, not the process: the host-side wiring (UART
console, LCD, buses, plugins, network devices) is built by your code and is
not part of the file. Build the machine the same way on both sides.

```go
// newMachine builds the chip and attaches its host devices. These calls are
// not serialized, so the save and restore programs must make them identically.
func newMachine() *rp2350.Chip {
	c := rp2350.New()
	c.OnUART0 = func(b byte) { os.Stdout.Write([]byte{b}) }
	// Attach the LCD, I2C/SPI devices, plugins, network stack, ... exactly as
	// the run that produced the snapshot did.
	return c
}

// save boots a firmware image, runs two virtual seconds and keeps the machine.
func save(path string) error {
	c := newMachine()

	img, err := firmware.Load("build/app.elf")
	if err != nil {
		return err
	}
	for _, seg := range img.Segments {
		if err := c.LoadSegment(seg.Addr, seg.Data); err != nil {
			return err
		}
	}
	c.Boot()

	c.Run(2 * 150_000_000) // Run counts cycles; 150 MHz is one second
	return c.SaveSnapshot(path)
}

// reuse restores that machine into a newly built one and keeps running.
func reuse(path string) error {
	c := newMachine() // same wiring, no firmware load and no Boot
	if err := c.LoadSnapshot(path); err != nil {
		return err
	}

	c.Run(150_000_000) // continue one virtual second from the saved cycle
	return nil
}
```

The save path needs the firmware and `Boot`; the restore path does not,
because the snapshot already contains flash, SRAM, both cores, the interrupt
controllers and the peripheral engine state. Do not call `Reset`, `Boot` or
`LoadImage` *after* `LoadSnapshot`: they overwrite the restored state.

The same pattern works in a test: build the machine, restore a snapshot kept in
`testdata/`, run a fixed number of cycles and compare the observable result
(UART bytes, pin levels, the LCD framebuffer) with the expected values.

## From the tools

The headless runner writes a snapshot with `-snapshot-save PATH`, either at
exit, at `-snapshot-at DURATION`, or on `SIGUSR1`; `-snapshot-load PATH`
restores one at startup and needs no firmware image. The desktop UI has a
**Snapshot** button and `--snapshot-load PATH`/`--snapshot-save PATH`, and a
`.gob` path typed in the toolbar loads it. See [cli.md](cli.md) and
[ui.md](ui.md) for the flags and examples.

## What is captured

- Virtual time (`Cycles`), flash, SRAM, PSRAM and their configuration.
- Both cores: registers, APSR, IPSR, PRIMASK/FAULTMASK/BASEPRI, MSP/PSP,
  MSPLIM/PSPLIM, CONTROL, FPCCR/FPCAR, VFP and DCP state, the exclusive
  monitor, sleep/park/halt state, ITSTATE, deterministic fault plans with their
  Seen/Fired counters and any active skip/opcode-bitflip burst.
- Both cores' System Control Space: interrupt enables, pending and active
  state, priorities, SysTick, MPU/SAU configuration and fault registers.
- All peripheral register blocks (by base address).
- Peripheral engine state: DMA channels and credits, timer counts and alarms,
  UART/SPI/I2C and ADC FIFOs, PWM counters, PIO memory and state machines,
  USB endpoints and host enumeration, HSTX framebuffer assembly, OTP rows and
  locks, SIO FIFOs and doorbells, TRNG/SHA, watchdog and POWMAN, QMI, PSM
  force-off and boot-RAM locks.
- ITM/DWT trace registers and the DWT cycle counter anchor.
- Pin state (levels, directions, pulls, analog).
- Boot and reset bookkeeping: partition selection, BOOTSEL, package,
  unhandled-access map, pending resets and reboot parameters.

## What is not captured

- Host-side device state: network sockets (W5500/W6300/CH9120/CYW43439),
  SD directory backing, UART/SPI/I2C TCP bridges, GPS/CAN device state.
- Scripted device plugins (Lua/WASM instances) are not serialized; they
  re-initialise on restore.
- Host-side trap/sentinel configuration (board/CLI traps are reapplied around
  `-snapshot-load`; scenario `trap:` steps re-arm when the scenario replays).
  See [faults.md](faults.md#snapshots) for how fault plans, counters and active
  skip/opcode bursts interact with snapshots.
- The instruction predecode cache is invalidated and rebuilt lazily, so the
  first instructions after restore pay a small fetch cost.

## Notes

- Restore applies to an already-constructed `*Chip` (peripherals and their
  read/write hooks stay intact); the register values, core state and
  peripheral engines are overwritten.
- Because time is virtual, a restored snapshot resumes at exactly the
  cycle it was taken. Combine with `-seconds`/`-wall-timeout` for scripted
  capture points.
- The gob layout is versioned and the fixed memory sizes are checked, so a
  snapshot from an incompatible build is rejected instead of partially loaded.
- Host devices are rebuilt from the board/flags, not from the snapshot. A
  restored LCD panel is blank until the firmware repaints it, and an SD card or
  network socket resumes with fresh host-side state.