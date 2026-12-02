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
- Base/limit addresses (32-byte aligned, inclusive limit).
- `AP[2:1]`: 00 = RW privileged, 01 = RW any, 10 = RO privileged, 11 = RO any.
- `XN` (execute-never).
- Privileged default memory map when `PRIVDEFENA` is set.
- Unprivileged accesses to uncovered addresses fault.
- Escalation to HardFault when the MemManage cannot be taken (FAULTMASK or
  already in HardFault).

Memory attributes (`MAIR`/`ATTRINDX`) are accepted but not used for
cacheability decisions, which the emulator does not model.

## Using it

No flags are needed. Firmware that calls `ARM_MPU_Enable()` (or writes
`MPU_CTRL` directly) gets enforcement automatically. The Debug tab shows
`MMFSR`/`MMFAR` in the fault registers when a violation occurs, and the
hang detector reports the faulting PC.

Typical use: Zephyr `CONFIG_USERSPACE` and FreeRTOS MPU stack guards now
isolate tasks the way they do on silicon.

## Limitations

- SAU/IDAU (TrustZone partitioning) registers are stored but not enforced.
- Cacheability/shareability attributes are ignored (no cache model).
- A region that straddles a 32-byte boundary is treated as a fault.