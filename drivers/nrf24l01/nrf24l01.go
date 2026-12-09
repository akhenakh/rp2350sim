// Package nrf24l01 drives an nRF24L01+ transceiver over SPI.
package nrf24l01

import (
	"errors"
	"time"
)

// SPI is the subset of machine.SPI the radio needs.
type SPI interface {
	Tx(w, r []byte) error
	Transfer(b byte) (byte, error)
}

// Pin is the subset of machine.Pin the radio needs.
type Pin interface {
	High()
	Low()
	Get() bool
}

// Registers.
const (
	CONFIG     uint8 = 0x00
	EN_AA      uint8 = 0x01
	EN_RXADDR  uint8 = 0x02
	SETUP_AW   uint8 = 0x03
	SETUP_RETR uint8 = 0x04
	RF_CH      uint8 = 0x05
	RF_SETUP   uint8 = 0x06
	STATUS     uint8 = 0x07
	OBSERVE_TX uint8 = 0x08
	RPD        uint8 = 0x09

	RX_ADDR_P0 uint8 = 0x0A
	RX_ADDR_P1 uint8 = 0x0B
	RX_ADDR_P2 uint8 = 0x0C
	RX_ADDR_P3 uint8 = 0x0D
	RX_ADDR_P4 uint8 = 0x0E
	RX_ADDR_P5 uint8 = 0x0F
	TX_ADDR    uint8 = 0x10

	RX_PW_P0 uint8 = 0x11
	RX_PW_P1 uint8 = 0x12
	RX_PW_P2 uint8 = 0x13
	RX_PW_P3 uint8 = 0x14
	RX_PW_P4 uint8 = 0x15
	RX_PW_P5 uint8 = 0x16

	FIFO_STATUS uint8 = 0x17
	DYNPD       uint8 = 0x1C
	FEATURE     uint8 = 0x1D
)

// Commands.
const (
	R_REGISTER         uint8 = 0x00
	W_REGISTER         uint8 = 0x20
	R_RX_PL_WID        uint8 = 0x60
	R_RX_PAYLOAD       uint8 = 0x61
	W_TX_PAYLOAD       uint8 = 0xA0
	W_TX_PAYLOAD_NOACK uint8 = 0xB0
	FLUSH_TX           uint8 = 0xE1
	FLUSH_RX           uint8 = 0xE2
	REUSE_TX_PL        uint8 = 0xE3
	NOP                uint8 = 0xFF
)

// STATUS bits.
const (
	STATUS_RX_DR   uint8 = 0x40
	STATUS_TX_DS   uint8 = 0x20
	STATUS_MAX_RT  uint8 = 0x10
	STATUS_TX_FULL uint8 = 0x01
)

// CONFIG bits.
const (
	CONFIG_MASK_RX_DR  uint8 = 0x40
	CONFIG_MASK_TX_DS  uint8 = 0x20
	CONFIG_MASK_MAX_RT uint8 = 0x10
	CONFIG_EN_CRC      uint8 = 0x08
	CONFIG_CRCO        uint8 = 0x04
	CONFIG_PWR_UP      uint8 = 0x02
	CONFIG_PRIM_RX     uint8 = 0x01
)

// FIFO_STATUS bits.
const (
	FIFO_RX_EMPTY uint8 = 0x01
	FIFO_RX_FULL  uint8 = 0x02
	FIFO_TX_EMPTY uint8 = 0x10
	FIFO_TX_FULL  uint8 = 0x20
)

// Bandwidth selects the on-air data rate.
type Bandwidth uint8

const (
	Bandwidth_250kbps Bandwidth = iota
	Bandwidth_1Mbps
	Bandwidth_2Mbps
)

// PowerOutput selects the PA power setting.
type PowerOutput uint8

const (
	PowerOutput_n18dBm PowerOutput = iota
	PowerOutput_n12dBm
	PowerOutput_n6dBm
	PowerOutput_0dBm
)

// SPIConfig is the radio configuration written by New.
type SPIConfig struct {
	Channel         uint8
	SenderAddress   []byte
	ListenerAddress []byte
	Sender          bool
	Bandwidth       Bandwidth
	PowerOutput     PowerOutput
	PackageSize     uint8
	ACK             bool
}

// SPIConfigDefault is a 76-channel 1 Mbps link with 32-byte packets and
// all-zero addresses.
func SPIConfigDefault() SPIConfig {
	return SPIConfig{
		Channel:         76,
		SenderAddress:   []byte{0, 0, 0, 0, 0},
		ListenerAddress: []byte{0, 0, 0, 0, 0},
		Bandwidth:       Bandwidth_1Mbps,
		PowerOutput:     PowerOutput_0dBm,
		PackageSize:     32,
	}
}

// Config wires the driver to a bus and its three pins.
type Config struct {
	SPI       SPI
	CE        Pin
	CSN       Pin
	IRQ       Pin
	SPIConfig SPIConfig
}

// Device is one nRF24L01+.
type Device struct {
	spi *spiDevice
	ce  Pin
	csn Pin
	irq Pin

	packageSize     uint8
	channel         uint8
	senderAddress   []byte
	listenerAddress []byte
	ack             bool
	sender          bool
}

type spiDevice struct {
	spi SPI
	tx  [33]byte
	rx  [33]byte
}

// New configures the radio and enters the requested role. A listener is left
// with CE high; a sender with CE low.
func New(config Config) (*Device, error) {
	if config.SPI == nil || config.CE == nil || config.CSN == nil {
		return nil, errors.New("nrf24l01: spi, ce and csn are required")
	}
	if len(config.SPIConfig.SenderAddress) != 5 || len(config.SPIConfig.ListenerAddress) != 5 {
		return nil, errors.New("nrf24l01: addresses must be 5 bytes")
	}
	size := config.SPIConfig.PackageSize
	if size == 0 {
		size = 32
	}
	if size > 32 {
		return nil, errors.New("nrf24l01: package size must be 1..32")
	}
	d := &Device{
		spi:             &spiDevice{spi: config.SPI},
		ce:              config.CE,
		csn:             config.CSN,
		irq:             config.IRQ,
		packageSize:     size,
		channel:         config.SPIConfig.Channel,
		senderAddress:   append([]byte(nil), config.SPIConfig.SenderAddress...),
		listenerAddress: append([]byte(nil), config.SPIConfig.ListenerAddress...),
		ack:             config.SPIConfig.ACK,
		sender:          config.SPIConfig.Sender,
	}
	d.ce.Low()
	d.csn.High()

	if err := d.WriteRegister(CONFIG, 0x00); err != nil {
		return nil, err
	}
	time.Sleep(10 * time.Millisecond)
	if err := d.WriteRegister(STATUS, 0x70); err != nil {
		return nil, err
	}
	if err := d.FlushTX(); err != nil {
		return nil, err
	}
	if err := d.FlushRX(); err != nil {
		return nil, err
	}
	if err := d.WriteRegister(SETUP_AW, 0x03); err != nil {
		return nil, err
	}
	if d.ack {
		if err := d.WriteRegister(EN_AA, 0x01); err != nil {
			return nil, err
		}
	} else if err := d.WriteRegister(EN_AA, 0x00); err != nil {
		return nil, err
	}
	if err := d.WriteRegister(EN_RXADDR, 0x01); err != nil {
		return nil, err
	}
	if err := d.WriteRegister(RF_SETUP, d.rfSetup(config.SPIConfig)); err != nil {
		return nil, err
	}
	if err := d.WriteRegister(RF_CH, d.channel); err != nil {
		return nil, err
	}
	if err := d.WriteRegister(RX_PW_P0, d.packageSize); err != nil {
		return nil, err
	}
	if err := d.WriteRegister(DYNPD, 0x00); err != nil {
		return nil, err
	}
	if err := d.SetSender(d.sender); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *Device) rfSetup(c SPIConfig) uint8 {
	var v uint8 = 0x06 // 0 dBm
	switch c.PowerOutput {
	case PowerOutput_n18dBm:
		v &^= 0x06
	case PowerOutput_n12dBm:
		v = (v &^ 0x06) | 0x02
	case PowerOutput_n6dBm:
		v = (v &^ 0x06) | 0x04
	}
	switch c.Bandwidth {
	case Bandwidth_250kbps:
		v |= 0x20
	case Bandwidth_2Mbps:
		v |= 0x08
	}
	return v
}

// SetSender switches role and rewrites the address and CONFIG registers.
func (d *Device) SetSender(sender bool) error {
	d.ce.Low()
	d.sender = sender
	if err := d.WriteMultiRegister(TX_ADDR, d.addressesFor(sender)); err != nil {
		return err
	}
	if err := d.WriteMultiRegister(RX_ADDR_P0, d.peerAddressesFor(sender)); err != nil {
		return err
	}
	config := CONFIG_EN_CRC | CONFIG_CRCO | CONFIG_PWR_UP
	if !sender {
		config |= CONFIG_PRIM_RX
	}
	if err := d.WriteRegister(CONFIG, config); err != nil {
		return err
	}
	time.Sleep(10 * time.Millisecond)
	if !sender {
		d.ce.High()
	}
	return nil
}

func (d *Device) addressesFor(sender bool) []byte {
	if sender {
		return d.senderAddress
	}
	return d.listenerAddress
}

func (d *Device) peerAddressesFor(sender bool) []byte {
	if sender {
		return d.listenerAddress
	}
	return d.senderAddress
}

// Enable raises CE.
func (d *Device) Enable() { d.ce.High() }

// Disable lowers CE.
func (d *Device) Disable() { d.ce.Low() }

// HasIRQ reports the active-low IRQ pin.
func (d *Device) HasIRQ() bool {
	if d.irq == nil {
		return false
	}
	return !d.irq.Get()
}

// HasData reports whether the RX FIFO is non-empty.
func (d *Device) HasData() bool {
	return d.ReadRegister(FIFO_STATUS)&FIFO_RX_EMPTY == 0
}

// ReadRegister reads one register.
func (d *Device) ReadRegister(reg uint8) uint8 {
	d.csn.Low()
	defer d.csn.High()
	_, _ = d.spi.spi.Transfer(R_REGISTER | reg)
	v, _ := d.spi.spi.Transfer(NOP)
	return v
}

// WriteRegister writes one register.
func (d *Device) WriteRegister(reg, value uint8) error {
	d.csn.Low()
	defer d.csn.High()
	tx := d.spi.tx[:2]
	tx[0] = W_REGISTER | reg
	tx[1] = value
	return d.spi.spi.Tx(tx, nil)
}

// ReadMultiRegister reads a command followed by length bytes.
func (d *Device) ReadMultiRegister(command uint8, length int) []byte {
	if length > len(d.spi.tx)-1 {
		length = len(d.spi.tx) - 1
	}
	d.csn.Low()
	defer d.csn.High()
	tx := d.spi.tx[:length+1]
	rx := d.spi.rx[:length+1]
	tx[0] = command
	for i := 1; i <= length; i++ {
		tx[i] = NOP
	}
	_ = d.spi.spi.Tx(tx, rx)
	return append([]byte(nil), rx[1:length+1]...)
}

// WriteMultiRegister writes a register and its bytes.
func (d *Device) WriteMultiRegister(reg uint8, values []byte) error {
	if len(values) > len(d.spi.tx)-1 {
		values = values[:len(d.spi.tx)-1]
	}
	d.csn.Low()
	defer d.csn.High()
	tx := d.spi.tx[:len(values)+1]
	tx[0] = W_REGISTER | reg
	copy(tx[1:], values)
	return d.spi.spi.Tx(tx, nil)
}

// FlushTX empties the TX FIFO.
func (d *Device) FlushTX() error {
	d.csn.Low()
	defer d.csn.High()
	return d.spi.spi.Tx([]byte{FLUSH_TX}, nil)
}

// FlushRX empties the RX FIFO.
func (d *Device) FlushRX() error {
	d.csn.Low()
	defer d.csn.High()
	return d.spi.spi.Tx([]byte{FLUSH_RX}, nil)
}

// WritePayload queues one TX payload (without the W_TX_PAYLOAD command).
func (d *Device) WritePayload(data []byte) error {
	if len(data) > len(d.spi.tx)-1 {
		return errors.New("nrf24l01: payload too large")
	}
	d.csn.Low()
	defer d.csn.High()
	tx := d.spi.tx[:len(data)+1]
	tx[0] = W_TX_PAYLOAD
	copy(tx[1:], data)
	return d.spi.spi.Tx(tx, nil)
}

// Send transmits data with the fixed packet framing: the first payload byte is
// the application length, followed by the data and zero padding. It blocks
// until TX_DS or MAX_RT, with a bounded wait.
func (d *Device) Send(data []byte) error {
	if len(data) > int(d.packageSize)-1 {
		return errors.New("nrf24l01: package size too big")
	}
	if d.ReadRegister(FIFO_STATUS)&FIFO_TX_FULL != 0 {
		return errors.New("nrf24l01: TX_FULL")
	}
	d.ce.Low()
	if err := d.WriteRegister(STATUS, STATUS_RX_DR|STATUS_TX_DS|STATUS_MAX_RT); err != nil {
		return err
	}
	payload := d.spi.rx[:d.packageSize]
	for i := range payload {
		payload[i] = 0
	}
	payload[0] = uint8(len(data))
	copy(payload[1:], data)
	if err := d.WritePayload(payload); err != nil {
		return err
	}
	d.ce.High()
	time.Sleep(1 * time.Millisecond)
	d.ce.Low()

	deadline := time.Now().Add(100 * time.Millisecond)
	for {
		status := d.ReadRegister(STATUS)
		if status&STATUS_TX_DS != 0 {
			_ = d.WriteRegister(STATUS, STATUS_TX_DS)
			return nil
		}
		if status&STATUS_MAX_RT != 0 {
			_ = d.WriteRegister(STATUS, STATUS_MAX_RT)
			_ = d.FlushTX()
			return errors.New("nrf24l01: MAX_RT")
		}
		if time.Now().After(deadline) {
			return errors.New("nrf24l01: TX timeout")
		}
		time.Sleep(100 * time.Microsecond)
	}
}

// ReadPayload reads one packet from the RX FIFO using the framed layout and
// returns it with the leading length byte included.
func (d *Device) ReadPayload() ([]byte, error) {
	d.ce.Low()
	defer d.ce.High()
	payload := d.ReadMultiRegister(R_RX_PAYLOAD, int(d.packageSize))
	if len(payload) < 2 {
		return nil, errors.New("nrf24l01: short RX payload")
	}
	length := int(payload[0])
	if length == 0 || length > len(payload)-1 {
		return nil, errors.New("nrf24l01: invalid RX length")
	}
	return payload[:length+1], nil
}
