package devices

import (
	"bytes"
	"testing"

	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

const (
	nrfTestCS  = 17
	nrfTestCE  = 20
	nrfTestIRQ = 21
)

func nrfRunUS(c *rp2350.Chip, us uint64) {
	c.Run(us * uint64(rp2350.CyclesPerMicrosecond))
}

func nrfWrite(n *NRF24, reg byte, data ...byte) {
	n.Select()
	n.Transfer(nrfCmdWRegister | reg)
	for _, b := range data {
		n.Transfer(b)
	}
	n.csRise()
}

func nrfRead(n *NRF24, reg byte, count int) []byte {
	n.Select()
	n.Transfer(nrfCmdRRegister | reg)
	out := make([]byte, count)
	for i := range out {
		out[i] = n.Transfer(nrfCmdNop)
	}
	n.csRise()
	return out
}

func nrfWritePayload(n *NRF24, data []byte) {
	n.Select()
	n.Transfer(nrfCmdWTxPayload)
	for _, b := range data {
		n.Transfer(b)
	}
	n.csRise()
}

func nrfReadPayload(n *NRF24, count int) []byte {
	n.Select()
	n.Transfer(nrfCmdRRxPayload)
	out := make([]byte, count)
	for i := range out {
		out[i] = n.Transfer(nrfCmdNop)
	}
	n.csRise()
	return out
}

func newTestNRF24() (*rp2350.Chip, *NRF24) {
	c := rp2350.New()
	c.ContinueAfterHalt = true
	n := NewNRF24(c, NRF24Config{
		CS: nrfTestCS, CE: nrfTestCE, IRQ: nrfTestIRQ,
		Channel: 76, ACK: true,
		Address: []byte{0xE7, 0xE7, 0xE7, 0xE7, 0xE7},
	})
	return c, n
}

// nrfConfigureRX powers the radio up in RX mode on pipe 0 with an 8-byte static
// payload and waits for the PLL settle deadline to fire.
func nrfConfigureRX(c *rp2350.Chip, n *NRF24) {
	nrfWrite(n, nrfRegSetupAW, 0x03)
	nrfWrite(n, nrfRegENAA, 0x01)
	nrfWrite(n, nrfRegENRXADDR, 0x01)
	nrfWrite(n, nrfRegRXPW0, 8)
	nrfWrite(n, nrfRegConfig, nrfCfgPwrUp|nrfCfgPrimRX|nrfCfgCRCO)
	n.Select()
	n.Transfer(nrfCmdFlushRx)
	n.csRise()
	n.ceEdge(true)
	nrfRunUS(c, 2000)
}

func nrfConfigureTX(c *rp2350.Chip, n *NRF24) {
	nrfWrite(n, nrfRegSetupAW, 0x03)
	nrfWrite(n, nrfRegENAA, 0x01)
	nrfWrite(n, nrfRegENRXADDR, 0x01)
	nrfWrite(n, nrfRegRXPW0, 8)
	nrfWrite(n, nrfRegSetupRetr, 0x01) // ARD 250 us, 1 retry
	nrfWrite(n, nrfRegConfig, nrfCfgPwrUp|nrfCfgCRCO)
	n.ceEdge(false)
	nrfRunUS(c, 2000)
}

func TestNRF24Defaults(t *testing.T) {
	_, n := newTestNRF24()
	if got := nrfRead(n, nrfRegConfig, 1)[0]; got != 0x08 {
		t.Fatalf("CONFIG = %#02x", got)
	}
	if got := nrfRead(n, nrfRegENAA, 1)[0]; got != 0x3F {
		t.Fatalf("EN_AA = %#02x", got)
	}
	if got := nrfRead(n, nrfRegSetupAW, 1)[0]; got != 0x03 {
		t.Fatalf("SETUP_AW = %#02x", got)
	}
	if got := nrfRead(n, nrfRegRFCh, 1)[0]; got != 76 {
		t.Fatalf("RF_CH = %d", got)
	}
	addr := nrfRead(n, nrfRegTXAddr, 5)
	if !bytes.Equal(addr, []byte{0xE7, 0xE7, 0xE7, 0xE7, 0xE7}) {
		t.Fatalf("TX_ADDR = % X", addr)
	}
	if got := nrfRead(n, nrfRegFIFOStatus, 1)[0]; got&nrfFifoRxEmpty == 0 || got&nrfFifoTxEmpty == 0 {
		t.Fatalf("FIFO_STATUS = %#02x", got)
	}
}

func TestNRF24ReceiveAndW1C(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureRX(c, n)
	if !n.Inject(0, []byte("hello")) {
		t.Fatal("inject rejected")
	}
	if got := nrfRead(n, nrfRegStatus, 1)[0]; got&nrfStatusRxDR == 0 {
		t.Fatalf("RX_DR clear: %#02x", got)
	}
	if c.Pins.Level(nrfTestIRQ) {
		t.Fatal("IRQ not asserted")
	}
	if got := nrfRead(n, nrfRegFIFOStatus, 1)[0]; got&nrfFifoRxEmpty != 0 {
		t.Fatalf("RX FIFO empty: %#02x", got)
	}
	if got := nrfReadPayload(n, 8); !bytes.Equal(got, []byte("hello\x00\x00\x00")) {
		t.Fatalf("payload = % X", got)
	}
	nrfWrite(n, nrfRegStatus, nrfStatusRxDR)
	if got := nrfRead(n, nrfRegStatus, 1)[0]; got&nrfStatusRxDR != 0 {
		t.Fatalf("RX_DR not cleared: %#02x", got)
	}
	if !c.Pins.Level(nrfTestIRQ) {
		t.Fatal("IRQ still asserted")
	}
}

func TestNRF24FIFODepth(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureRX(c, n)
	for i := range 4 {
		n.Inject(0, []byte{byte(i), 1, 2, 3})
	}
	if n.Counters().RX != 3 {
		t.Fatalf("accepted = %d", n.Counters().RX)
	}
	if n.Counters().Dropped != 1 {
		t.Fatalf("dropped = %d", n.Counters().Dropped)
	}
	if got := nrfRead(n, nrfRegStatus, 1)[0]; (got>>1)&0x07 != 0 {
		t.Fatalf("RX_P_NO = %d", (got>>1)&0x07)
	}
	_ = nrfReadPayload(n, 8)
	if got := nrfRead(n, nrfRegStatus, 1)[0]; (got>>1)&0x07 != 0 {
		t.Fatalf("next RX_P_NO = %d", (got>>1)&0x07)
	}
}

func TestNRF24TransmitACK(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureTX(c, n)
	nrfWritePayload(n, []byte{1, 2, 3, 4, 5, 6, 7, 8})
	n.ceEdge(true)
	nrfRunUS(c, 3000)
	n.ceEdge(false)

	if got := nrfRead(n, nrfRegStatus, 1)[0]; got&nrfStatusTxDS == 0 {
		t.Fatalf("TX_DS clear: %#02x", got)
	}
	if n.Counters().TX != 1 || n.Counters().Failed != 0 {
		t.Fatalf("counters = %+v", n.Counters())
	}
	if got := nrfRead(n, nrfRegFIFOStatus, 1)[0]; got&nrfFifoTxEmpty == 0 {
		t.Fatalf("TX FIFO not empty: %#02x", got)
	}
}

func TestNRF24TransmitMaxRT(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureTX(c, n)
	n.SetACK(false, nil)
	nrfWritePayload(n, []byte{1, 2, 3, 4, 5, 6, 7, 8})
	n.ceEdge(true)
	nrfRunUS(c, 10_000)

	if got := nrfRead(n, nrfRegStatus, 1)[0]; got&nrfStatusMaxRT == 0 {
		t.Fatalf("MAX_RT clear: %#02x", got)
	}
	if n.Counters().Failed != 1 || n.Counters().TX != 0 {
		t.Fatalf("counters = %+v", n.Counters())
	}
	obs := nrfRead(n, nrfRegObserveTX, 1)[0]
	if obs&0x0F != 1 {
		t.Fatalf("ARC_CNT = %d", obs&0x0F)
	}
	if got := nrfRead(n, nrfRegFIFOStatus, 1)[0]; got&nrfFifoTxEmpty != 0 {
		t.Fatalf("failed packet removed: %#02x", got)
	}
}

func TestNRF24ACKRequiresMatchingPipeZero(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureTX(c, n)
	nrfWrite(n, nrfRegRXAddrP0, 0xC2, 0xC2, 0xC2, 0xC2, 0xC2)
	nrfWritePayload(n, []byte{1, 2, 3, 4, 5, 6, 7, 8})
	n.ceEdge(true)
	nrfRunUS(c, 10_000)

	if n.Counters().Failed != 1 || n.Counters().TX != 0 {
		t.Fatalf("address mismatch did not fail: %+v", n.Counters())
	}
}

func TestNRF24OneShotPulse(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureTX(c, n)
	nrfWritePayload(n, []byte{9, 9, 9})
	n.ceEdge(true)
	nrfRunUS(c, 15)
	n.ceEdge(false)
	nrfRunUS(c, 3000)

	if n.Counters().TX != 1 {
		t.Fatalf("one-shot transmit lost: %+v", n.Counters())
	}
}

func TestNRF24ACKPayloadAndDynamicWidth(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureTX(c, n)
	n.Select()
	n.Transfer(nrfCmdActivate)
	n.Transfer(nrfActivateMagic)
	n.csRise()
	nrfWrite(n, nrfRegFeature, nrfFeatDPL|nrfFeatAckPay)
	nrfWrite(n, nrfRegDYNPD, 0x01)
	nrfWrite(n, nrfRegRXPW0, 0)
	nrfWritePayload(n, []byte{1, 2, 3})
	n.SetACK(true, []byte{0xAA, 0xBB})
	n.ceEdge(true)
	nrfRunUS(c, 4000)

	if n.Counters().RX != 1 {
		t.Fatalf("ACK payload not delivered: %+v", n.Counters())
	}
	if got := nrfRead(n, nrfRegStatus, 1)[0]; got&nrfStatusRxDR == 0 {
		t.Fatalf("RX_DR clear: %#02x", got)
	}
	if got := nrfRead(n, 0x60, 1)[0]; got != 2 {
		t.Fatalf("R_RX_PL_WID = %d", got)
	}
	if got := nrfReadPayload(n, 2); !bytes.Equal(got, []byte{0xAA, 0xBB}) {
		t.Fatalf("ACK payload = % X", got)
	}
}

func TestNRF24InjectRequiresRXMode(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureRX(c, n)
	n.ceEdge(false)
	if n.Inject(0, []byte{1, 2}) {
		t.Fatal("inject accepted with CE low")
	}
	if n.Counters().Dropped != 1 {
		t.Fatalf("dropped = %d", n.Counters().Dropped)
	}
}

func TestNRF24ResetRestoresDefaults(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureRX(c, n)
	n.Inject(0, []byte{1, 2, 3})
	nrfWrite(n, nrfRegRFCh, 10)
	c.Reset()
	if got := nrfRead(n, nrfRegRFCh, 1)[0]; got != 76 {
		t.Fatalf("RF_CH after reset = %d", got)
	}
	if n.Counters().RX != 0 {
		t.Fatalf("counters survived reset: %+v", n.Counters())
	}
	if !c.Pins.Level(nrfTestIRQ) {
		t.Fatal("IRQ low after reset")
	}
}

func nrfWritePayloadNoAck(n *NRF24, data []byte) {
	n.Select()
	n.Transfer(nrfCmdWTxPayloadNoAck)
	for _, b := range data {
		n.Transfer(b)
	}
	n.csRise()
}

func nrfWriteACKPayload(n *NRF24, pipe int, data []byte) {
	n.Select()
	n.Transfer(nrfCmdWAckPayload | byte(pipe))
	for _, b := range data {
		n.Transfer(b)
	}
	n.csRise()
}

func nrfActivateFeatures(n *NRF24, feature byte) {
	n.Select()
	n.Transfer(nrfCmdActivate)
	n.Transfer(nrfActivateMagic)
	n.csRise()
	nrfWrite(n, nrfRegFeature, feature)
}

func TestNRF24ConfigBitLayout(t *testing.T) {
	_, n := newTestNRF24()
	nrfWrite(n, nrfRegConfig, 0x02)
	if !n.powered() || n.primRX() {
		t.Fatalf("PWR_UP=0x02 did not power up: %#02x", n.regs[nrfRegConfig])
	}
	nrfWrite(n, nrfRegConfig, 0x03)
	if !n.powered() || !n.primRX() {
		t.Fatalf("PWR_UP|PRIM_RX=0x03 did not enter RX: %#02x", n.regs[nrfRegConfig])
	}
}

func TestNRF24TxPayloadNoAck(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureTX(c, n)
	nrfActivateFeatures(n, nrfFeatDynACK)
	n.SetACK(false, nil)
	nrfWritePayloadNoAck(n, []byte{1, 2, 3})
	n.ceEdge(true)
	nrfRunUS(c, 3000)

	if n.Counters().TX != 1 || n.Counters().Failed != 0 {
		t.Fatalf("no-ACK packet was retried: %+v", n.Counters())
	}
	if got := nrfRead(n, nrfRegStatus, 1)[0]; got&nrfStatusTxDS == 0 {
		t.Fatalf("TX_DS clear: %#02x", got)
	}
}

func TestNRF24UnavailableNoAckCommandIsDiscarded(t *testing.T) {
	_, n := newTestNRF24()
	// Without ACTIVATE the command is unavailable; the following bytes must
	// not be decoded as W_REGISTER|CONFIG.
	n.Select()
	n.Transfer(nrfCmdWTxPayloadNoAck)
	n.Transfer(nrfCmdWRegister | nrfRegConfig)
	n.Transfer(0x03)
	n.csRise()
	if got := nrfRead(n, nrfRegConfig, 1)[0]; got != 0x08 {
		t.Fatalf("discarded payload changed CONFIG: %#02x", got)
	}
	if len(n.txFIFO) != 0 {
		t.Fatalf("discarded payload queued: %d", len(n.txFIFO))
	}
}

func TestNRF24ReuseTxPl(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureTX(c, n)
	nrfWritePayload(n, []byte{1, 2, 3})
	n.Select()
	n.Transfer(nrfCmdReuseTxPl)
	n.csRise()
	n.ceEdge(true)
	nrfRunUS(c, 500)
	n.ceEdge(false)

	if n.Counters().TX == 0 {
		t.Fatalf("reuse transmit lost: %+v", n.Counters())
	}
	if len(n.txFIFO) != 1 {
		t.Fatalf("REUSE_TX_PL popped the payload: %d", len(n.txFIFO))
	}
	if got := nrfRead(n, nrfRegFIFOStatus, 1)[0]; got&nrfFifoTxReuse == 0 {
		t.Fatalf("TX_REUSE cleared by CE low: %#02x", got)
	}
	// A new payload write ends reuse and queues a second packet.
	nrfWritePayload(n, []byte{4, 5, 6})
	if got := nrfRead(n, nrfRegFIFOStatus, 1)[0]; got&nrfFifoTxReuse != 0 {
		t.Fatalf("TX_REUSE survived W_TX_PAYLOAD: %#02x", got)
	}
}

func TestNRF24CEWhileTxInFlight(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureTX(c, n)
	n.SetACKDelay(uint64(150_000)) // 1 ms ACK latency
	nrfWritePayload(n, []byte{1, 2, 3})
	n.ceEdge(true)
	nrfRunUS(c, 500)
	n.ceEdge(false)
	n.ceEdge(true) // must not cancel the in-flight transfer
	nrfRunUS(c, 5000)

	if n.Counters().TX != 1 || n.Counters().Failed != 0 {
		t.Fatalf("CE edge cancelled TX: %+v", n.Counters())
	}
}

func TestNRF24PowerUpWhileCEHigh(t *testing.T) {
	c, n := newTestNRF24()
	nrfWrite(n, nrfRegSetupAW, 0x03)
	nrfWrite(n, nrfRegENAA, 0x01)
	nrfWrite(n, nrfRegENRXADDR, 0x01)
	nrfWrite(n, nrfRegRXPW0, 8)
	n.ceEdge(true)
	nrfWrite(n, nrfRegConfig, nrfCfgPwrUp|nrfCfgPrimRX|nrfCfgEnCRC)
	nrfRunUS(c, 2000)
	if !n.Inject(0, []byte{1, 2, 3}) {
		t.Fatalf("power-up with CE high did not enter RX: %+v", n.Counters())
	}
}

func TestNRF24PayloadWrittenWhileCEHigh(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureTX(c, n)
	n.ceEdge(true)
	nrfRunUS(c, 2000)
	nrfWritePayload(n, []byte{1, 2, 3})
	nrfRunUS(c, 3000)
	if n.Counters().TX != 1 {
		t.Fatalf("payload written with CE high was not transmitted: %+v", n.Counters())
	}
}

func TestNRF24ReceiverACKPayloadIsConsumed(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureRX(c, n)
	nrfActivateFeatures(n, nrfFeatAckPay)
	nrfWriteACKPayload(n, 0, []byte{0xAA, 0xBB})
	n.Inject(0, []byte{1, 2, 3})
	cnt := n.Counters()
	if cnt.ACKSent != 1 || !bytes.Equal(cnt.LastACK, []byte{0xAA, 0xBB}) {
		t.Fatalf("ACK payload not sent: %+v", cnt)
	}
	if cnt.RX != 1 {
		t.Fatalf("RX packet lost: %+v", cnt)
	}
	if len(n.ackTX[0]) != 0 {
		t.Fatalf("ACK payload queue not consumed: %d", len(n.ackTX[0]))
	}
}

func TestNRF24DriverConfigReceive(t *testing.T) {
	c, n := newTestNRF24()
	nrfWrite(n, nrfRegSetupAW, 0x03)
	nrfWrite(n, nrfRegENAA, 0x01)
	nrfWrite(n, nrfRegENRXADDR, 0x01)
	nrfWrite(n, nrfRegRXPW0, 8)
	nrfWrite(n, nrfRegConfig, 0x0F) // EN_CRC|CRCO|PWR_UP|PRIM_RX
	n.ceEdge(true)
	nrfRunUS(c, 2000)
	if !n.Inject(0, []byte{1, 2, 3}) {
		t.Fatalf("inject dropped: mode=%s config=%#02x ce=%v rxActive=%d", n.modeString(), n.regs[nrfRegConfig], n.ceLevel, n.rxActive)
	}
}

func TestNRF24ClearLogKeepsCounters(t *testing.T) {
	c, n := newTestNRF24()
	nrfConfigureRX(c, n)
	n.Inject(0, []byte{1, 2, 3})
	if len(n.Info().Log) == 0 {
		t.Fatal("no log entries")
	}
	n.ClearLog()
	if len(n.Info().Log) != 0 {
		t.Fatalf("log survived ClearLog")
	}
	if n.Counters().RX != 1 {
		t.Fatalf("counters reset: %+v", n.Counters())
	}
}
