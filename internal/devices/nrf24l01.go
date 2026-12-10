package devices

import (
	"bytes"
	"encoding/hex"
	"fmt"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// nRF24L01+ register addresses.
const (
	nrfRegConfig     = 0x00
	nrfRegENAA       = 0x01
	nrfRegENRXADDR   = 0x02
	nrfRegSetupAW    = 0x03
	nrfRegSetupRetr  = 0x04
	nrfRegRFCh       = 0x05
	nrfRegRFSetup    = 0x06
	nrfRegStatus     = 0x07
	nrfRegObserveTX  = 0x08
	nrfRegRPD        = 0x09
	nrfRegRXAddrP0   = 0x0A
	nrfRegRXAddrP5   = 0x0F
	nrfRegTXAddr     = 0x10
	nrfRegRXPW0      = 0x11
	nrfRegRXPW5      = 0x16
	nrfRegFIFOStatus = 0x17
	nrfRegDYNPD      = 0x1C
	nrfRegFeature    = 0x1D
	nrfRegCount      = 0x1E
)

// SPI commands.
const (
	nrfCmdRRegister       = 0x00
	nrfCmdWRegister       = 0x20
	nrfCmdRRxPayload      = 0x61
	nrfCmdWTxPayload      = 0xA0
	nrfCmdFlushTx         = 0xE1
	nrfCmdFlushRx         = 0xE2
	nrfCmdReuseTxPl       = 0xE3
	nrfCmdActivate        = 0x50
	nrfCmdRRxPlWid        = 0x60
	nrfCmdWAckPayload     = 0xA8
	nrfCmdWTxPayloadNoAck = 0xB0
	nrfCmdNop             = 0xFF
	nrfActivateMagic      = 0x73
)

// STATUS bits.
const (
	nrfStatusTxFull = 0x01
	nrfStatusMaxRT  = 0x10
	nrfStatusTxDS   = 0x20
	nrfStatusRxDR   = 0x40
	nrfStatusFlags  = nrfStatusMaxRT | nrfStatusTxDS | nrfStatusRxDR
)

// CONFIG bits.
const (
	nrfCfgMaskRxDR = 0x40
	nrfCfgMaskTxDS = 0x20
	nrfCfgMaskMax  = 0x10
	nrfCfgEnCRC    = 0x08
	nrfCfgCRCO     = 0x04
	nrfCfgPwrUp    = 0x02
	nrfCfgPrimRX   = 0x01
)

// FEATURE bits.
const (
	nrfFeatDynACK = 0x01
	nrfFeatAckPay = 0x02
	nrfFeatDPL    = 0x04
)

// FIFO_STATUS bits.
const (
	nrfFifoRxEmpty = 0x01
	nrfFifoRxFull  = 0x02
	nrfFifoTxEmpty = 0x10
	nrfFifoTxFull  = 0x20
	nrfFifoTxReuse = 0x40
)

const (
	nrfFifoDepth  = 3
	nrfMaxPayload = 32

	// Timing from the product specification. The chip is clocked at 150 MHz.
	nrfPowerUpCycles   = 225_000 // 1.5 ms power-down to standby
	nrfStandbyCycles   = 19_500  // 130 us standby to RX/TX
	nrfARDStepCycles   = 37_500  // 250 us auto-retransmit delay step
	nrfCEOneShotCycles = 1_500   // 10 us minimum CE pulse
	nrfTXGapCycles     = 1_500   // gap between queued TX packets
)

type nrfSPIState int

const (
	nrfIdle nrfSPIState = iota
	nrfRegRead
	nrfRegWrite
	nrfTxPayload
	nrfRxPayload
	nrfRxWidth
	nrfAckPayload
	nrfActivate
	nrfDiscard
)

type nrfTXPacket struct {
	data  []byte
	noAck bool
}

type nrfRXPacket struct {
	pipe int
	data []byte
}

// NRF24Packet is one entry in the radio log.
type NRF24Packet struct {
	Time    uint64 `json:"time"`
	Dir     string `json:"dir"`
	Pipe    int    `json:"pipe"`
	Payload []byte `json:"payload"`
	Status  byte   `json:"status"`
}

// NRF24Counters is the scripted view of the radio.
type NRF24Counters struct {
	TX         uint64 `json:"tx"`
	RX         uint64 `json:"rx"`
	Failed     uint64 `json:"failed"`
	Dropped    uint64 `json:"dropped"`
	LastTX     []byte `json:"last_tx"`
	LastRX     []byte `json:"last_rx"`
	ACK        bool   `json:"ack"`
	ACKPayload []byte `json:"ack_payload"`
	ACKSent    uint64 `json:"ack_sent"`
	LastACK    []byte `json:"last_ack"`
	Mode       string `json:"mode"`
	Channel    int    `json:"channel"`
}

// NRF24Info is the UI/MCP snapshot of the radio.
type NRF24Info struct {
	Mode        string        `json:"mode"`
	Channel     int           `json:"channel"`
	DataRate    string        `json:"data_rate"`
	AddressSize int           `json:"address_size"`
	TXAddress   string        `json:"tx_address"`
	RXAddresses [6]string     `json:"rx_addresses"`
	Config      byte          `json:"config"`
	ENAA        byte          `json:"en_aa"`
	ENRXADDR    byte          `json:"en_rxaddr"`
	Status      byte          `json:"status"`
	FIFOStatus  byte          `json:"fifo_status"`
	DYNPD       byte          `json:"dynpd"`
	FEATURE     byte          `json:"feature"`
	ARD         int           `json:"ard_us"`
	ARC         int           `json:"arc"`
	TXFIFO      int           `json:"tx_fifo"`
	RXFIFO      int           `json:"rx_fifo"`
	TXCount     uint64        `json:"tx_count"`
	RXCount     uint64        `json:"rx_count"`
	Failed      uint64        `json:"failed"`
	Dropped     uint64        `json:"dropped"`
	LastTX      []byte        `json:"last_tx"`
	LastRX      []byte        `json:"last_rx"`
	LastACK     []byte        `json:"last_ack"`
	ACK         bool          `json:"ack"`
	ACKSent     uint64        `json:"ack_sent"`
	Log         []NRF24Packet `json:"log"`
}

// NRF24Config wires one nRF24L01+ to the chip. Channel < 0 leaves the register
// at its reset value. Address is the optional peer address filter; an empty
// slice accepts every destination address.
type NRF24Config struct {
	CS      int
	CE      int
	IRQ     int
	Channel int
	ACK     bool
	Address []byte
}

// NRF24 models an nRF24L01+ transceiver on SPI plus its CE and IRQ pins. The
// radio "air" is a scripted peer: Inject places a packet on the air and ACK
// controls whether the peer acknowledges transmissions (optionally with an ACK
// payload). Register behaviour follows the nRF24L01+ product specification;
// RF propagation, PA/LNA gain and channel scanning are not modelled.
type NRF24 struct {
	chip *rp2350.Chip
	cs   int
	ce   int
	irq  int

	regs   [nrfRegCount]byte
	rxAddr [6][5]byte
	txAddr [5]byte

	spiState nrfSPIState
	reg      byte
	regIdx   int
	wrBuf    []byte
	ackPipe  int
	readBuf  []byte
	readIdx  int
	wrNoAck  bool

	txFIFO []nrfTXPacket
	rxFIFO []nrfRXPacket
	ackTX  [6][][]byte

	activated bool
	txReuse   bool
	ceLevel   bool
	ceAt      uint64
	txBusy    bool

	readyAt  uint64
	rxActive uint64
	pending  func()
	deadline *rp2350.Deadline

	defACK      bool
	defChannel  int
	peerACK     bool
	peerPayload []byte
	peerAddr    []byte
	ackDelay    uint64

	retries   int
	arcCount  int
	plos      int
	lastTX    []byte
	lastRX    []byte
	lastACK   []byte
	ackSent   uint64
	dropped   uint64
	txCount   uint64
	rxCount   uint64
	failCount uint64

	log []NRF24Packet
}

// NewNRF24 attaches a radio to the chip. Listeners observe CS and CE; IRQ is
// driven active low. The model resets with the chip.
func NewNRF24(c *rp2350.Chip, cfg NRF24Config) *NRF24 {
	n := &NRF24{
		chip:     c,
		cs:       cfg.CS,
		ce:       cfg.CE,
		irq:      cfg.IRQ,
		defACK:   cfg.ACK,
		peerACK:  cfg.ACK,
		peerAddr: append([]byte(nil), cfg.Address...),
	}
	n.defChannel = 0x02
	if cfg.Channel >= 0 {
		n.defChannel = cfg.Channel & 0x7F
	}
	n.deadline = c.AddDeadline(n.onDeadline)
	n.reset()
	c.Pins.AddMaskChangeListener(1<<uint(n.cs)|1<<uint(n.ce), func(pin int, level bool) {
		switch pin {
		case n.cs:
			if !level {
				n.Select()
			} else {
				n.csRise()
			}
		case n.ce:
			n.ceEdge(level)
		}
	})
	c.AddResetHook(n.reset)
	n.updateIRQ()
	return n
}

// reset restores the register file, FIFOs and radio state. The peer address
// filter survives; the ACK default is reapplied.
func (n *NRF24) reset() {
	clear(n.regs[:])
	clear(n.rxAddr[:])

	n.regs[nrfRegConfig] = 0x08
	n.regs[nrfRegENAA] = 0x3F
	n.regs[nrfRegENRXADDR] = 0x03
	n.regs[nrfRegSetupAW] = 0x03
	n.regs[nrfRegSetupRetr] = 0x03
	n.regs[nrfRegRFCh] = byte(n.defChannel) & 0x7F
	n.regs[nrfRegRFSetup] = 0x0F
	n.regs[nrfRegFIFOStatus] = nrfFifoTxEmpty | nrfFifoRxEmpty

	for i := range 5 {
		n.rxAddr[0][i] = 0xE7
		n.rxAddr[1][i] = 0xC2
		n.txAddr[i] = 0xE7
	}
	for i := 2; i < 6; i++ {
		n.rxAddr[i][0] = byte(0xC0 + i)
	}

	n.spiState = nrfIdle
	n.reg = 0
	n.regIdx = 0
	n.wrBuf = n.wrBuf[:0]
	n.readBuf = nil
	n.readIdx = 0
	n.wrNoAck = false
	n.txFIFO = nil
	n.rxFIFO = nil
	for i := range n.ackTX {
		n.ackTX[i] = nil
	}
	n.activated = false
	n.txReuse = false
	n.ceLevel = false
	n.ceAt = 0
	n.txBusy = false
	n.readyAt = 0
	n.rxActive = 0
	n.pending = nil
	if n.deadline != nil {
		n.deadline.Cancel()
	}
	n.peerACK = n.defACK
	n.peerPayload = nil
	n.ackDelay = 0
	n.retries = 0
	n.arcCount = 0
	n.plos = 0
	n.lastTX = nil
	n.lastRX = nil
	n.lastACK = nil
	n.ackSent = 0
	n.dropped = 0
	n.txCount = 0
	n.rxCount = 0
	n.failCount = 0
	n.log = nil
	n.updateIRQ()
}

// Select starts a new SPI transaction (CS falling).
func (n *NRF24) Select() {
	n.spiState = nrfIdle
	n.regIdx = 0
	n.wrBuf = n.wrBuf[:0]
	n.readBuf = nil
	n.readIdx = 0
	n.wrNoAck = false
}

// csRise finalizes a payload write when the host releases chip select.
func (n *NRF24) csRise() {
	startTX := false
	switch n.spiState {
	case nrfTxPayload:
		if len(n.wrBuf) > 0 {
			if len(n.txFIFO) >= nrfFifoDepth {
				n.logPacket("tx_full", 0, n.wrBuf, n.statusValue())
			} else {
				n.txFIFO = append(n.txFIFO, nrfTXPacket{
					data:  append([]byte(nil), n.wrBuf...),
					noAck: n.wrNoAck,
				})
				startTX = true
			}
		}
	case nrfAckPayload:
		if len(n.wrBuf) > 0 && n.ackPipe >= 0 && n.ackPipe < 6 && len(n.ackTX[n.ackPipe]) < nrfFifoDepth {
			n.ackTX[n.ackPipe] = append(n.ackTX[n.ackPipe], append([]byte(nil), n.wrBuf...))
		}
	}
	n.spiState = nrfIdle
	n.wrBuf = n.wrBuf[:0]
	n.wrNoAck = false
	// With CE already high in PTX, a payload written to an idle FIFO starts
	// transmitting without another CE edge.
	if startTX && !n.primRX() && n.ceLevel && n.powered() &&
		!n.txBusy && n.pending == nil && n.chip.Cycles >= n.readyAt {
		n.startTX()
	}
}

// Transfer clocks one SPI byte.
func (n *NRF24) Transfer(tx byte) byte {
	if n.spiState == nrfIdle {
		status := n.statusValue()
		n.beginCommand(tx)
		return status
	}
	switch n.spiState {
	case nrfRegRead:
		v := n.readRegByte(n.reg, n.regIdx)
		n.regIdx++
		return v
	case nrfRegWrite:
		n.writeRegByte(n.reg, n.regIdx, tx)
		n.regIdx++
		return 0xFF
	case nrfTxPayload:
		if len(n.wrBuf) < nrfMaxPayload {
			n.wrBuf = append(n.wrBuf, tx)
		}
		return 0xFF
	case nrfAckPayload:
		if len(n.wrBuf) < nrfMaxPayload {
			n.wrBuf = append(n.wrBuf, tx)
		}
		return 0xFF
	case nrfRxPayload:
		var v byte
		if n.readIdx < len(n.readBuf) {
			v = n.readBuf[n.readIdx]
		}
		n.readIdx++
		return v
	case nrfRxWidth:
		n.spiState = nrfIdle
		if len(n.rxFIFO) == 0 {
			return 0
		}
		return byte(len(n.rxFIFO[0].data))
	case nrfActivate:
		n.spiState = nrfIdle
		n.activated = tx == nrfActivateMagic
		return 0xFF
	case nrfDiscard:
		return 0xFF
	}
	return 0xFF
}

func (n *NRF24) beginCommand(cmd byte) {
	switch {
	case cmd&0xE0 == nrfCmdRRegister:
		n.reg = cmd & 0x1F
		n.regIdx = 0
		n.spiState = nrfRegRead
	case cmd&0xE0 == nrfCmdWRegister:
		n.reg = cmd & 0x1F
		n.regIdx = 0
		n.spiState = nrfRegWrite
	case cmd == nrfCmdRRxPayload:
		if len(n.rxFIFO) > 0 {
			n.readBuf = n.rxFIFO[0].data
			n.rxFIFO = n.rxFIFO[1:]
		} else {
			n.readBuf = nil
		}
		n.readIdx = 0
		n.spiState = nrfRxPayload
	case cmd == nrfCmdRRxPlWid:
		n.spiState = nrfRxWidth
	case cmd == nrfCmdWTxPayload:
		n.wrNoAck = false
		n.txReuse = false
		n.wrBuf = n.wrBuf[:0]
		n.spiState = nrfTxPayload
	case cmd == nrfCmdWTxPayloadNoAck:
		if n.activated && n.regs[nrfRegFeature]&nrfFeatDynACK != 0 {
			n.wrNoAck = true
			n.txReuse = false
			n.wrBuf = n.wrBuf[:0]
			n.spiState = nrfTxPayload
		} else {
			// The command is unavailable until ACTIVATE/EN_DYN_ACK; consume
			// the following bytes so they are not decoded as commands.
			n.spiState = nrfDiscard
		}
	case cmd&0xF8 == nrfCmdWAckPayload:
		pipe := int(cmd & 0x07)
		if n.activated && n.regs[nrfRegFeature]&nrfFeatAckPay != 0 && pipe < 6 {
			n.ackPipe = pipe
			n.wrBuf = n.wrBuf[:0]
			n.spiState = nrfAckPayload
		} else {
			n.spiState = nrfDiscard
		}
	case cmd == nrfCmdFlushTx:
		n.txFIFO = nil
		n.txReuse = false
		n.txBusy = false
	case cmd == nrfCmdFlushRx:
		n.rxFIFO = nil
	case cmd == nrfCmdReuseTxPl:
		if len(n.txFIFO) > 0 {
			n.txReuse = true
		}
	case cmd == nrfCmdActivate:
		n.spiState = nrfActivate
	case cmd == nrfCmdNop:
	}
}

func (n *NRF24) readRegByte(reg byte, idx int) byte {
	switch {
	case reg == nrfRegStatus:
		return n.statusValue()
	case reg == nrfRegObserveTX:
		return byte((n.plos&0x0F)<<4 | n.arcCount&0x0F)
	case reg == nrfRegRPD:
		return 0
	case reg == nrfRegRXAddrP0:
		return n.addrByte(n.rxAddr[0], idx)
	case reg == nrfRegRXAddrP0+1:
		return n.addrByte(n.rxAddr[1], idx)
	case reg > nrfRegRXAddrP0+1 && reg <= nrfRegRXAddrP5:
		pipe := int(reg - nrfRegRXAddrP0)
		if idx == 0 {
			return n.rxAddr[pipe][0]
		}
		return n.addrByte(n.rxAddr[1], idx)
	case reg == nrfRegTXAddr:
		return n.addrByte(n.txAddr, idx)
	case reg == nrfRegFIFOStatus:
		return n.fifoStatus()
	case reg >= nrfRegCount:
		return 0
	}
	if idx > 0 {
		return 0
	}
	return n.regs[reg]
}

func (n *NRF24) writeRegByte(reg byte, idx int, v byte) {
	switch {
	case reg == nrfRegStatus:
		if idx == 0 {
			n.regs[nrfRegStatus] &^= v & nrfStatusFlags
			n.updateIRQ()
		}
		return
	case reg == nrfRegFIFOStatus || reg == nrfRegObserveTX || reg == nrfRegRPD:
		return
	case reg == nrfRegRXAddrP0:
		if idx < 5 {
			n.rxAddr[0][idx] = v
		}
		return
	case reg == nrfRegRXAddrP0+1:
		if idx < 5 {
			n.rxAddr[1][idx] = v
		}
		return
	case reg > nrfRegRXAddrP0+1 && reg <= nrfRegRXAddrP5:
		if idx == 0 {
			n.rxAddr[int(reg-nrfRegRXAddrP0)][0] = v
		}
		return
	case reg == nrfRegTXAddr:
		if idx < 5 {
			n.txAddr[idx] = v
		}
		return
	case reg >= nrfRegCount:
		return
	}
	if idx > 0 {
		return
	}
	switch reg {
	case nrfRegConfig:
		old := n.regs[nrfRegConfig]
		n.regs[reg] = v
		if v&nrfCfgPwrUp != 0 && old&nrfCfgPwrUp == 0 {
			n.readyAt = n.chip.Cycles + nrfPowerUpCycles
			if n.ceLevel {
				n.schedule(max(n.chip.Cycles+nrfStandbyCycles, n.readyAt), n.enter)
			}
		}
		if v&nrfCfgPwrUp == 0 {
			n.readyAt = 0
			n.rxActive = 0
			n.txBusy = false
			n.pending = nil
			if n.deadline != nil {
				n.deadline.Cancel()
			}
		}
		n.updateIRQ()
	case nrfRegENAA, nrfRegENRXADDR, nrfRegDYNPD:
		n.regs[reg] = v & 0x3F
	case nrfRegSetupAW:
		n.regs[reg] = v & 0x03
	case nrfRegRFCh:
		n.regs[reg] = v & 0x7F
	case nrfRegRFSetup:
		n.regs[reg] = v
	case nrfRegRXPW0, nrfRegRXPW0 + 1, nrfRegRXPW0 + 2, nrfRegRXPW0 + 3, nrfRegRXPW0 + 4, nrfRegRXPW5:
		n.regs[reg] = min(v, nrfMaxPayload)
	case nrfRegFeature:
		if n.activated {
			n.regs[reg] = v & 0x07
		}
	default:
		n.regs[reg] = v
	}
}

func (n *NRF24) addrByte(a [5]byte, idx int) byte {
	if idx < 5 {
		return a[idx]
	}
	return 0
}

func (n *NRF24) statusValue() byte {
	v := n.regs[nrfRegStatus] & nrfStatusFlags
	if len(n.txFIFO) >= nrfFifoDepth {
		v |= nrfStatusTxFull
	}
	if len(n.rxFIFO) > 0 {
		v |= byte(n.rxFIFO[0].pipe&0x07) << 1
	} else {
		v |= 0x0E
	}
	return v
}

func (n *NRF24) fifoStatus() byte {
	var v byte
	if len(n.rxFIFO) == 0 {
		v |= nrfFifoRxEmpty
	}
	if len(n.rxFIFO) >= nrfFifoDepth {
		v |= nrfFifoRxFull
	}
	if len(n.txFIFO) == 0 {
		v |= nrfFifoTxEmpty
	}
	if len(n.txFIFO) >= nrfFifoDepth {
		v |= nrfFifoTxFull
	}
	if n.txReuse {
		v |= nrfFifoTxReuse
	}
	return v
}

func (n *NRF24) updateIRQ() {
	if n.irq < 0 {
		return
	}
	mask := byte(0)
	if n.regs[nrfRegConfig]&nrfCfgMaskRxDR != 0 {
		mask |= nrfStatusRxDR
	}
	if n.regs[nrfRegConfig]&nrfCfgMaskTxDS != 0 {
		mask |= nrfStatusTxDS
	}
	if n.regs[nrfRegConfig]&nrfCfgMaskMax != 0 {
		mask |= nrfStatusMaxRT
	}
	asserted := n.regs[nrfRegStatus]&nrfStatusFlags&^mask != 0
	n.chip.Pins.SetExternal(n.irq, !asserted)
}

func (n *NRF24) powered() bool { return n.regs[nrfRegConfig]&nrfCfgPwrUp != 0 }
func (n *NRF24) primRX() bool  { return n.regs[nrfRegConfig]&nrfCfgPrimRX != 0 }

func (n *NRF24) aw() int {
	switch n.regs[nrfRegSetupAW] & 0x03 {
	case 1:
		return 3
	case 2:
		return 4
	case 3:
		return 5
	}
	// 00 is illegal; the reset value is 5 bytes.
	return 5
}

func (n *NRF24) pipeAddr(pipe int) []byte {
	w := n.aw()
	a := make([]byte, w)
	if pipe <= 1 {
		copy(a, n.rxAddr[pipe][:w])
		return a
	}
	a[0] = n.rxAddr[pipe][0]
	copy(a[1:], n.rxAddr[1][1:w])
	return a
}

func (n *NRF24) addrEqual(a, b [5]byte) bool {
	w := n.aw()
	return bytes.Equal(a[:w], b[:w])
}

func (n *NRF24) ceEdge(level bool) {
	n.ceLevel = level
	if !level {
		n.rxActive = 0
		// A CE pulse shorter than 10 us is ignored. In RX mode the PLL
		// settle is also abandoned; a TX one-shot latched by a long enough
		// pulse completes even after CE falls.
		if n.chip.Cycles-n.ceAt < nrfCEOneShotCycles || n.primRX() {
			n.pending = nil
			if n.deadline != nil {
				n.deadline.Cancel()
			}
		}
		return
	}
	n.ceAt = n.chip.Cycles
	if !n.powered() || n.txBusy {
		return
	}
	at := max(n.chip.Cycles+nrfStandbyCycles, n.readyAt)
	n.schedule(at, n.enter)
}

func (n *NRF24) enter() {
	if !n.powered() {
		return
	}
	if n.primRX() {
		if n.ceLevel {
			n.rxActive = n.chip.Cycles
		}
		return
	}
	if n.currentTX() != nil {
		n.startTX()
	}
}

func (n *NRF24) schedule(at uint64, fn func()) {
	n.pending = fn
	n.deadline.Schedule(at)
}

func (n *NRF24) onDeadline() {
	f := n.pending
	n.pending = nil
	if f != nil {
		f()
	}
}

func (n *NRF24) currentTX() *nrfTXPacket {
	if len(n.txFIFO) > 0 {
		return &n.txFIFO[0]
	}
	if n.txReuse && len(n.lastTX) > 0 {
		return &nrfTXPacket{data: n.lastTX}
	}
	return nil
}

func (n *NRF24) startTX() {
	pkt := n.currentTX()
	if pkt == nil {
		return
	}
	n.txBusy = true
	n.retries = 0
	n.arcCount = 0
	n.sendOnce(pkt)
}

func (n *NRF24) sendOnce(pkt *nrfTXPacket) {
	n.logPacket("tx", 0, pkt.data, n.statusValue())
	n.schedule(n.chip.Cycles+n.airtime(len(pkt.data)), func() { n.airDone(pkt) })
}

func (n *NRF24) airDone(pkt *nrfTXPacket) {
	if !n.txBusy {
		return
	}
	if n.autoAck(pkt) && n.ackPipeMatch() && n.peerAccepts() {
		delay := n.ackDelay
		if delay == 0 {
			delay = rp2350.CyclesPerMicrosecond * 10
		}
		n.schedule(n.chip.Cycles+delay, func() { n.txSuccess(pkt, true) })
		return
	}
	if n.autoAck(pkt) && n.retries < n.arc() {
		n.retries++
		n.arcCount = n.retries
		n.logPacket("retry", 0, pkt.data, n.statusValue())
		n.schedule(n.chip.Cycles+n.ard(), func() { n.sendOnce(pkt) })
		return
	}
	if n.autoAck(pkt) {
		n.txFailed(pkt)
		return
	}
	n.txSuccess(pkt, false)
}

func (n *NRF24) txSuccess(pkt *nrfTXPacket, acked bool) {
	n.txBusy = false
	n.regs[nrfRegStatus] |= nrfStatusTxDS
	n.txCount++
	n.lastTX = append([]byte(nil), pkt.data...)
	if acked && n.regs[nrfRegFeature]&nrfFeatAckPay != 0 && len(n.peerPayload) > 0 {
		n.deliverRX(0, n.peerPayload, false)
	}
	if len(n.txFIFO) > 0 && !n.txReuse {
		n.txFIFO = n.txFIFO[1:]
	}
	n.logPacket("tx_ds", 0, pkt.data, n.statusValue())
	n.updateIRQ()
	if n.ceLevel && n.currentTX() != nil {
		n.schedule(n.chip.Cycles+nrfTXGapCycles, n.startTX)
	}
}

func (n *NRF24) txFailed(pkt *nrfTXPacket) {
	n.txBusy = false
	n.regs[nrfRegStatus] |= nrfStatusMaxRT
	n.plos = min(n.plos+1, 15)
	n.failCount++
	n.logPacket("max_rt", 0, pkt.data, n.statusValue())
	n.updateIRQ()
}

func (n *NRF24) autoAck(pkt *nrfTXPacket) bool {
	return !pkt.noAck && n.regs[nrfRegENAA]&0x01 != 0
}

// ackPipeMatch reports whether the ACK can be received: Enhanced ShockBurst
// expects it on pipe 0, whose address must equal TX_ADDR.
func (n *NRF24) ackPipeMatch() bool {
	return n.addrEqual(n.txAddr, n.rxAddr[0])
}

func (n *NRF24) peerAccepts() bool {
	if !n.peerACK {
		return false
	}
	if len(n.peerAddr) == 0 {
		return true
	}
	w := n.aw()
	if len(n.peerAddr) != w {
		return false
	}
	return bytes.Equal(n.peerAddr, n.txAddr[:w])
}

func (n *NRF24) ard() uint64 {
	return (uint64(n.regs[nrfRegSetupRetr]>>4) + 1) * nrfARDStepCycles
}

func (n *NRF24) arc() int { return int(n.regs[nrfRegSetupRetr] & 0x0F) }

func (n *NRF24) airtime(payload int) uint64 {
	usPerByte := uint64(8)
	switch {
	case n.regs[nrfRegRFSetup]&0x20 != 0:
		usPerByte = 32
	case n.regs[nrfRegRFSetup]&0x08 != 0:
		usPerByte = 4
	}
	crc := 0
	if n.regs[nrfRegConfig]&nrfCfgEnCRC != 0 {
		crc = 1
		if n.regs[nrfRegConfig]&nrfCfgCRCO != 0 {
			crc = 2
		}
	}
	overhead := 1 + n.aw() + 1 + payload + crc
	return uint64(overhead) * usPerByte * rp2350.CyclesPerMicrosecond
}

// Inject puts a packet on the air for the receiver. It returns false when the
// radio is not listening; the packet is lost exactly like a real miss.
func (n *NRF24) Inject(pipe int, payload []byte) bool {
	if pipe < 0 || pipe > 5 {
		return false
	}
	if !n.powered() || !n.primRX() || !n.ceLevel || n.rxActive == 0 || n.chip.Cycles < n.rxActive {
		n.dropped++
		n.logPacket("drop", pipe, payload, n.statusValue())
		return false
	}
	return n.deliverRX(pipe, payload, true)
}

func (n *NRF24) deliverRX(pipe int, payload []byte, fromAir bool) bool {
	if n.regs[nrfRegENRXADDR]&(1<<uint(pipe)) == 0 {
		n.dropped++
		n.logPacket("drop", pipe, payload, n.statusValue())
		return false
	}
	dynamic := n.regs[nrfRegFeature]&nrfFeatDPL != 0 && n.regs[nrfRegDYNPD]&(1<<uint(pipe)) != 0
	data := append([]byte(nil), payload...)
	if dynamic {
		if len(data) == 0 || len(data) > nrfMaxPayload {
			n.dropped++
			n.logPacket("drop", pipe, payload, n.statusValue())
			return false
		}
	} else {
		w := int(n.regs[nrfRegRXPW0+pipe])
		if w == 0 {
			n.dropped++
			n.logPacket("drop", pipe, payload, n.statusValue())
			return false
		}
		if len(data) < w {
			data = append(data, make([]byte, w-len(data))...)
		} else {
			data = data[:w]
		}
	}
	if len(n.rxFIFO) >= nrfFifoDepth {
		n.dropped++
		n.logPacket("rx_full", pipe, data, n.statusValue())
		return false
	}
	// A receiver with auto-ACK and EN_ACK_PAY sends the queued payload with
	// the ACK. The scripted peer has no receive state, so record it in the log
	// and expose the counter; do not do this for an ACK payload we received.
	if fromAir && n.regs[nrfRegENAA]&(1<<uint(pipe)) != 0 {
		if q := n.ackTX[pipe]; len(q) > 0 {
			n.ackTX[pipe] = q[1:]
			n.ackSent++
			n.lastACK = append([]byte(nil), q[0]...)
			n.logPacket("ack_tx", pipe, q[0], n.statusValue())
		}
	}
	n.rxFIFO = append(n.rxFIFO, nrfRXPacket{pipe: pipe, data: data})
	n.regs[nrfRegStatus] |= nrfStatusRxDR
	n.rxCount++
	n.lastRX = append([]byte(nil), data...)
	n.logPacket("rx", pipe, data, n.statusValue())
	n.updateIRQ()
	return true
}

// SetACK configures the scripted peer. A nil payload clears the ACK payload;
// a non-empty payload is attached to the next ACK when EN_ACK_PAY is set.
func (n *NRF24) SetACK(enabled bool, payload []byte) {
	n.peerACK = enabled
	n.peerPayload = append([]byte(nil), payload...)
}

// SetACKDelay changes the peer's acknowledgement latency. Zero uses the
// default 10 us.
func (n *NRF24) SetACKDelay(cycles uint64) { n.ackDelay = cycles }

// ClearLog drops the radio packet log. Counters and FIFO state are unchanged.
func (n *NRF24) ClearLog() {
	n.log = nil
}

// Counters returns the scripted view of the radio.
func (n *NRF24) Counters() NRF24Counters {
	return NRF24Counters{
		TX:         n.txCount,
		RX:         n.rxCount,
		Failed:     n.failCount,
		Dropped:    n.dropped,
		LastTX:     append([]byte(nil), n.lastTX...),
		LastRX:     append([]byte(nil), n.lastRX...),
		ACK:        n.peerACK,
		ACKPayload: append([]byte(nil), n.peerPayload...),
		ACKSent:    n.ackSent,
		LastACK:    append([]byte(nil), n.lastACK...),
		Mode:       n.modeString(),
		Channel:    int(n.regs[nrfRegRFCh]),
	}
}

// Info returns the register/FIFO snapshot and recent radio log.
func (n *NRF24) Info() NRF24Info {
	info := NRF24Info{
		Mode:        n.modeString(),
		Channel:     int(n.regs[nrfRegRFCh]),
		DataRate:    n.dataRateString(),
		AddressSize: n.aw(),
		TXAddress:   hex.EncodeToString(n.txAddr[:n.aw()]),
		Config:      n.regs[nrfRegConfig],
		ENAA:        n.regs[nrfRegENAA],
		ENRXADDR:    n.regs[nrfRegENRXADDR],
		Status:      n.statusValue(),
		FIFOStatus:  n.fifoStatus(),
		DYNPD:       n.regs[nrfRegDYNPD],
		FEATURE:     n.regs[nrfRegFeature],
		ARD:         int((uint64(n.regs[nrfRegSetupRetr]>>4) + 1) * 250),
		ARC:         n.arc(),
		TXFIFO:      len(n.txFIFO),
		RXFIFO:      len(n.rxFIFO),
		TXCount:     n.txCount,
		RXCount:     n.rxCount,
		Failed:      n.failCount,
		Dropped:     n.dropped,
		LastTX:      append([]byte(nil), n.lastTX...),
		LastRX:      append([]byte(nil), n.lastRX...),
		LastACK:     append([]byte(nil), n.lastACK...),
		ACK:         n.peerACK,
		ACKSent:     n.ackSent,
	}
	for i := range info.RXAddresses {
		info.RXAddresses[i] = hex.EncodeToString(n.pipeAddr(i))
	}
	limit := max(len(n.log)-200, 0)
	info.Log = append([]NRF24Packet(nil), n.log[limit:]...)
	return info
}

func (n *NRF24) dataRateString() string {
	switch {
	case n.regs[nrfRegRFSetup]&0x20 != 0:
		return "250 kbps"
	case n.regs[nrfRegRFSetup]&0x08 != 0:
		return "2 Mbps"
	}
	return "1 Mbps"
}

func (n *NRF24) modeString() string {
	switch {
	case !n.powered():
		return "power-down"
	case n.txBusy:
		return "tx"
	case n.primRX():
		if n.ceLevel && n.rxActive > 0 {
			return "rx"
		}
		return "standby"
	}
	return "standby"
}

func (n *NRF24) logPacket(dir string, pipe int, payload []byte, status byte) {
	n.log = append(n.log, NRF24Packet{
		Time:    n.chip.Cycles,
		Dir:     dir,
		Pipe:    pipe,
		Payload: append([]byte(nil), payload...),
		Status:  status,
	})
	if len(n.log) > 400 {
		n.log = n.log[len(n.log)-200:]
	}
}

// NRF24PacketText renders one radio log line for the UI and CLI.
func NRF24PacketText(p NRF24Packet) string {
	return fmt.Sprintf("%8.2f ms %-7s pipe %d  % X", float64(p.Time)/150_000, p.Dir, p.Pipe, p.Payload)
}
