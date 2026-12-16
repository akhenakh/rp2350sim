package rp2350

import (
	"encoding/binary"
	"fmt"
	"log/slog"
)

// Minimal USB Mass Storage Bulk-Only Transport host. It runs after the
// configuration descriptor is parsed and exercises the device's SCSI layer
// with TEST UNIT READY, INQUIRY, READ CAPACITY and a one-block READ(10),
// probing LUN 0 and then LUN 1 so dual-LUN firmware is distinguishable.
const (
	mscCBWSignature = 0x43425355
	mscCSWSignature = 0x53425355
)

const (
	mscPhaseNeedCBW = iota
	mscPhaseWaitResp
	mscPhaseDone
)

type usbMSCCmd struct {
	lun     byte
	kind    string
	cdb     []byte
	dataIn  bool
	dataLen uint32
}

type usbMSC struct {
	active   bool
	done     bool
	reported bool
	inEP     int
	outEP    int

	phase   int
	maxLun  int
	cmds    []usbMSCCmd
	idx     int
	tag     uint32
	cbw     []byte
	data    []byte
	csw     []byte
	wait    int
	maxWait int

	inquiry    []string
	blockCount [2]uint32
	blockSize  [2]uint16
	readOK     [2]bool
	lunOK      [2]bool
}

func mscCDB(opcode byte, lun byte, dataLen uint32, lba uint32) []byte {
	cdb := make([]byte, 10)
	cdb[0] = opcode
	switch opcode {
	case 0x12: // INQUIRY
		cdb[4] = byte(dataLen)
	case 0x25: // READ CAPACITY(10)
	case 0x28: // READ(10)
		cdb[2] = byte(lba >> 24)
		cdb[3] = byte(lba >> 16)
		cdb[4] = byte(lba >> 8)
		cdb[5] = byte(lba)
		cdb[7] = 0
		cdb[8] = 1 // one block
	}
	_ = lun
	return cdb
}

func mscCommands(lun byte) []usbMSCCmd {
	return []usbMSCCmd{
		{lun: lun, kind: "tur", cdb: []byte{0x00, 0, 0, 0, 0, 0}, dataIn: false, dataLen: 0},
		{lun: lun, kind: "inquiry", cdb: mscCDB(0x12, lun, 36, 0), dataIn: true, dataLen: 36},
		{lun: lun, kind: "capacity", cdb: mscCDB(0x25, lun, 8, 0), dataIn: true, dataLen: 8},
		{lun: lun, kind: "read10", cdb: mscCDB(0x28, lun, 512, 0), dataIn: true, dataLen: 512},
	}
}

func (u *usbBlock) startMSC(c *Chip) {
	u.msc = usbMSC{
		active:  true,
		inEP:    u.mscIn,
		outEP:   u.mscOut,
		maxLun:  u.mscMaxLun,
		cmds:    mscCommands(0),
		phase:   mscPhaseNeedCBW,
		maxWait: 1_500_000,
	}
	c.Logger.Debug("usb msc start", slog.Int("in_ep", u.mscIn), slog.Int("out_ep", u.mscOut))
	u.mscStep(c)
}

func (u *usbBlock) resetMSC() {
	u.msc = usbMSC{}
}

func (u *usbBlock) mscStep(c *Chip) {
	m := &u.msc
	if !m.active || m.done {
		return
	}
	switch m.phase {
	case mscPhaseNeedCBW:
		if m.idx >= len(m.cmds) {
			u.finishMSC(c)
			return
		}
		cmd := m.cmds[m.idx]
		m.tag++
		cbw := make([]byte, 31)
		binary.LittleEndian.PutUint32(cbw[0:], mscCBWSignature)
		binary.LittleEndian.PutUint32(cbw[4:], m.tag)
		binary.LittleEndian.PutUint32(cbw[8:], cmd.dataLen)
		if cmd.dataIn {
			cbw[12] = 0x80
		}
		cbw[13] = cmd.lun & 0x0f
		cbw[14] = byte(len(cmd.cdb))
		copy(cbw[15:], cmd.cdb)
		if !u.epOutReady(m.outEP) {
			return
		}
		if !u.sendOUT(m.outEP, cbw) {
			return
		}
		m.cbw = cbw
		m.data = m.data[:0]
		m.csw = m.csw[:0]
		m.wait = 0
		m.phase = mscPhaseWaitResp
	case mscPhaseWaitResp:
		m.wait++
		if m.wait > m.maxWait {
			c.Logger.Warn("usb msc timeout", slog.Int("lun", int(m.cmds[m.idx].lun)), slog.String("cmd", m.cmds[m.idx].kind))
			u.finishMSC(c)
		}
	}
}

func (u *usbBlock) mscHandleIN(c *Chip, data []byte) {
	m := &u.msc
	if !m.active || m.done || m.phase != mscPhaseWaitResp {
		return
	}
	cmd := m.cmds[m.idx]
	if cmd.dataLen > 0 {
		if len(m.data) < int(cmd.dataLen) {
			need := int(cmd.dataLen) - len(m.data)
			m.data = append(m.data, data[:min(len(data), need)]...)
			if len(m.data) >= int(cmd.dataLen) {
				// Remaining bytes in this packet, if any, would be CSW; the
				// device normally sends the CSW in a separate transfer.
				if len(data) > need {
					m.csw = append(m.csw, data[need:]...)
				}
			}
			if len(m.data) < int(cmd.dataLen) {
				return
			}
		} else {
			m.csw = append(m.csw, data...)
		}
	} else {
		m.csw = append(m.csw, data...)
	}
	if len(m.csw) >= 13 {
		u.completeMSCCommand(c)
	}
}

func (u *usbBlock) completeMSCCommand(c *Chip) {
	m := &u.msc
	cmd := m.cmds[m.idx]
	csw := m.csw[:13]
	sig := binary.LittleEndian.Uint32(csw[0:])
	tag := binary.LittleEndian.Uint32(csw[4:])
	status := csw[12]
	ok := sig == mscCSWSignature && tag == m.tag && status == 0
	c.Logger.Debug("usb msc command",
		slog.Int("lun", int(cmd.lun)), slog.String("cmd", cmd.kind),
		slog.Bool("ok", ok), slog.Int("status", int(status)), slog.Int("data", len(m.data)))
	if ok {
		switch cmd.kind {
		case "tur":
			m.lunOK[cmd.lun] = true
		case "inquiry":
			if len(m.data) >= 36 {
				vendor := string(m.data[8:16])
				product := string(m.data[16:32])
				rev := string(m.data[32:36])
				m.inquiry = append(m.inquiry, fmt.Sprintf("%s%s%s", vendor, product, rev))
			}
		case "capacity":
			if len(m.data) >= 8 && cmd.lun < 2 {
				last := binary.BigEndian.Uint32(m.data[0:4])
				bs := binary.BigEndian.Uint32(m.data[4:8])
				m.blockCount[cmd.lun] = last + 1
				if bs <= 0xFFFF {
					m.blockSize[cmd.lun] = uint16(bs)
				}
			}
		case "read10":
			if len(m.data) >= 512 && m.data[510] == 0x55 && m.data[511] == 0xAA && cmd.lun < 2 {
				m.readOK[cmd.lun] = true
			}
		}
	}
	if cmd.lun == 1 && !ok {
		// LUN 1 is optional: stop the probe if it rejects the command.
		m.done = true
		m.phase = mscPhaseDone
		u.finishMSC(c)
		return
	}
	m.idx++
	if m.idx == len(mscCommands(0)) && m.maxLun >= 1 {
		// GET_MAX_LUN reported a second LUN.
		m.cmds = append(m.cmds, mscCommands(1)...)
	}
	m.phase = mscPhaseNeedCBW
	u.mscStep(c)
}

func (u *usbBlock) finishMSC(c *Chip) {
	m := &u.msc
	if m.reported {
		return
	}
	m.done = true
	m.phase = mscPhaseDone
	m.reported = true
	attrs := []any{
		slog.Bool("lun0", m.lunOK[0]),
		slog.Uint64("blocks0", uint64(m.blockCount[0])),
		slog.Int("block_size0", int(m.blockSize[0])),
		slog.Bool("read0", m.readOK[0]),
		slog.Bool("lun1", m.lunOK[1]),
		slog.Uint64("blocks1", uint64(m.blockCount[1])),
		slog.Int("block_size1", int(m.blockSize[1])),
		slog.Bool("read1", m.readOK[1]),
	}
	if len(m.inquiry) > 0 {
		attrs = append(attrs, slog.Any("inquiry", m.inquiry))
	}
	c.Logger.Info("usb msc", attrs...)
}
