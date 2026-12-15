// Drive a PCM5102A stereo DAC over 3-wire I2S. The DAC needs no registers:
// DIN GP2, BCK GP3 and LRCK GP4, with FMT high for left-justified framing.
// The emulator decodes the same pins into the Audio tab, a WAV file, or host
// playback.
//
// The PIO program is a left-justified transmitter with an explicit PULL at
// the start of each 32-bit frame. An autopull threshold at the frame boundary
// would let the first bit of the next word slip by one BCK (the FIFO refill
// happens after the OUT), shifting every sample; pulling one cycle early
// keeps all 16 bits of each channel aligned.
package main

import (
	"machine"
	"math"

	pio "github.com/tinygo-org/pio/rp2-pio"
)

const (
	dataPin  = machine.GPIO2
	clockPin = machine.GPIO3 // BCK; LRCK is clockPin+1

	sampleRate = 44100
	toneHz     = 440
	// 100 ms at 44.1 kHz is exactly 44 cycles of 440 Hz, so the loop is
	// seamless.
	tableLen = sampleRate / 10
	blockLen = 64
	// The transmitter takes 65 PIO instructions per stereo frame: PULL, the
	// first bit, a SET, 15 loop bits, then the right channel's first bit, a
	// SET and 15 loop bits. One BCK period is two instructions except the
	// frame boundary's extra PULL cycle.
	frameCycles = 65
)

var table [tableLen]uint16

func init() {
	for i := range table {
		v := math.Sin(2 * math.Pi * toneHz * float64(i) / sampleRate)
		table[i] = uint16(int16(v * 20000))
	}
}

func main() {
	uart := machine.UART0
	uart.Configure(machine.UARTConfig{BaudRate: 115200, TX: machine.UART0_TX_PIN})
	uart.Write([]byte("pcm5102a: 440 Hz stereo at 44100 Hz\r\n"))

	sm, err := pio.PIO0.ClaimStateMachine()
	if err != nil {
		uart.Write([]byte("pcm5102a: no state machine\r\n"))
		return
	}
	asm := pio.AssemblerV0{SidesetBits: 2}
	// Side-set bit 0 is BCK, bit 1 is LRCK (high = left).
	prog := []uint16{
		asm.Pull(false, true).Side(0b10).Encode(),        // 0: pull, BCK=0, LRCK=left
		asm.Out(pio.OutDestPins, 1).Side(0b10).Encode(),  // 1: first left bit
		asm.Set(pio.SetDestX, 14).Side(0b11).Encode(),    // 2: BCK rise
		asm.Out(pio.OutDestPins, 1).Side(0b10).Encode(),  // 3: left loop
		asm.Jmp(pio.JmpXNZeroDec, 3).Side(0b11).Encode(), // 4
		asm.Out(pio.OutDestPins, 1).Side(0b00).Encode(),  // 5: first right bit
		asm.Set(pio.SetDestX, 14).Side(0b01).Encode(),    // 6: BCK rise
		asm.Out(pio.OutDestPins, 1).Side(0b00).Encode(),  // 7: right loop
		asm.Jmp(pio.JmpXNZeroDec, 7).Side(0b01).Encode(), // 8
	}
	offset, err := pio.PIO0.AddProgram(prog, -1)
	if err != nil {
		uart.Write([]byte("pcm5102a: add program failed\r\n"))
		return
	}
	cfg := asm.DefaultStateMachineConfig(offset, prog)
	cfg.SetOutPins(dataPin, 1)
	cfg.SetSidesetPins(clockPin)
	cfg.SetOutShift(false, false, 32)

	pinCfg := machine.PinConfig{Mode: pio.PIO0.PinMode()}
	dataPin.Configure(pinCfg)
	clockPin.Configure(pinCfg)
	(clockPin + 1).Configure(pinCfg)
	sm.Init(offset, cfg)
	mask := uint32(1<<dataPin) | uint32(0b11<<clockPin)
	sm.SetPindirsMasked(mask, mask)
	sm.SetPinsMasked(0, mask)

	whole, frac, err := pio.ClkDivFromFrequency(sampleRate*frameCycles, machine.CPUFrequency())
	if err != nil {
		uart.Write([]byte("pcm5102a: clock divider failed\r\n"))
		return
	}
	sm.SetClkDiv(whole, frac)
	sm.SetEnabled(true)

	data := make([]uint32, blockLen)
	idx := 0
	for {
		for i := range data {
			v := uint32(table[idx])
			data[i] = v | v<<16 // left in the high half, right in the low half
			idx++
			if idx == len(table) {
				idx = 0
			}
		}
		for _, w := range data {
			for sm.IsTxFIFOFull() {
			}
			sm.TxPut(w)
		}
	}
}
