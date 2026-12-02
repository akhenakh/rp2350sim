# Memory Protection Unit (MPU)

The Cortex-M33 MPU is now enforced. When firmware enables the MPU
(`MPU_CTRL.ENABLE`), every instruction fetch and data access is checked
against the configured regions; a violation raises a **MemManage fault**
(exception 4) with `MMFSR`/`MMFAR` populated, exactly as on hardware.

## What is modelled

- Up to 8 regions per security state, configured through `MPU_RNR` /
  `MPU_RBAR` / `MPU_RLAR` (and the `MPU_RBAR_A1..A3` / `MPU_RLAR_A1..A3`
  aliases).
- `MPU_CTRL`: `ENABLE` (bit 0), `HFNMIENA` (bit 1), `PRIVDEFENA` (bit 2).
  With `HFNMIENA` clear, HardFault, NMI and any execution at negative
  priority (including FAULTMASK in Thread mode) bypass the MPU.
- Base/limit addresses (32-byte aligned, inclusive limit).
- `AP[2:1]`: 00 = RW privileged, 01 = RW any, 10 = RO privileged, 11 = RO any.
- `XN` (execute-never).
- Privileged default memory map when `PRIVDEFENA` is set.
- Unprivileged accesses to uncovered addresses fault; privileged accesses
  fault too unless `PRIVDEFENA` provides the background map.
- The PPB and exception vector fetches always use the default memory map:
  privileged data accesses are allowed, unprivileged ones fault, and execution
  is blocked.
- A multi-byte access that crosses a region boundary must satisfy both
  regions.
- Escalation to HardFault when the MemManage cannot be taken (FAULTMASK or
  already in HardFault).

Memory attributes (`MAIR`/`ATTRINDX`) are accepted but not used for
cacheability decisions, which the emulator does not model.

## Using it

No flags are needed. Firmware that calls `ARM_MPU_Enable()` (or writes
`MPU_CTRL` directly) gets enforcement automatically. The Debug tab shows
`MMFSR`/`MMFAR` in the fault registers when a violation occurs, and the
hang detector reports the faulting PC. A violation is entered after the
offending instruction retires, so the stacked return address points at that
instruction and the handler can repair the cause and retry it.

Typical use: Zephyr `CONFIG_USERSPACE` and FreeRTOS MPU stack guards now
isolate tasks the way they do on silicon.

## Limitations

- SAU/IDAU (TrustZone partitioning) registers are stored but not enforced.
- Cacheability/shareability attributes are ignored (no cache model).
- DMA, host devices and the debugger bypass the MPU, as they are not the core
  executing an instruction.