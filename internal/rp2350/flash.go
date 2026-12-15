package rp2350

import "fmt"

// Flash is modelled as a NOR array of 16 MiB by default, or up to 32 MiB
// across QMI chip selects 0 and 1. Erased cells read 0xFF and page programming
// can only clear bits; the host image loader is allowed to write arbitrary
// bytes when it lays down a firmware image.
const flashErased = 0xFF

// ConfigureFlash sets the external flash size. The size must be a power of two
// between 8 KiB (the smallest non-zero FLASH_DEVINFO encoding) and 32 MiB. Up
// to 16 MiB maps on chip select 0 at 0x10000000; a 32 MiB part adds the upper
// 16 MiB on chip select 1 at 0x11000000, which replaces PSRAM on that chip
// select. The array is erased. Flash and PSRAM configuration should be applied
// before the first boot.
func (c *Chip) ConfigureFlash(sizeBytes uint32) error {
	if sizeBytes == 0 {
		sizeBytes = FlashSize
	}
	if sizeBytes < 8*1024 || sizeBytes > FlashMaxSize || sizeBytes&(sizeBytes-1) != 0 {
		return fmt.Errorf("flash size %d must be a power of two between 8 KiB and %d MiB", sizeBytes, FlashMaxSize>>20)
	}
	if uint32(len(c.Flash)) == sizeBytes {
		return nil
	}
	c.Flash = make([]byte, sizeBytes)
	for i := range c.Flash {
		c.Flash[i] = flashErased
	}
	c.flashWrites = 0
	c.partTable = nil
	c.partOffset, c.partSize = 0, 0
	if sizeBytes > FlashSize && c.psramSize != 0 {
		c.PSRAM = nil
		c.psramSize = 0
		c.psramLatency = 0
		c.psramCS = 0
	}
	c.invalidateCodeAll()
	if c.xip != nil {
		c.xip.invalidateAll()
	}
	c.syncPSRAMDevinfo()
	return nil
}

// LoadFlashImage replaces the whole array, for a host-provided flash backing
// file. It resets the programming counters because this is not a firmware
// update.
func (c *Chip) LoadFlashImage(data []byte) {
	for i := range c.Flash {
		c.Flash[i] = flashErased
	}
	copy(c.Flash, data)
	c.flashWrites = 0
	c.invalidateCodeAll()
}

// FlashCopy returns a snapshot of the flash array.
func (c *Chip) FlashCopy() []byte {
	out := make([]byte, len(c.Flash))
	copy(out, c.Flash)
	return out
}

// FlashWrites reports erase/program operations that changed flash contents.
// An erase of an already-erased sector does not count, so the UI and the
// runner can use the counter to decide whether a snapshot needs saving.
func (c *Chip) FlashWrites() uint64 { return c.flashWrites }

func (c *Chip) flashChanged() {
	c.flashWrites++
}

// eraseFlashRange fills a byte range with 0xFF. Offsets are relative to the
// start of flash, matching the RP2350 flash_range_erase ROM service.
func (c *Chip) eraseFlashRange(offset, count uint32) bool {
	if offset >= uint32(len(c.Flash)) || count > uint32(len(c.Flash))-offset {
		return false
	}
	changed := false
	for i := range count {
		if c.Flash[offset+i] != flashErased {
			c.Flash[offset+i] = flashErased
			changed = true
		}
	}
	if changed {
		c.flashChanged()
		c.invalidateCodeAll()
	}
	return true
}

// programFlashRange ANDs bytes into flash, the only transition real flash
// allows (1 -> 0).
func (c *Chip) programFlashRange(offset uint32, data []byte) bool {
	if offset >= uint32(len(c.Flash)) || uint32(len(data)) > uint32(len(c.Flash))-offset {
		return false
	}
	changed := false
	for i, b := range data {
		o := offset + uint32(i)
		v := c.Flash[o] & b
		if v != c.Flash[o] {
			c.Flash[o] = v
			changed = true
		}
	}
	if changed {
		c.flashChanged()
		c.invalidateCodeAll()
	}
	return true
}
