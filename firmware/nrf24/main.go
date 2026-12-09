// nrf24 exchanges packets with the emulator's nRF24L01+ model: it listens on
// pipe 0, prints the injected payload, then sends one acknowledged packet and
// one packet after the scripted peer stops acknowledging.
package main

import (
	"fmt"
	"machine"
	"time"

	"github.com/akhenakh/rp2350sim/drivers/nrf24l01"
)

var (
	spi  = machine.SPI0
	csn  = machine.GPIO17
	ce   = machine.GPIO20
	irq  = machine.GPIO21
	uart = machine.UART0
)

const packetSize = 8

func main() {
	uart.Configure(machine.UARTConfig{BaudRate: 115200, TX: machine.GPIO0, RX: machine.GPIO1})
	spi.Configure(machine.SPIConfig{Frequency: 4 * machine.MHz, Mode: 0})
	csn.Configure(machine.PinConfig{Mode: machine.PinOutput})
	ce.Configure(machine.PinConfig{Mode: machine.PinOutput})
	csn.High()
	ce.Low()
	irq.Configure(machine.PinConfig{Mode: machine.PinInputPullup})

	address := []byte{0xE7, 0xE7, 0xE7, 0xE7, 0xE7}
	dev, err := nrf24l01.New(nrf24l01.Config{
		SPI: spi, CE: ce, CSN: csn, IRQ: irq,
		SPIConfig: nrf24l01.SPIConfig{
			Channel:         76,
			SenderAddress:   address,
			ListenerAddress: address,
			Sender:          false,
			Bandwidth:       nrf24l01.Bandwidth_1Mbps,
			PowerOutput:     nrf24l01.PowerOutput_0dBm,
			PackageSize:     packetSize,
			ACK:             true,
		},
	})
	if err != nil {
		fmt.Fprintf(uart, "nrf24: init %v\r\n", err)
		for {
			time.Sleep(time.Second)
		}
	}

	fmt.Fprintf(uart, "nrf24: listening\r\n")
	deadline := time.Now().Add(2 * time.Second)
	for !dev.HasData() {
		if time.Now().After(deadline) {
			fmt.Fprintf(uart, "nrf24: rx timeout\r\n")
			for {
				time.Sleep(time.Second)
			}
		}
		time.Sleep(time.Millisecond)
	}
	payload, err := dev.ReadPayload()
	if err != nil {
		fmt.Fprintf(uart, "nrf24: rx error %v\r\n", err)
	} else if len(payload) > 1 {
		fmt.Fprintf(uart, "nrf24: rx % X\r\n", payload[1:])
	} else {
		fmt.Fprintf(uart, "nrf24: rx empty\r\n")
	}

	if err := dev.SetSender(true); err != nil {
		fmt.Fprintf(uart, "nrf24: tx mode %v\r\n", err)
		for {
			time.Sleep(time.Second)
		}
	}
	if err := dev.Send([]byte("pong")); err != nil {
		fmt.Fprintf(uart, "nrf24: tx fail %v\r\n", err)
	} else {
		fmt.Fprintf(uart, "nrf24: tx ok\r\n")
	}

	// The scenario disables the peer's ACK after the first TX; this second
	// packet then exhausts the auto-retransmits and reports MAX_RT.
	time.Sleep(50 * time.Millisecond)
	if err := dev.Send([]byte("pong")); err != nil {
		fmt.Fprintf(uart, "nrf24: tx max_rt %v\r\n", err)
	} else {
		fmt.Fprintf(uart, "nrf24: tx ok\r\n")
	}
	for {
		time.Sleep(time.Second)
	}
}
