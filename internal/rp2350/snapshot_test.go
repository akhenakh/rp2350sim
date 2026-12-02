package rp2350

import (
	"os"
	"testing"
)

func TestSnapshotRoundTrip(t *testing.T) {
	c := New()
	// Set some state.
	c.Cycles = 12345
	c.SRAM[0] = 0xAB
	c.SRAM[100] = 0xCD
	c.Flash[0] = 0x12
	c.Pins.Out = 0xDEADBEEF
	c.Pins.PullUp[3] = true
	c.bootselHeld = true
	c.packageSel = 0
	c.unhandledWrite(0x50000000, 0x42)
	// write a register
	c.Write32(0x40000000, 0x12345678)

	// CPU state
	c.CPU0.R[0] = 0x11111111
	c.CPU0.R[15] = 0x20000000
	c.CPU0.APSR = 0x80000000
	c.CPU1.Parked = true

	// Interrupt controller and SysTick.
	c.ppb[0].enabled[0] = 1 << 5
	c.ppb[0].pending[0] = 1 << 5
	c.ppb[0].prio[5] = 0x80
	c.ppb[0].tick = sysTickBlock{
		ctrl: sysTickEnable | sysTickTickInt, load: 1000, base: 500,
		baseCycle: 100, nextAt: 600,
	}
	c.ppb[1].enabled[1] = 1 << 2

	// Peripheral engine state.
	c.dma.ch[3] = dmaChannel{
		active: true, read: 0x20000100, write: 0x20000200, count: 7,
		reload: 8, ctrl: 0x123, readBase: 0x20000100, writeBase: 0x20000200,
	}
	c.dma.active = 1 << 3
	c.dma.enabled = 1 << 3
	c.dma.dreqCount[3] = 5
	c.tmr[0].count = 42
	c.tmr[0].alarm[1] = 99
	c.tmr[0].armed = 2
	c.tmr[0].intE = 1
	c.uart[0].rx = []byte{1, 2, 3}
	c.uart[0].imsc = 0x20
	c.uart[0].raw = 0x20
	c.spi[1].rx = []uint32{0xAA}
	c.spi[1].transfers = 9
	c.spi[1].ror = true
	c.i2c[0].tx = []uint32{0x55}
	c.i2c[0].rx = []byte{0x66}
	c.i2c[0].enable = true
	c.adc.fifo[0] = 100
	c.adc.head = 1
	c.adc.count = 1
	c.adc.inProgress = true
	c.adc.doneAt = 999
	c.pwm.slices[2].ctr = 123
	c.pwm.slices[2].cc = 456
	c.pwm.enabled = 4
	c.pio[1].mem[3] = 0x1234
	c.pio[1].sm[2].pc = 5
	c.pio[1].sm[2].x = 9
	c.pio[1].sm[2].tx[0] = 0x77
	c.pio[1].sm[2].txN = 1
	c.pio[1].irq = 0x3
	c.usb.attached = true
	c.usb.addr = 7
	c.usb.intr = 0x10
	c.usb.bufSelect[2][0] = true
	c.hstx.fifoLevel = 2
	c.hstx.fifoData[0] = 0x123
	c.hstx.serial = 5
	c.otp.rows[10] = 0xABCD
	c.otp.locks[2] = otpPageLock{sec: 1, nsec: 2}
	c.otp.writes = 3
	c.sio.fifo[0] = []uint32{1, 2}
	c.sio.doorbellIn[1] = 4
	c.sio.spinlock = 1
	c.trng.state = 7
	c.trng.valid = true
	c.sha.h[0] = 0xDEAD
	c.sha.used = 3
	c.wd.running = true
	c.wd.deadline = 1234
	c.wd.scratch[4] = 0x99
	c.powman.running = true
	c.powman.baseCyc = 55
	c.powman.alarmOn = true
	c.qmi.enabled = true
	c.qmi.rx = []byte{1, 2}
	c.io.intr[2] = 0x5A
	c.sio.interp[1][0].accum[0] = 0x1234
	c.sio.interp[1][0].base[2] = 0x5678
	c.sio.interp[1][0].ctrl[1] = 0x9

	// ITM/DWT and PSM/boot-RAM state outside the register files.
	c.itmTER[0] = 1 << 2
	c.itmTPR[1] = 3
	c.itmTCR[0] = 1
	c.dwtCTRL[0] = 1
	c.demcr[0] = 1 << 24
	c.dwtCYCBase[0] = 100
	c.dwtCYCVal[1] = 7
	c.dwtCYCRun[0] = true
	c.psmForced = true
	c.bootramUnclaimed = 0x5
	c.bootramWriteOnce = [2]uint32{0xAA, 0xBB}

	// Boot and reset bookkeeping.
	c.booted = true
	c.IRQCount = 7
	c.pendingReset = true
	c.pendingResetAt = 999
	c.rebootParams[0] = 3
	c.pendingBootType = 2

	path := t.TempDir() + "/snap.gob"
	if err := c.SaveSnapshot(path); err != nil {
		t.Fatal(err)
	}

	c2 := New()
	if err := c2.LoadSnapshot(path); err != nil {
		t.Fatal(err)
	}

	// verify
	if c2.Cycles != 12345 {
		t.Fatalf("Cycles = %d", c2.Cycles)
	}
	if c2.SRAM[0] != 0xAB || c2.SRAM[100] != 0xCD {
		t.Fatalf("SRAM mismatch")
	}
	if c2.Flash[0] != 0x12 {
		t.Fatalf("Flash mismatch")
	}
	if c2.Pins.Out != 0xDEADBEEF {
		t.Fatalf("Pins.Out = %#x", c2.Pins.Out)
	}
	if !c2.Pins.PullUp[3] {
		t.Fatal("PullUp[3] not restored")
	}
	if !c2.bootselHeld {
		t.Fatal("bootselHeld not restored")
	}
	if c2.packageSel != 0 {
		t.Fatalf("packageSel = %d", c2.packageSel)
	}
	if c2.CPU0.R[0] != 0x11111111 || c2.CPU0.R[15] != 0x20000000 {
		t.Fatalf("CPU0 regs not restored")
	}
	if c2.CPU0.APSR != 0x80000000 {
		t.Fatalf("APSR not restored")
	}
	if !c2.CPU1.Parked {
		t.Fatal("CPU1.Parked not restored")
	}

	// Interrupt controller.
	if c2.ppb[0].enabled[0] != 1<<5 || c2.ppb[0].pending[0] != 1<<5 {
		t.Fatalf("NVIC0 = %#x/%#x", c2.ppb[0].enabled[0], c2.ppb[0].pending[0])
	}
	if c2.ppb[0].prio[5] != 0x80 || c2.ppb[0].tick.baseCycle != 100 || c2.ppb[0].tick.nextAt != 600 {
		t.Fatalf("NVIC0 priority/SysTick not restored")
	}
	if c2.ppb[1].enabled[1] != 1<<2 {
		t.Fatalf("NVIC1 enabled = %#x", c2.ppb[1].enabled[1])
	}

	// Peripheral engines.
	if ch := c2.dma.ch[3]; !ch.active || ch.read != 0x20000100 || ch.count != 7 || c2.dma.dreqCount[3] != 5 {
		t.Fatalf("DMA not restored: %+v", ch)
	}
	if c2.tmr[0].count != 42 || c2.tmr[0].alarm[1] != 99 || c2.tmr[0].armed != 2 {
		t.Fatalf("timer not restored")
	}
	if len(c2.uart[0].rx) != 3 || c2.uart[0].rx[2] != 3 || c2.uart[0].imsc != 0x20 {
		t.Fatalf("UART not restored: %v", c2.uart[0].rx)
	}
	if len(c2.spi[1].rx) != 1 || c2.spi[1].rx[0] != 0xAA || !c2.spi[1].ror {
		t.Fatalf("SPI not restored")
	}
	if len(c2.i2c[0].tx) != 1 || len(c2.i2c[0].rx) != 1 || !c2.i2c[0].enable {
		t.Fatalf("I2C not restored")
	}
	if c2.adc.fifo[0] != 100 || c2.adc.head != 1 || !c2.adc.inProgress || c2.adc.doneAt != 999 {
		t.Fatalf("ADC not restored")
	}
	if c2.pwm.slices[2].ctr != 123 || c2.pwm.slices[2].cc != 456 || c2.pwm.enabled != 4 {
		t.Fatalf("PWM not restored")
	}
	if c2.pio[1].mem[3] != 0x1234 || c2.pio[1].sm[2].pc != 5 || c2.pio[1].sm[2].tx[0] != 0x77 || c2.pio[1].irq != 3 {
		t.Fatalf("PIO not restored")
	}
	if !c2.usb.attached || c2.usb.addr != 7 || c2.usb.intr != 0x10 || !c2.usb.bufSelect[2][0] {
		t.Fatalf("USB not restored")
	}
	if c2.hstx.fifoLevel != 2 || c2.hstx.fifoData[0] != 0x123 || c2.hstx.serial != 5 {
		t.Fatalf("HSTX not restored")
	}
	if c2.otp.rows[10] != 0xABCD || c2.otp.locks[2].sec != 1 || c2.otp.writes != 3 {
		t.Fatalf("OTP not restored")
	}
	if len(c2.sio.fifo[0]) != 2 || c2.sio.doorbellIn[1] != 4 || c2.sio.spinlock != 1 {
		t.Fatalf("SIO not restored")
	}
	if c2.trng.state != 7 || !c2.trng.valid || c2.sha.h[0] != 0xDEAD || c2.sha.used != 3 {
		t.Fatalf("TRNG/SHA not restored")
	}
	if !c2.wd.running || c2.wd.deadline != 1234 || c2.wd.scratch[4] != 0x99 {
		t.Fatalf("watchdog not restored")
	}
	if !c2.powman.running || c2.powman.baseCyc != 55 || !c2.powman.alarmOn {
		t.Fatalf("POWMAN not restored")
	}
	if !c2.qmi.enabled || len(c2.qmi.rx) != 2 {
		t.Fatalf("QMI not restored")
	}
	if c2.io.intr[2] != 0x5A {
		t.Fatalf("GPIO INTR not restored: %#x", c2.io.intr[2])
	}
	if c2.sio.interp[1][0].accum[0] != 0x1234 ||
		c2.sio.interp[1][0].base[2] != 0x5678 ||
		c2.sio.interp[1][0].ctrl[1] != 0x9 {
		t.Fatalf("interpolator not restored: %+v", c2.sio.interp[1][0])
	}
	if c2.itmTER[0] != 1<<2 || c2.itmTPR[1] != 3 || c2.itmTCR[0] != 1 ||
		c2.dwtCTRL[0] != 1 || c2.demcr[0] != 1<<24 ||
		c2.dwtCYCBase[0] != 100 || c2.dwtCYCVal[1] != 7 || !c2.dwtCYCRun[0] {
		t.Fatalf("ITM/DWT not restored")
	}
	if !c2.psmForced || c2.bootramUnclaimed != 0x5 || c2.bootramWriteOnce != [2]uint32{0xAA, 0xBB} {
		t.Fatalf("PSM/boot RAM not restored")
	}

	// Boot bookkeeping and host caches.
	if !c2.Booted() || c2.IRQCount != 7 || !c2.pendingReset || c2.pendingResetAt != 999 {
		t.Fatalf("boot state not restored")
	}
	if c2.rebootParams[0] != 3 || c2.pendingBootType != 2 {
		t.Fatalf("reboot parameters not restored")
	}
	if c2.pioInputValid || c2.lastBlock != nil {
		t.Fatal("host-side caches not reset")
	}

	// Unhandled map
	if c2.Unhandled[0x50000000] != 1 {
		t.Fatalf("Unhandled not restored: %v", c2.Unhandled)
	}
	_ = os.Remove(path)
}

func TestSnapshotRejectsMismatch(t *testing.T) {
	c := New()
	s := c.Snapshot()
	if err := c.Validate(s); err != nil {
		t.Fatalf("fresh snapshot rejected: %v", err)
	}
	s.Version = snapshotVersion + 1
	if err := c.Validate(s); err == nil {
		t.Fatal("newer snapshot version accepted")
	}
	s = c.Snapshot()
	s.SRAM = s.SRAM[:len(s.SRAM)-4]
	if err := c.Validate(s); err == nil {
		t.Fatal("truncated SRAM accepted")
	}
	s = c.Snapshot()
	s.PsramSize = 4096
	if err := c.Validate(s); err == nil {
		t.Fatal("PSRAM size without backing accepted")
	}
	s = c.Snapshot()
	s.PsramSize = PSRAMMaxSize + 4096
	s.PSRAM = make([]byte, s.PsramSize)
	if err := c.Validate(s); err == nil {
		t.Fatal("oversized PSRAM accepted")
	}
	s = c.Snapshot()
	s.PsramSize = 3
	s.PSRAM = make([]byte, 3)
	if err := c.Validate(s); err == nil {
		t.Fatal("non-power-of-two PSRAM accepted")
	}
}

func TestSnapshotRestoreRebasesHooks(t *testing.T) {
	c := New()
	h := c.AddPeriodicHook(100, func() {})
	d := c.AddDeadline(func() {})
	c.Cycles = 1000
	d.Schedule(5000)

	path := t.TempDir() + "/hooks.gob"
	if err := c.SaveSnapshot(path); err != nil {
		t.Fatal(err)
	}

	// Simulate the machine running past the snapshot; the handles and their
	// deadlines still describe the old timeline.
	c.Cycles = 9000
	if !d.Live() {
		t.Fatal("deadline unexpectedly disarmed")
	}
	if err := c.LoadSnapshot(path); err != nil {
		t.Fatal(err)
	}
	if got := c.periodicHooks[h.idx].next; got != 1100 {
		t.Fatalf("hook next = %d, want 1100", got)
	}
	if c.periodicNext != 1100 {
		t.Fatalf("periodicNext = %d, want 1100", c.periodicNext)
	}
	if d.Live() {
		t.Fatal("deadline survived a restore")
	}
	if c.deadlineNext != noPeriodic {
		t.Fatalf("deadlineNext = %d, want noPeriodic", c.deadlineNext)
	}
}
