package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/akhenakh/rp2350sim/internal/devices"

	. "go.hasen.dev/shirei"
	. "go.hasen.dev/shirei/widgets"
)

// nrf24ModeBits renders the mode and feature flags compactly.
func nrf24ModeBits(info devices.NRF24Info) string {
	var out []string
	if info.Status&0x40 != 0 {
		out = append(out, "RX_DR")
	}
	if info.Status&0x20 != 0 {
		out = append(out, "TX_DS")
	}
	if info.Status&0x10 != 0 {
		out = append(out, "MAX_RT")
	}
	if len(out) == 0 {
		return "—"
	}
	return strings.Join(out, " ")
}

// nrf24Text renders the radio state and packet log for Copy.
func nrf24Text(info devices.NRF24Info) string {
	var b strings.Builder
	b.WriteString("rp2350sim nRF24L01+\n")
	fmt.Fprintf(&b, "Mode: %s  Channel: %d  Rate: %s  Address: %d bytes\n",
		info.Mode, info.Channel, info.DataRate, info.AddressSize)
	fmt.Fprintf(&b, "TX_ADDR %s\n", info.TXAddress)
	for i, a := range info.RXAddresses {
		fmt.Fprintf(&b, "RX_ADDR_P%d %s\n", i, a)
	}
	fmt.Fprintf(&b, "CONFIG %#02x  EN_AA %#02x  EN_RXADDR %#02x  STATUS %#02x  FIFO %#02x\n",
		info.Config, info.ENAA, info.ENRXADDR, info.Status, info.FIFOStatus)
	fmt.Fprintf(&b, "DYNPD %#02x  FEATURE %#02x  ARD %d us  ARC %d\n",
		info.DYNPD, info.FEATURE, info.ARD, info.ARC)
	fmt.Fprintf(&b, "TX FIFO %d  RX FIFO %d  tx=%d rx=%d failed=%d dropped=%d  peer ack=%v\n\n",
		info.TXFIFO, info.RXFIFO, info.TXCount, info.RXCount, info.Failed, info.Dropped, info.ACK)
	b.WriteString("Radio log (newest first):\n")
	for _, p := range slices.Backward(info.Log) {
		fmt.Fprintf(&b, "%10.2f ms %-7s pipe %d  % X\n",
			float64(p.Time)/150_000, p.Dir, p.Pipe, p.Payload)
	}
	return b.String()
}

// nrf24Panel shows the nRF24L01+ registers, FIFO levels and radio log.
func nrf24Panel() {
	info, ok := emu.NRF24Info()
	if !ok {
		Label("No nRF24L01+ on this board.", FontSize(13), TextColor(220, 6, 68, 1))
		return
	}
	Container(Attrs(Grow(1), Expand, Gap(10), Pad4(4, 6, 4, 6)), func() {
		Container(Attrs(Row, CrossMid, Gap(10)), func() {
			Label("nRF24L01+", FontSize(16), FontWeight(700))
			Label("SPI transceiver · scripted peer", FontSize(12))
			Filler(1)
			Label(fmt.Sprintf("%d events", len(info.Log)), FontSize(12), FontWeight(600))
		})
		Container(Attrs(Row, Gap(10)), func() {
			statCard("Mode", info.Mode)
			statCard("Channel", fmt.Sprintf("%d", info.Channel))
			statCard("Rate", info.DataRate)
			statCard("Address", fmt.Sprintf("%d B", info.AddressSize))
			statCard("Peer ACK", fmt.Sprintf("%v", info.ACK))
		})
		Container(Attrs(Row, Gap(10)), func() {
			statCard("TX FIFO", fmt.Sprintf("%d", info.TXFIFO))
			statCard("RX FIFO", fmt.Sprintf("%d", info.RXFIFO))
			statCard("tx", fmt.Sprintf("%d", info.TXCount))
			statCard("rx", fmt.Sprintf("%d", info.RXCount))
			statCard("failed", fmt.Sprintf("%d", info.Failed))
			statCard("dropped", fmt.Sprintf("%d", info.Dropped))
		})
		Container(Attrs(Row, Gap(8)), func() {
			colLabel(120, "TX_ADDR "+info.TXAddress, FontSize(10), TextColor(220, 6, 68, 1))
			colLabel(180, fmt.Sprintf("STATUS %#02x  FIFO %#02x", info.Status, info.FIFOStatus), FontSize(10), TextColor(220, 6, 68, 1))
			Label("flags: "+nrf24ModeBits(info), FontSize(10), TextColor(220, 6, 68, 1))
		})
		Container(Attrs(Grow(1), Expand, Gap(6), Pad(10), Corners(8),
			Background(220, 12, 12, 1), BorderWidth(1), BorderColor(220, 8, 26, 1)), func() {
			Container(Attrs(Row, CrossMid, Gap(8)), func() {
				Label("Radio log", FontSize(12), FontWeight(700))
				Label(fmt.Sprintf("%d events", len(info.Log)), FontSize(11),
					TextColor(220, 6, 68, 1))
				Filler(1)
				if Button(NoIcon, "Copy") {
					RequestTextCopy(nrf24Text(info))
				}
				if Button(NoIcon, "Clear") {
					emu.ClearNRF24Log()
					RequestNextFrame()
				}
			})
			Container(Attrs(Row, Gap(8)), func() {
				colLabel(90, "time", FontSize(10), TextColor(220, 6, 68, 1))
				colLabel(72, "event", FontSize(10), TextColor(220, 6, 68, 1))
				colLabel(45, "pipe", FontSize(10), TextColor(220, 6, 68, 1))
				Label("payload", FontSize(10), TextColor(220, 6, 68, 1))
			})
			Container(Attrs(Grow(1), Expand, Clip, Viewport, Gap(2), Pad2(4, 6),
				Background(220, 12, 8, 1), Corners(4)), func() {
				ScrollOnInput()
				ScrollBars()
				if len(info.Log) == 0 {
					Label("waiting for traffic — use a scenario nrf24 step or the MCP nrf24_inject action",
						FontSize(12), TextColor(220, 6, 68, 1))
					return
				}
				start := max(len(info.Log)-100, 0)
				for _, p := range slices.Backward(info.Log[start:]) {
					Container(Attrs(Row, Gap(8)), func() {
						colLabel(90, fmt.Sprintf("%8.2f ms", float64(p.Time)/150_000), Fonts(Monospace...), FontSize(11))
						colLabel(72, p.Dir, FontSize(11))
						colLabel(45, fmt.Sprintf("%d", p.Pipe), Fonts(Monospace...), FontSize(11))
						Label(fmt.Sprintf("% X", p.Payload), Fonts(Monospace...), FontSize(11))
					})
				}
			})
		})
		Label("Scripted air: nrf24 steps inject packets and control ACK; RF physics, PA/LNA gain and channel scanning are not modelled.",
			FontSize(11), TextColor(220, 6, 68, 1))
	})
}
