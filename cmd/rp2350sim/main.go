// Command rp2350sim runs RP2350 firmware headlessly.
package main

import (
	"bytes"
	hexpkg "encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"image/png"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/akhenakh/rp2350sim/internal/automation"
	"github.com/akhenakh/rp2350sim/internal/coverage"
	"github.com/akhenakh/rp2350sim/internal/debug"
	"github.com/akhenakh/rp2350sim/internal/deviceplugin"
	"github.com/akhenakh/rp2350sim/internal/devices"
	"github.com/akhenakh/rp2350sim/internal/devices/ble"
	"github.com/akhenakh/rp2350sim/internal/devices/cyw43439"
	"github.com/akhenakh/rp2350sim/internal/firmware"
	"github.com/akhenakh/rp2350sim/internal/gdb"
	"github.com/akhenakh/rp2350sim/internal/hang"
	"github.com/akhenakh/rp2350sim/internal/logging"
	"github.com/akhenakh/rp2350sim/internal/m33"
	"github.com/akhenakh/rp2350sim/internal/otpfile"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// version is set by GoReleaser with -X main.version.
var version = "dev"

// snapshotSignal is set by the SIGUSR1 handler; the run loop turns it into a
// SaveSnapshot between chunks so the chip is never read mid-instruction.
var snapshotSignal atomic.Bool

// stopCPUProfile is installed when -cpuprofile starts. os.Exit skips defers,
// and the failing runs are exactly the ones worth profiling, so exit() flushes
// the profile explicitly.
var stopCPUProfile func()

// bleHCIFile is closed explicitly because exit skips deferred calls.
var bleHCIFile *os.File

// cywDevice and the capture files need the same treatment on early exits.
var (
	cywDevice   *cyw43439.Device
	cywHCIFile  *os.File
	cywPcapFile *os.File
)

// shutdown releases the radio, its capture files and the CPU profile. It is
// idempotent: exit calls it before os.Exit, and a deferred call covers the
// normal path so the radio is closed before a capture file it writes to.
func shutdown() {
	if stopCPUProfile != nil {
		stopCPUProfile()
		stopCPUProfile = nil
	}
	if cywDevice != nil {
		cywDevice.Close()
		cywDevice = nil
	}
	for _, f := range []**os.File{&cywHCIFile, &cywPcapFile} {
		if *f != nil {
			_ = (*f).Close()
			*f = nil
		}
	}
	if bleHCIFile != nil {
		_ = bleHCIFile.Close()
		bleHCIFile = nil
	}
}

func exit(code int) {
	shutdown()
	os.Exit(code)
}

// hex renders an address or register value for a log attribute.
func hex(v uint32) string { return fmt.Sprintf("%#08x", v) }

// resolveAddress accepts a hex address or an ELF symbol name.
func resolveAddress(spec string, info *debug.Info) (uint32, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return 0, nil
	}
	if info != nil {
		if addr, ok := info.Resolve(spec); ok {
			return addr, nil
		}
	}
	raw := strings.TrimPrefix(strings.TrimPrefix(spec, "0x"), "0X")
	if raw != "" {
		if v, err := strconv.ParseUint(raw, 16, 32); err == nil {
			return uint32(v), nil
		}
	}
	return 0, fmt.Errorf("%q is neither a hex address nor a known symbol", spec)
}

func newRunnerCard(c *rp2350.Chip, cs int, image, dir, format string) (*devices.SDCard, error) {
	return devices.NewSDCard(c, cs, image, dir, format)
}

// parseIPv4List parses a comma-separated list of dotted-quad addresses.
func parseIPv4List(s string) ([][4]byte, error) {
	var out [][4]byte
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		ip := net.ParseIP(part)
		v4 := ip.To4()
		if v4 == nil {
			return nil, fmt.Errorf("%q is not an IPv4 address", part)
		}
		var a [4]byte
		copy(a[:], v4)
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no addresses in %q", s)
	}
	return out, nil
}

// regAttrs describes a core's register set for break and trace records.
func regAttrs(cpu *m33.CPU) []any {
	attrs := make([]any, 0, 16)
	for i := range 13 {
		attrs = append(attrs, slog.String(fmt.Sprintf("r%d", i), hex(cpu.R[i])))
	}
	return append(attrs, slog.String("sp", hex(cpu.R[13])), slog.String("lr", hex(cpu.R[14])))
}

// stringList collects repeatable string flags such as -expect.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ",") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// expectSet matches console output against the requested strings while also
// forwarding it to stdout.
type expectSet struct {
	wants []string
	hit   []bool
	buf   []byte
	all   bool
}

func (e *expectSet) add(w string) {
	if w == "" {
		return
	}
	e.wants = append(e.wants, w)
	e.hit = append(e.hit, false)
}

func (e *expectSet) console(b []byte) {
	// A broken stdout (closed pipe) must not stop the run: the firmware keeps
	// executing and the exit code still reports the emulator's own verdict.
	_, _ = os.Stdout.Write(b)
	if e.all || len(e.wants) == 0 {
		return
	}
	e.buf = append(e.buf, b...)
	if len(e.buf) > 1<<20 {
		e.buf = append([]byte(nil), e.buf[len(e.buf)-(512<<10):]...)
	}
	for i, w := range e.wants {
		if !e.hit[i] && bytes.Contains(e.buf, []byte(w)) {
			e.hit[i] = true
		}
	}
	for _, h := range e.hit {
		if !h {
			return
		}
	}
	e.all = true
}

func (e *expectSet) missing() []string {
	var out []string
	for i, w := range e.wants {
		if !e.hit[i] {
			out = append(out, w)
		}
	}
	return out
}

func main() {
	// Registered first so it runs after the plugin and bridge cleanup defers:
	// the radio must be closed before the capture files it writes to.
	defer shutdown()
	var (
		path         = flag.String("fw", "", "firmware file (.uf2, .elf or .bin)")
		boardsPath   = flag.String("boards", "", "board YAML file for this run (default: embedded boards.yaml)")
		boardName    = flag.String("board", "", "board id to attach from -boards or the embedded list")
		listBoards   = flag.Bool("list-boards", false, "list boards and exit")
		checkBoards  = flag.String("check-boards", "", "validate a boards.yaml file and exit (use - for the embedded list)")
		boardSchema  = flag.Bool("board-schema", false, "print the boards.yaml JSON schema and exit")
		steps        = flag.Uint64("steps", 50_000_000, "maximum cycles to execute")
		secs         = flag.Float64("seconds", 0, "virtual seconds to run (overrides -steps)")
		unhandled    = flag.Bool("unhandled", false, "report unmapped peripheral accesses at exit")
		tracePins    = flag.String("trace-pins", "", "comma separated GPIO numbers to log")
		logicPins    = flag.String("logic-pins", "", "comma separated GPIOs to capture for the logic analyzer")
		logicOut     = flag.String("logic-out", "", "write the logic analyzer trace here (default: auto name)")
		vcdOut       = flag.String("vcd", "", "write the logic capture as an IEEE 1364 VCD")
		dviPNG       = flag.String("dvi-png", "", "write the last HSTX/DVI frame to this PNG")
		logicUART    = flag.String("logic-uart", "", "decode a UART pin trace: tx[,rx],baud")
		logicI2C     = flag.String("logic-i2c", "", "decode an I2C pin trace: sda,scl")
		logicSPI     = flag.String("logic-spi", "", "decode an SPI pin trace: sck,mosi[,miso[,cs]]")
		logicRate    = flag.Float64("logic-rate", 2e6, "logic analyzer sample rate in Hz")
		logicDepth   = flag.Int("logic-depth", devices.LogicDepth, "logic analyzer ring depth in samples")
		logicBoard   = flag.String("logic-board", "", "board label for the logic trace and filename")
		busTimeout   = flag.Duration("bus-timeout", time.Second, "I2C/SPI TCP bridge request timeout")
		busWait      = flag.Duration("bus-wait", 2*time.Second, "I2C/SPI TCP bridge first-client wait")
		stopOnMMIO   = flag.Bool("strict-mmio", false, "halt on the first unmapped peripheral access")
		core1        = flag.Bool("core1", true, "start core 1")
		bootsel      = flag.Bool("bootsel", false, "hold BOOTSEL/QSPI CS low (the bootrom samples it at reset)")
		quiet        = flag.Bool("quiet", false, "suppress the firmware header and final summary")
		traceN       = flag.Int("trace", 0, "trace the first N instructions")
		traceLast    = flag.Bool("trace-last", false, "dump the last 64 instructions on a fault")
		itmFlag      = flag.Bool("itm", false, "print ITM stimulus writes to stdout")
		bpStr        = flag.String("bp", "", "log a breakpoint at this address or symbol")
		watchStr     = flag.String("watch", "", "log writes to this address or symbol")
		bp2Str       = flag.String("bp2", "", "secondary breakpoint address or symbol")
		pokeStr      = flag.String("poke", "", "comma separated addr=val pokes (hex) after boot")
		sampleN      = flag.Int("sample", 0, "run in 10M cycle chunks and print the PC each time")
		msgFlag      = flag.Bool("msg", false, "at a breakpoint, decode r1 as a runtime message string")
		valStr       = flag.String("watch-val", "", "log writes of this value (hex)")
		lcdFlag      = flag.Bool("lcd", false, "attach an ST7789 display on SPI1 (RP2350-GEEK wiring)")
		lcdPNG       = flag.String("lcd-png", "", "write the LCD framebuffer to this PNG at exit")
		touchLCD2    = flag.Bool("touch-lcd2", false, "attach the RP2350-Touch-LCD-2 hardware (touch LCD, IMU, battery, microSD)")
		touchStr     = flag.String("touch", "", "inject a touch at x,y in native panel coordinates")
		touchAt      = flag.Duration("touch-at", 150*time.Millisecond, "delay before -touch is applied")
		touchHold    = flag.Duration("touch-hold", 100*time.Millisecond, "how long -touch stays down")
		sensorsOut   = flag.Bool("sensors", false, "print touch, IMU and battery state at exit")
		sdFlag       = flag.Bool("sd", false, "attach a microSD card on SPI0 CS GP23 (RP2350-GEEK wiring)")
		sdImage      = flag.String("sd-image", "", "backing image for -sd or -touch-lcd2 (default: built-in FAT16)")
		sdDir        = flag.String("sd-dir", "", "back the card with a host directory (read/write files from the host)")
		sdFormat     = flag.String("sd-format", "", "host-directory filesystem: fat16 (default) or fat32")
		otpIn        = flag.String("otp", "", "load OTP rows from this JSON file before boot")
		otpOut       = flag.String("otp-dump", "", "write programmed OTP rows to this JSON file at exit")
		flashIn      = flag.String("flash", "", "load a raw flash image and write it back (enables self-update)")
		flashOut     = flag.String("flash-out", "", "write the final raw flash image to this path")
		snapshotLoad = flag.String("snapshot-load", "", "restore a machine snapshot at startup instead of booting the firmware")
		snapshotSave = flag.String("snapshot-save", "", "write a machine snapshot to this path at exit, at -snapshot-at, or on SIGUSR1")
		snapshotAt   = flag.Duration("snapshot-at", 0, "take the -snapshot-save snapshot at this virtual time")
		psramMB      = flag.Int("psram", 0, "attach PSRAM on QMI CS1 with this size in MiB (0 disables)")
		psramLat     = flag.Int("psram-latency", 4, "extra cycles charged for each PSRAM access")
		xipLat       = flag.Int("xip-latency", rp2350.DefaultXIPLatency, "extra cycles charged for each XIP flash cache miss (0 removes the wait states)")
		psramCS      = flag.Int("psram-cs", 8, "QMI CS1 GPIO used by the PSRAM device")
		rp2350b      = flag.Bool("rp2350b", false, "model the RP2350B QFN-80 package (48 GPIOs)")
		ethFlag      = flag.Bool("eth", false, "attach a W5500 Ethernet controller on SPI0 (breadboard wiring, CS GP17)")
		w6300Flag    = flag.Bool("w6300", false, "attach a W6300 Ethernet controller on SPI0 (RP2350-POE-ETH wiring)")
		ch9120Flag   = flag.Bool("ch9120", false, "attach a CH9120 UART-Ethernet module (RP2350-ETH wiring)")
		bleFlag      = flag.Bool("ble", false, "attach the virtual CYW43 BLE controller (Pico W HCI transport)")
		cywFlag      = flag.Bool("cyw43439", false, "attach the CYW43439 gSPI radio (Pico W wiring)")
		cywRegOn     = flag.Int("cyw43439-reg-on", 23, "CYW43439 WL_REG_ON GPIO")
		cywData      = flag.Int("cyw43439-data", 24, "CYW43439 WL_D GPIO")
		cywCS        = flag.Int("cyw43439-cs", 25, "CYW43439 WL_CS GPIO")
		cywCLK       = flag.Int("cyw43439-clk", 29, "CYW43439 WL_CLK GPIO")
		cywPins      = flag.String("cyw43439-pins", "", "CYW43439 wiring preset: pico2w (GP23/24/25/29) or plusw (GP36/37/38/39)")
		cywMAC       = flag.String("cyw43439-mac", "02:11:22:33:44:55", "CYW43439 station MAC address")
		cywSSID      = flag.String("cyw43439-ssid", "", "CYW43439 virtual AP SSID (empty accepts any)")
		cywPass      = flag.String("cyw43439-password", "", "CYW43439 virtual AP passphrase")
		cywNoNet     = flag.Bool("cyw43439-no-net", false, "disable the CYW43439 DHCP/DNS/NAT data path")
		cywPcap      = flag.String("cyw43439-pcap", "", "write CYW43439 Ethernet frames to this pcapng file")
		cywNoBLE     = flag.Bool("cyw43439-no-ble", false, "disable the CYW43439 Bluetooth shared-bus model")
		cywBLEAddr   = flag.String("cyw43439-ble-addr", "C0:DE:12:34:56:78", "CYW43439 BLE peer address")
		cywBLESeed   = flag.Int64("cyw43439-ble-seed", 42, "CYW43439 BLE controller PRNG seed")
		cywBLELog    = flag.String("cyw43439-ble-log", "", "write CYW43439 HCI traffic to this pcapng file")
		bleAddr      = flag.String("ble-addr", "C0:DE:12:34:56:78", "advertised BLE peer address")
		bleHostWake  = flag.Int("ble-host-wake", 24, "CYW43 HOST_WAKE GPIO")
		bleSeed      = flag.Int64("ble-seed", 42, "BLE controller PRNG seed")
		bleHCILog    = flag.String("ble-hci-log", "", "write HCI traffic to this pcapng file")
		wsPin        = flag.Int("ws2812", -1, "decode a WS2812B strip driven on this GPIO")
		inputStr     = flag.String("input", "", "send these bytes to USB CDC and UART0 after boot")
		inputFile    = flag.String("input-file", "", "send the contents of this file at -input-at")
		inputAt      = flag.Duration("input-at", 200*time.Millisecond, "delay before -input/-input-file are sent")
		stdinFlag    = flag.Bool("stdin", false, "forward host stdin to USB CDC and UART0")
		stopExpect   = flag.Bool("stop-on-expect", false, "stop as soon as all -expect strings are seen")
		wallLimit    = flag.Duration("wall-timeout", 0, "fail after this much wall time (0 = unlimited)")
		summaryOut   = flag.String("summary-file", "", "write a JSON run summary to this path")
		profileOn    = flag.Bool("profile", false, "collect a sampled profile plus exact instruction coverage")
		profileEvery = flag.Uint64("profile-interval", 4096, "PC sampling period in cycles")
		coverageOut  = flag.String("coverage", "", "write an LCOV coverage report to this path")
		profileOut   = flag.String("profile-out", "", "write the profile report as JSON to this path")
		profileTop   = flag.Int("profile-top", 0, "log the N hottest functions at exit")
		allowHalt    = flag.Bool("allow-halt", false, "exit 0 even when a core halts")
		hangCycles   = flag.Uint64("hang-cycles", 30_000_000, "tight-loop detection threshold in cycles (0 disables)")
		noSMFusion   = flag.Bool("no-sm-fusion", false, "disable the fused scanline fast path (spike bisection switch; results identical)")
		noPollFusion = flag.Bool("no-poll-fusion", false, "disable the fused MMIO poll-loop fast path (results identical)")
		keepAfter    = flag.Bool("continue-after-halt", false, "keep peripherals running after a core halts (PIO/PWM keep driving)")
		serialTCP    = flag.String("serial-tcp", "", "bridge UARTs to TCP: uart:addr[,uart:addr] (use 127.0.0.1:0 for an automatic port)")
		cpuProfile   = flag.String("cpuprofile", "", "write a CPU profile to this path")
		peekStr      = flag.String("peek", "", "print memory at this address (hex) at exit")
		fromStr      = flag.String("trace-from", "", "start tracing when this address (hex) is reached")
		regStr       = flag.String("watch-reg", "", "log every change of this register")
		gdbAddr      = flag.String("gdb", "", "serve the GDB remote protocol on this address (e.g. 127.0.0.1:3333)")
		mcpStdio     = flag.Bool("mcp-stdio", false, "serve the MCP JSON-RPC server on stdin/stdout (firmware console goes to the MCP buffers)")
		mcpHTTP      = flag.String("mcp-http", "", "serve the MCP server over HTTP on HOST:PORT (a busy port is incremented; 127.0.0.1:0 picks a free port)")
		audioOut     = flag.String("audio-out", "", "write decoded audio to this WAV file")
		audioPlay    = flag.Bool("audio-play", false, "play the decoded capture on the host after the run")
		audioI2S     = flag.String("audio-i2s", "", "decode I2S audio on bclk,lrclk,data[,bits][,format=i2s|left]")
		audioPDM     = flag.String("audio-pdm", "", "decode PDM audio on data,clock[,decimation]")
		audioPWM     = flag.Int("audio-pwm", -1, "decode PWM/GPIO audio on this GPIO")
		audioRate    = flag.Int("audio-rate", 48000, "audio sample rate in Hz (0 = auto for I2S)")
		usbMIDI      = flag.Bool("usb-midi", false, "enable the USB-MIDI class endpoint")
		usbHID       = flag.Bool("usb-hid", false, "log decoded USB HID reports (keyboard, mouse, gamepad)")
		hidOut       = flag.String("hid-out", "", "send one host-to-device HID report after enumeration (hex)")
		midiUART     = flag.Int("midi-uart", -1, "tap this UART (0/1) as 31250-baud MIDI")
		midiMonitor  = flag.Bool("midi-monitor", false, "log parsed MIDI messages")
		midiUDP      = flag.String("midi-udp", "", "bidirectional UDP-MIDI endpoint (e.g. 127.0.0.1:5004)")
		logFormat    = flag.String("log-format", "auto", "diagnostic log format: auto, text or json")
		logLevel     = flag.String("log-level", "info", "diagnostic log level: debug, info, warn or error")
		showVer      = flag.Bool("version", false, "print the version and exit")
	)
	var expectFlag stringList
	var doFlag stringList
	var faultFlag stringList
	var trapFlag stringList
	var i2cTCPFlag, spiTCPFlag stringList
	var i2cPresetFlag, spiPresetFlag stringList
	var i2cPluginFlag, spiPluginFlag, uartPluginFlag stringList
	flag.Var(&expectFlag, "expect", "fail unless this console output appears (repeatable)")
	flag.Var(&doFlag, "do", "run one scripted action, e.g. tap:e2 or swipe:240,120->40,120 (repeatable)")
	flag.Var(&faultFlag, "fault", "inject a deterministic fault effect: pc=ADDR|SYMBOL,kind=skip|reg-zero|reg-ones|reg-bitflip|opcode-bitflip|pc-skew|fetch-skew[,nth=N][,core=0|1][,reg=r0..r14][,bit=0..31][,when=before|after][,skew=BYTES][,window=N] (repeatable)")
	flag.Var(&trapFlag, "trap", "arm a sentinel trap: pc=ADDR|SYMBOL[,core=0|1][,label=NAME] or a bare ADDR|SYMBOL (repeatable)")
	scenarioName := flag.String("scenario", "", "run a named scenario from boards.yaml")
	listScenarios := flag.Bool("list-scenarios", false, "list scripted scenarios and exit")
	flag.Var(&i2cTCPFlag, "i2c-tcp", "I2C target over TCP: bus:addr[,addr][@listen|=connect] (repeatable)")
	flag.Var(&spiTCPFlag, "spi-tcp", "SPI device over TCP: bus:cs[@listen|=connect] (repeatable)")
	flag.Var(&i2cPresetFlag, "i2c-preset", "built-in I2C device: bus:name[@addr] (repeatable)")
	flag.Var(&spiPresetFlag, "spi-preset", "built-in SPI device: bus:name@cs (repeatable)")
	flag.Var(&i2cPluginFlag, "i2c-plugin", "Lua/WASM I2C device: bus:addr=path (repeatable)")
	flag.Var(&spiPluginFlag, "spi-plugin", "Lua/WASM SPI device: bus:cs=path (repeatable)")
	flag.Var(&uartPluginFlag, "uart-plugin", "Lua/WASM UART device: uart=path (repeatable)")
	listPresets := flag.Bool("list-presets", false, "list built-in I2C/SPI device presets and exit")
	var oneWireSpecs []string
	flag.Func("onewire", "attach a DS18B20 on PIN[:TEMP_C] (repeatable)", func(v string) error {
		oneWireSpecs = append(oneWireSpecs, v)
		return nil
	})
	var dhtSpecs []string
	flag.Func("dht", "attach a DHT11/22 on PIN[:KIND[:HUM[:TEMP]]] (repeatable)", func(v string) error {
		dhtSpecs = append(dhtSpecs, v)
		return nil
	})
	var ultrasonicSpecs []string
	flag.Func("ultrasonic", "attach an HC-SR04 on TRIG:ECHO[:CM] (repeatable)", func(v string) error {
		ultrasonicSpecs = append(ultrasonicSpecs, v)
		return nil
	})
	cywHosts := map[string][]net.IP{}
	flag.Func("cyw43439-host", "CYW43439 DNS host entry NAME=IP (repeatable; repeat a name for several records)", func(v string) error {
		name, addr, ok := strings.Cut(v, "=")
		ip := net.ParseIP(addr)
		if !ok || name == "" || ip == nil {
			return fmt.Errorf("want NAME=IP, got %q", v)
		}
		cywHosts[name] = append(cywHosts[name], ip)
		return nil
	})
	cywDNSRotate := flag.Bool("cyw43439-dns-rotate", false, "rotate configured CYW43439 DNS answers per query")
	cywDNS := flag.String("cyw43439-dns", "", "CYW43439 DHCP DNS server list (comma separated; the first is the default)")
	cywNoHairpin := flag.Bool("cyw43439-no-hairpin", false, "drop CYW43439 frames sent to the AP MAC for another on-link host")
	cywNTPPassthrough := flag.Bool("cyw43439-ntp-passthrough", false, "NAT CYW43439 UDP/123 to the real server instead of answering locally")
	cywFaults := map[[4]byte]cyw43439.DNSFault{}
	flag.Func("cyw43439-dns-fault", "CYW43439 DNS fault: ADDR=drop|servfail|nxdomain|delay:DURATION (repeatable)", func(v string) error {
		addr, spec, ok := strings.Cut(v, "=")
		v4 := net.ParseIP(addr).To4()
		if !ok || v4 == nil {
			return fmt.Errorf("want ADDR=MODE, got %q", v)
		}
		var a [4]byte
		copy(a[:], v4)
		mode, value, _ := strings.Cut(spec, ":")
		fault := cyw43439.DNSFault{Mode: mode}
		switch mode {
		case "drop", "servfail", "nxdomain":
		case "delay", "":
			d, err := time.ParseDuration(value)
			if err != nil {
				return fmt.Errorf("delay fault needs a duration, got %q", spec)
			}
			fault.Mode = "delay"
			fault.Delay = d
		default:
			return fmt.Errorf("unknown DNS fault %q", mode)
		}
		cywFaults[a] = fault
		return nil
	})
	var gpsSpec string
	flag.StringVar(&gpsSpec, "gps", "", "attach an NMEA GPS on UART[:LAT:LON]")
	var canSpec string
	flag.StringVar(&canSpec, "can", "", "attach an MCP2515 on CS[:INT[:PEER_ID]]")
	var canBus int
	flag.IntVar(&canBus, "can-bus", 0, "SPI controller for -can (0 or 1)")
	var nrf24Spec string
	flag.StringVar(&nrf24Spec, "nrf24", "", "attach an nRF24L01+ on CS:CE[:IRQ]")
	var nrf24Bus int
	flag.IntVar(&nrf24Bus, "nrf24-bus", 0, "SPI controller for -nrf24 (0 or 1)")
	flag.Parse()
	if *listPresets {
		printBusPresets()
		return
	}
	if *boardSchema {
		printBoardSchema()
		return
	}
	if *checkBoards != "" {
		checkBoardFile(*checkBoards)
		return
	}
	if *listBoards {
		printBoards(*boardsPath)
		return
	}
	if *listScenarios {
		printScenarios(*boardsPath, *boardName)
		return
	}
	if *mcpStdio && *mcpHTTP != "" {
		fmt.Fprintln(os.Stderr, "-mcp-stdio and -mcp-http are mutually exclusive")
		exit(2)
	}
	if *mcpStdio && *stdinFlag {
		fmt.Fprintln(os.Stderr, "-mcp-stdio and -stdin cannot share os.Stdin")
		exit(2)
	}
	if *mcpStdio || *mcpHTTP != "" {
		runMCP(mcpConfig{
			stdio: *mcpStdio, http: *mcpHTTP,
			boards: *boardsPath, boardID: *boardName,
			firmware: *path, flashPath: *flashIn, quiet: *quiet,
		})
		return
	}
	if *snapshotAt < 0 {
		fmt.Fprintln(os.Stderr, "-snapshot-at must not be negative")
		exit(2)
	}
	if *snapshotAt > 0 && *snapshotSave == "" {
		fmt.Fprintln(os.Stderr, "-snapshot-at needs -snapshot-save")
		exit(2)
	}
	boardDef, err := selectBoard(*boardsPath, *boardName)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		exit(2)
	}
	boardMode := boardDef != nil
	flashBytes := uint32(rp2350.FlashSize)
	if boardDef != nil {
		flashBytes = boardDef.FlashSizeBytes()
	}
	ethKind := ""
	ethSPI, ethCS := 0, 17
	ch9120On := false
	chUART, chCfg0, chRST, chTCPCS := 1, 18, 19, 17
	if boardMode {
		if err := rejectDeviceFlags(flag.CommandLine, boardDef); err != nil {
			fmt.Fprintln(os.Stderr, err)
			exit(2)
		}
		b := boardDef
		if b.Package == "qfn80" {
			*rp2350b = true
		}
		if b.PSRAM != nil {
			*psramMB = b.PSRAM.SizeMB
			*psramLat = b.PSRAM.LatencyCycles()
			*psramCS = b.PSRAM.CS
		}
		if w := b.Wifi; w != nil {
			if w.Kind == "cyw43439" {
				*cywFlag = true
				*cywRegOn, *cywData, *cywCS, *cywCLK = w.RegOn, w.Data, w.CS, w.CLK
				if w.MAC != "" {
					*cywMAC = w.MAC
				}
				*cywSSID, *cywPass = w.SSID, w.Pass
				cywHosts = w.HostIPs
				cywFaults = w.DNSFaultMap
				*cywDNSRotate = w.DNSRotate
				*cywNoHairpin = w.NoHairpin
				*cywNTPPassthrough = w.NTPPassthrough
				*cywNoNet = w.NoNet
				if len(w.DNSIPs) > 0 {
					*cywDNS = joinDNS(w.DNSIPs)
				}
			} else {
				ch9120On = true
				chUART, chCfg0, chRST, chTCPCS = w.UART, w.CFG0, w.RST, w.TCPCS
			}
		}
		if e := b.Ethernet; e != nil {
			ethKind, ethSPI, ethCS = e.Kind, e.SPI, e.CS
			if ethKind == "" {
				ethKind = "w5500"
			}
			if ethKind == "ch9120" {
				ch9120On = true
				chUART, chCfg0, chRST, chTCPCS = e.UART, e.CFG0, e.RST, e.TCPCS
			}
		}
		if b.BLE != nil {
			if b.Wifi != nil && b.Wifi.Kind == "cyw43439" {
				fmt.Fprintln(os.Stderr, "board declares both wifi kind cyw43439 and ble; choose the gSPI or the symbol-hook transport")
				exit(2)
			}
			*bleFlag = true
			addr := b.BLE.Addr
			if addr == "" {
				addr = "C0:DE:12:34:56:78"
			}
			hostWake := b.BLE.HostWake
			if hostWake == 0 {
				hostWake = 24
			}
			seed := b.BLE.Seed
			if seed == 0 {
				seed = 42
			}
			*bleAddr, *bleHostWake, *bleSeed = addr, hostWake, seed
		}
		if b.WS2812 != nil {
			*wsPin = b.WS2812.Pin
		}
		if a := b.Audio; a != nil {
			switch a.Kind {
			case "i2s":
				spec := fmt.Sprintf("%d,%d,%d", a.BCLK, a.LRCLK, a.Data)
				if a.Bits > 0 {
					spec += fmt.Sprintf(",%d", a.Bits)
				} else {
					spec += ",bits=auto"
				}
				if a.Format != "" {
					spec += ",format=" + a.Format
				}
				*audioI2S = spec
			case "pdm":
				spec := fmt.Sprintf("%d,%d", a.Data, a.Clock)
				if a.Decimation > 0 {
					spec += fmt.Sprintf(",%d", a.Decimation)
				}
				*audioPDM = spec
			default:
				*audioPWM = a.Pin
			}
			*audioRate = a.Rate
		}
		if m := b.MIDI; m != nil {
			if m.Kind == "usb" {
				*usbMIDI = true
			} else {
				*midiUART = m.UART
			}
		}
		if len(b.Serial) > 0 {
			parts := make([]string, 0, len(b.Serial))
			for _, s := range b.Serial {
				listen := s.Listen
				if listen == "" {
					listen = "127.0.0.1:0"
				}
				parts = append(parts, fmt.Sprintf("%d:%s", s.UART, listen))
			}
			*serialTCP = strings.Join(parts, ",")
		}
		for _, d := range b.I2CTCP {
			listen, connect := d.Listen, d.Connect
			if listen == "" && connect == "" {
				listen = "127.0.0.1:0"
			}
			ep := "@" + listen
			if connect != "" {
				ep = "=" + connect
			}
			addrs := make([]string, len(d.Addrs))
			for i, a := range d.Addrs {
				addrs[i] = fmt.Sprintf("0x%02x", a)
			}
			i2cTCPFlag = append(i2cTCPFlag, fmt.Sprintf("%d:%s%s", d.Bus, strings.Join(addrs, ","), ep))
		}
		for _, d := range b.SPITCP {
			listen, connect := d.Listen, d.Connect
			if listen == "" && connect == "" {
				listen = "127.0.0.1:0"
			}
			ep := "@" + listen
			if connect != "" {
				ep = "=" + connect
			}
			spiTCPFlag = append(spiTCPFlag, fmt.Sprintf("%d:%d%s", d.Bus, d.CS, ep))
		}
		if l := b.Logic; l != nil && (*logicOut != "" || *logicPins != "" || *logicUART != "" || *logicI2C != "" || *logicSPI != "" || *vcdOut != "") {
			if *logicPins == "" {
				pins := b.LogicPins()
				vals := make([]string, len(pins))
				for i, p := range pins {
					vals[i] = strconv.Itoa(p)
				}
				*logicPins = strings.Join(vals, ",")
			}
			if *logicUART == "" && l.UART != nil {
				*logicUART = fmt.Sprintf("%d,%d,%d", l.UART.TX, l.UART.RX, l.UART.Baud)
			}
			if *logicI2C == "" && l.I2C != nil {
				*logicI2C = fmt.Sprintf("%d,%d", l.I2C.SDA, l.I2C.SCL)
			}
			if *logicSPI == "" && l.SPI != nil {
				*logicSPI = boardLogicSPI(l.SPI)
			}
		}
		switch {
		case *lcdPNG != "" && b.LCD == nil:
			fmt.Fprintln(os.Stderr, "-lcd-png needs an lcd in the board")
			exit(2)
		case *dviPNG != "" && !b.HSTX:
			fmt.Fprintln(os.Stderr, "-dvi-png needs hstx: true in the board")
			exit(2)
		case (*audioOut != "" || *audioPlay) && b.Audio == nil:
			fmt.Fprintln(os.Stderr, "-audio-out/-audio-play need audio in the board")
			exit(2)
		case (*cywPcap != "" || *cywBLELog != "") && (b.Wifi == nil || b.Wifi.Kind != "cyw43439"):
			fmt.Fprintln(os.Stderr, "the CYW43439 capture flags need wifi kind cyw43439 in the board")
			exit(2)
		case *bleHCILog != "" && b.BLE == nil:
			fmt.Fprintln(os.Stderr, "-ble-hci-log needs ble in the board")
			exit(2)
		case *touchStr != "" && b.Touch == nil:
			fmt.Fprintln(os.Stderr, "-touch needs touch in the board")
			exit(2)
		case (*sdDir != "" || *sdImage != "") && b.SD == nil:
			fmt.Fprintln(os.Stderr, "-sd-dir/-sd-image need sd in the board")
			exit(2)
		}
	}
	// A named preset replaces the four pin flags; they are easy to transpose
	// on boards that move the radio away from the Pico W pins.
	switch *cywPins {
	case "":
	case "pico2w":
		*cywRegOn, *cywData, *cywCS, *cywCLK = 23, 24, 25, 29
	case "plusw":
		*cywRegOn, *cywData, *cywCS, *cywCLK = 36, 37, 38, 39
	default:
		fmt.Fprintf(os.Stderr, "-cyw43439-pins: unknown preset %q (want pico2w or plusw)\n", *cywPins)
		exit(2)
	}
	explicitBudget := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "steps" || f.Name == "seconds" {
			explicitBudget = true
		}
	})
	if *showVer {
		fmt.Println("rp2350sim", version)
		return
	}
	traceFrom, err := parseOptionalHex32(*fromStr, "-trace-from")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		exit(2)
	}
	pokes, err := parsePokes(*pokeStr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		exit(2)
	}
	watchValue, err := parseOptionalHex32(*valStr, "-watch-val")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		exit(2)
	}
	peekAddr, err := parseOptionalHex32(*peekStr, "-peek")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		exit(2)
	}
	if *sdImage != "" && *sdDir != "" {
		fmt.Fprintln(os.Stderr, "-sd-image and -sd-dir are mutually exclusive")
		exit(2)
	}
	if *gdbAddr != "" && *sampleN != 0 {
		fmt.Fprintln(os.Stderr, "-gdb cannot be combined with -sample")
		exit(2)
	}
	if *midiUART < -1 || *midiUART > 1 {
		fmt.Fprintln(os.Stderr, "-midi-uart must be 0, 1 or -1")
		exit(2)
	}
	if *psramMB < 0 || *psramMB > 16 || *psramMB&(*psramMB-1) != 0 {
		fmt.Fprintln(os.Stderr, "-psram must be 0, 1, 2, 4, 8 or 16 MiB")
		exit(2)
	}
	if *psramLat < 0 {
		fmt.Fprintln(os.Stderr, "-psram-latency must not be negative")
		exit(2)
	}
	if *xipLat < 0 {
		fmt.Fprintln(os.Stderr, "-xip-latency must not be negative")
		exit(2)
	}
	if *psramCS < 0 || *psramCS > 47 {
		fmt.Fprintln(os.Stderr, "-psram-cs must be a GPIO number")
		exit(2)
	}
	logicEnabled := *logicPins != "" || *logicOut != "" || *logicUART != "" || *logicI2C != "" || *logicSPI != ""
	writeTrace := logicEnabled
	logicEnabled = logicEnabled || *vcdOut != ""
	logicLabel := *logicBoard
	if logicLabel == "" {
		if *path != "" {
			logicLabel = strings.TrimSuffix(filepath.Base(*path), filepath.Ext(*path))
		} else {
			logicLabel = "flash"
		}
	}
	var logicCap *logicCapture
	if logicEnabled {
		var logicErr error
		logicCap, logicErr = newLogicCapture(*logicPins, *logicUART, *logicI2C, *logicSPI, *logicRate, *logicDepth, logicLabel)
		if logicErr != nil {
			fmt.Fprintln(os.Stderr, "logic capture:", logicErr)
			exit(2)
		}
		if *vcdOut != "" && len(logicCap.pins) == 0 {
			fmt.Fprintln(os.Stderr, "-vcd needs -logic-pins or a -logic-uart/-logic-i2c/-logic-spi pin set")
			exit(2)
		}
	}

	format, err := logging.ParseFormat(*logFormat)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		exit(2)
	}
	level, err := logging.ParseLevel(*logLevel)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		exit(2)
	}
	log := logging.New(os.Stderr, format, level)
	// The legacy RP2350SIM_*_LOG switches select one diagnostic stream. They
	// predate -log-level, so each enabled stream gets a debug-level logger
	// instead of raising the level for every component.
	debugLog := func() *slog.Logger {
		if level <= slog.LevelDebug {
			return log
		}
		return logging.New(os.Stderr, format, slog.LevelDebug)
	}

	if *cpuProfile != "" {
		f, err := os.Create(*cpuProfile)
		if err != nil {
			log.Error("cpu profile", slog.String("path", *cpuProfile), slog.Any("err", err))
			exit(1)
		}
		if err := pprof.StartCPUProfile(f); err != nil {
			log.Error("cpu profile", slog.Any("err", err))
			exit(1)
		}
		stopCPUProfile = pprof.StopCPUProfile
	}
	if *path == "" && *flashIn == "" && *snapshotLoad == "" {
		flag.Usage()
		exit(2)
	}

	var img *firmware.Image
	fwFormat := "flash"
	if *path != "" {
		img, err = firmware.Load(*path)
		if err != nil {
			log.Error("firmware load failed", slog.String("path", *path), slog.Any("err", err))
			exit(1)
		}
		if err := img.ValidateBoot(rp2350.FlashBase, flashBytes, rp2350.SRAMBase, rp2350.SRAMSize); err != nil {
			log.Error("unsupported firmware layout", slog.String("path", *path), slog.Any("err", err))
			exit(1)
		}
		fwFormat = img.Format
		if !*quiet {
			log.Info("firmware loaded",
				slog.String("path", *path),
				slog.String("format", img.Format),
				slog.Int("segments", len(img.Segments)),
				slog.Int("bytes", img.Size()),
				slog.String("entry", hex(img.Entry)))
		}
	}

	var dbgInfo *debug.Info
	if img != nil && img.Format == "elf" {
		dbgInfo, _ = debug.Load(*path)
	}
	faultConfigs, ferr := parseFaultFlags(faultFlag, dbgInfo)
	if ferr != nil {
		log.Error("fault", slog.Any("err", ferr))
		exit(2)
	}
	if boardMode && boardDef != nil && *snapshotLoad == "" {
		boardFaults, berr := resolveBoardFaults(boardDef, dbgInfo)
		if berr != nil {
			log.Error("board fault", slog.Any("err", berr))
			exit(2)
		}
		faultConfigs = append(boardFaults, faultConfigs...)
	}
	faultPlans, ferr := buildFaultPlans(faultConfigs)
	if ferr != nil {
		log.Error("fault", slog.Any("err", ferr))
		exit(2)
	}
	trapConfigs, terr := parseTrapFlags(trapFlag, dbgInfo)
	if terr != nil {
		log.Error("trap", slog.Any("err", terr))
		exit(2)
	}
	if boardMode && boardDef != nil {
		boardTraps, berr := resolveBoardTraps(boardDef, dbgInfo)
		if berr != nil {
			log.Error("board trap", slog.Any("err", berr))
			exit(2)
		}
		trapConfigs = append(boardTraps, trapConfigs...)
	}
	if terr := validateTrapConfigs(trapConfigs); terr != nil {
		log.Error("trap", slog.Any("err", terr))
		exit(2)
	}
	c := rp2350.New()
	if err := c.ConfigureFlash(flashBytes); err != nil {
		log.Error("flash configuration", slog.Any("err", err))
		exit(2)
	}
	c.DisableSMFusion = c.DisableSMFusion || *noSMFusion
	c.DisablePollFusion = c.DisablePollFusion || *noPollFusion
	c.Logger = log
	if *rp2350b {
		c.SetPackage(rp2350.PackageQFN80)
	}
	c.ConfigurePSRAM(uint32(*psramMB)<<20, uint32(*psramLat), *psramCS)
	c.ConfigureXIP(uint32(*xipLat))
	if *psramMB > 0 && !*quiet {
		log.Info("psram attached",
			slog.Int("mib", *psramMB),
			slog.Int("cs", *psramCS),
			slog.Int("latency_cycles", *psramLat))
	}
	if *flashIn != "" {
		data, ferr := os.ReadFile(*flashIn)
		switch {
		case ferr == nil:
			if len(data) > len(c.Flash) {
				log.Error("flash image too large", slog.String("path", *flashIn), slog.Int("bytes", len(data)))
				exit(1)
			}
			c.LoadFlashImage(data)
			if !*quiet {
				log.Info("flash loaded", slog.String("path", *flashIn), slog.Int("bytes", len(data)))
			}
		case os.IsNotExist(ferr) && img != nil:
			if !*quiet {
				log.Info("flash image missing; starting erased", slog.String("path", *flashIn))
			}
		default:
			log.Error("flash load", slog.String("path", *flashIn), slog.Any("err", ferr))
			exit(1)
		}
	}
	otpSeeded := 0
	if *otpIn != "" {
		var rows []otpfile.SeedRow
		rows, err = otpfile.Load(*otpIn)
		if err != nil {
			log.Error("otp load", slog.String("path", *otpIn), slog.Any("err", err))
			exit(1)
		}
		otpSeeded = otpfile.Apply(c, rows)
		if !*quiet {
			log.Info("otp seeded", slog.String("path", *otpIn), slog.Int("rows", otpSeeded))
		}
	} else if boardMode && boardDef.OTP != nil {
		otpSeeded = applyOTPRows(c, boardDef.OTP.Seed)
		if !*quiet && otpSeeded > 0 {
			log.Info("otp seeded", slog.String("source", boardDef.OTP.Source), slog.Int("rows", otpSeeded))
		}
	}
	if os.Getenv("RP2350SIM_DCP_LOG") != "" {
		c.CPU0.DCPLog = func(format m33.DCPFormat, op m33.DCPOp, x, y, result float64) {
			log.Debug("dcp", "format", format, "op", op, "x", x, "y", y, "result", result)
		}
	}
	if os.Getenv("RP2350SIM_USB_LOG") != "" || os.Getenv("RP2350SIM_PIO_LOG") != "" {
		c.Logger = debugLog()
	}
	if img != nil {
		for _, seg := range img.Segments {
			if err := c.ValidateSegment(seg.Addr, seg.Data); err != nil {
				log.Error("firmware segment validation failed", slog.String("path", *path), slog.Any("err", err))
				exit(1)
			}
		}
		for _, seg := range img.Segments {
			if err := c.LoadSegment(seg.Addr, seg.Data); err != nil {
				log.Error("firmware segment load failed", slog.String("path", *path), slog.Any("err", err))
				exit(1)
			}
		}
	} else if *snapshotLoad == "" {
		// Booting straight from a flash image: validate the vector table the
		// same way a host-loaded firmware is validated, following a partition
		// table to the slot the bootrom would run.
		head, err := rp2350.BootVector(c.Flash)
		if err != nil {
			log.Error("unsupported flash image", slog.String("path", *flashIn), slog.Any("err", err))
			exit(1)
		}
		bootImg := &firmware.Image{Format: "flash", Segments: []firmware.Segment{{Addr: rp2350.FlashBase, Data: head}}}
		if err := bootImg.ValidateBoot(rp2350.FlashBase, flashBytes, rp2350.SRAMBase, rp2350.SRAMSize); err != nil {
			log.Error("unsupported flash image", slog.String("path", *flashIn), slog.Any("err", err))
			exit(1)
		}
	}
	var cyw *cyw43439.Device
	if *cywFlag {
		if *bleFlag {
			log.Error("-ble and -cyw43439 are mutually exclusive")
			exit(2)
		}
		mac, merr := net.ParseMAC(*cywMAC)
		if merr != nil || len(mac) != 6 {
			log.Error("cyw43439 mac", slog.String("value", *cywMAC), slog.Any("err", merr))
			exit(2)
		}
		var macArr [6]byte
		copy(macArr[:], mac)
		bleAddr, berr := net.ParseMAC(*cywBLEAddr)
		if berr != nil || len(bleAddr) != 6 {
			log.Error("cyw43439 ble address", slog.String("value", *cywBLEAddr), slog.Any("err", berr))
			exit(2)
		}
		var bleArr [6]byte
		copy(bleArr[:], bleAddr)
		if *cywBLELog != "" && !*cywNoBLE {
			f, err := os.Create(*cywBLELog)
			if err != nil {
				log.Error("cyw43439 hci log", slog.String("path", *cywBLELog), slog.Any("err", err))
				exit(1)
			}
			cywHCIFile = f
		}
		cfg := cyw43439.Config{
			Logger:   log,
			RegOn:    *cywRegOn,
			Data:     *cywData,
			CS:       *cywCS,
			CLK:      *cywCLK,
			MAC:      macArr,
			SSID:     *cywSSID,
			Password: *cywPass,
			Network:  &cyw43439.NetConfig{Hosts: cywHosts, DNSRotate: *cywDNSRotate, DNSFaults: cywFaults, NoHairpin: *cywNoHairpin, NTPPassthrough: *cywNTPPassthrough, Disable: *cywNoNet, NetLogger: log},
			BLE:      !*cywNoBLE,
			BLEAddr:  bleArr,
			BLESeed:  *cywBLESeed,
		}
		if *cywDNS != "" {
			servers, err := parseIPv4List(*cywDNS)
			if err != nil {
				log.Error("cyw43439 dns", slog.Any("err", err))
				exit(2)
			}
			cfg.Network.DNSIPs = servers
		}
		if cywHCIFile != nil {
			cfg.HCILog = cywHCIFile
		}
		cyw = cyw43439.Attach(c, cfg)
		cywDevice = cyw
		if *cywPcap != "" {
			f, err := os.Create(*cywPcap)
			if err != nil {
				log.Error("cyw43439 pcap", slog.String("path", *cywPcap), slog.Any("err", err))
				exit(1)
			}
			cywPcapFile = f
			if err := cyw.SetPcapWriter(f); err != nil {
				log.Error("cyw43439 pcap", slog.Any("err", err))
				exit(1)
			}
		}
	}
	if *bootsel {
		c.SetBootsel(true)
	}
	if *snapshotLoad == "" {
		c.Boot()
	}
	var bleCtrl *ble.Controller
	if *bleFlag {
		addr, berr := ble.ParseAddress(*bleAddr)
		if berr != nil {
			log.Error("ble address", slog.Any("err", berr))
			exit(1)
		}
		bleCtrl = ble.New(c, ble.Options{
			HostWake: *bleHostWake,
			Address:  addr,
			Seed:     *bleSeed,
		})
		if berr := ble.BindCYW43(c, dbgInfo, bleCtrl); berr != nil {
			log.Error("ble binding failed", slog.Any("err", berr))
			exit(1)
		}
		if *bleHCILog != "" {
			f, ferr := os.Create(*bleHCILog)
			if ferr != nil {
				log.Error("ble hci log", slog.Any("err", ferr))
				exit(1)
			}
			bleHCIFile = f
			if berr := bleCtrl.SetHCILog(f); berr != nil {
				log.Error("ble hci log", slog.Any("err", berr))
				exit(1)
			}
		}
		if !*quiet {
			log.Info("ble controller attached", slog.String("addr", *bleAddr), slog.Int("host_wake", *bleHostWake))
		}
	}
	_ = bleCtrl
	if *itmFlag {
		c.OnTrace = func(ev rp2350.TraceEvent) {
			if ev.Kind == "itm" {
				_, _ = os.Stdout.WriteString(ev.Text)
				return
			}
			log.Info("trace", slog.String("kind", ev.Kind), slog.Int("port", ev.Port),
				slog.String("pc", fmt.Sprintf("%08x", ev.PC)), slog.Uint64("cycle", ev.Cycle))
		}
	}
	if !*core1 {
		c.CPU1.Parked = true
	}
	c.SetHangDetection(*hangCycles)
	c.OnHang = func(info rp2350.HangInfo) {
		log.Error("hang detected",
			slog.String("why", hang.Describe(info, dbgInfo, c.PeekRegister)),
			slog.Int("core", info.Core), slog.String("pc", hex(info.PC)),
			slog.Uint64("cycles", info.Cycles))
	}
	if *profileOn || *coverageOut != "" || *profileOut != "" || *profileTop > 0 {
		c.StartProfile(rp2350.ProfileConfig{SampleCycles: *profileEvery, Coverage: true})
	}
	var debugMu sync.Mutex
	var gdbSrv *gdb.Server
	var gdbDone chan struct{}
	flashPath := *flashOut
	if flashPath == "" {
		flashPath = *flashIn
	}
	savedWrites := ^uint64(0)
	saveFlash := func() {
		if flashPath == "" {
			return
		}
		debugMu.Lock()
		writes := c.FlashWrites()
		if writes == savedWrites {
			debugMu.Unlock()
			return
		}
		data := c.FlashCopy()
		debugMu.Unlock()
		if err := os.WriteFile(flashPath, data, 0o644); err != nil {
			log.Error("flash save", slog.String("path", flashPath), slog.Any("err", err))
			return
		}
		debugMu.Lock()
		unchanged := c.FlashWrites() == writes
		debugMu.Unlock()
		if !unchanged {
			return // a newer flash snapshot still needs saving
		}
		savedWrites = writes
		if !*quiet {
			log.Info("flash saved",
				slog.String("path", flashPath),
				slog.Int("bytes", len(data)),
				slog.Uint64("writes", writes))
		}
	}
	lastBoot := c.BootCount()
	snapshotSaved := false
	snapshotTarget := uint64(0)
	if *snapshotAt > 0 {
		snapshotTarget = uint64((*snapshotAt).Seconds() * 150_000_000)
	}
	saveSnapshot := func(reason string) {
		if *snapshotSave == "" {
			return
		}
		debugMu.Lock()
		err := c.SaveSnapshot(*snapshotSave)
		cycles := c.Cycles
		debugMu.Unlock()
		if err != nil {
			log.Error("snapshot save", slog.String("path", *snapshotSave), slog.Any("err", err))
			return
		}
		snapshotSaved = true
		if !*quiet {
			log.Info("snapshot saved",
				slog.String("path", *snapshotSave),
				slog.String("reason", reason),
				slog.Uint64("cycles", cycles))
		}
	}
	if *snapshotSave != "" {
		watchSnapshotSignal()
	}

	var lcd devices.Display
	var lcdTransfer func(byte) byte // SPI panels only; the RGB panel is pin-driven
	lcdSPI := 1
	lcdCS := 9
	var touch devices.TouchController
	var imu *devices.QMI8658
	var card *devices.SDCard
	spiCardBus := 1
	sdCS := 25
	if boardMode {
		if d := boardDef.LCD; d != nil {
			if d.Kind == "st7701rgb" {
				lcd = devices.NewST7701RGB(c, devices.ST7701Pins{
					CS: d.CS, SCK: d.SCK, SDA: d.SDA, RST: d.RST,
					DE: d.DE, VSYNC: d.VSYNC, HSYNC: d.HSYNC, PCLK: d.PCLK, Data0: d.Data0,
				}, d.Width, d.Height)
			} else {
				w, h := d.Width, d.Height
				if d.Rotation == 90 || d.Rotation == 270 {
					w, h = h, w
				}
				st := devices.NewST7789(c, d.CS, d.DC, d.RST, w, h)
				lcd, lcdTransfer = st, st.Transfer
				lcdSPI, lcdCS = d.SPI, d.CS
				if os.Getenv("RP2350SIM_LCD_LOG") != "" {
					st.Logger = debugLog()
				}
			}
		}
		if d := boardDef.Touch; d != nil {
			if d.Kind == "gt911" {
				t := devices.NewGT911(c, uint8(d.Addr), d.RSTPin(), d.INT, d.Width, d.Height)
				t.TouchRotate = d.Rotation
				touch = t
				c.AttachI2C(d.Bus, uint8(d.Addr), t)
				c.AddPeriodicHook(rp2350.CyclesPerMicrosecond, t.Tick)
			} else {
				t := devices.NewCST816D(c, uint8(d.Addr), d.RSTPin(), d.INT)
				t.Width, t.Height = d.Width, d.Height
				t.TouchRotate = d.Rotation
				touch = t
				c.AttachI2C(d.Bus, uint8(d.Addr), t)
				c.AddPeriodicHook(rp2350.CyclesPerMicrosecond, t.Tick)
			}
		}
		if d := boardDef.IMU; d != nil {
			imu = devices.NewQMI8658(c, uint8(d.Addr), d.INT, d.INT2Pin())
			c.AttachI2C(d.Bus, uint8(d.Addr), imu)
			c.AddPeriodicHook(rp2350.CyclesPerMicrosecond, imu.Tick)
		}
		applyBoardBattery(c, boardDef.Battery)
		if d := boardDef.SD; d != nil {
			image, dir, format := d.Image, d.Dir, d.Format
			if *sdDir != "" {
				image, dir = "", *sdDir
			}
			if *sdImage != "" {
				image, dir = *sdImage, ""
			}
			if *sdFormat != "" {
				format = *sdFormat
			}
			card, err = newRunnerCard(c, d.CS, image, dir, format)
			if err != nil {
				log.Error("sd card", slog.Any("err", err))
				exit(1)
			}
			spiCardBus, sdCS = d.SPI, d.CS
		}
	} else {
		if *lcdFlag || (*lcdPNG != "" && !*touchLCD2) {
			st := devices.NewST7789(c, 9, 8, 12, 135, 240)
			lcd, lcdTransfer = st, st.Transfer
			lcdSPI = 1
			if os.Getenv("RP2350SIM_LCD_LOG") != "" {
				st.Logger = debugLog()
			}
		}
		if *touchLCD2 {
			if *lcdFlag {
				log.Error("-lcd and -touch-lcd2 are mutually exclusive")
				exit(2)
			}
			st := devices.NewST7789(c, 17, 16, 20, 240, 320)
			lcd, lcdTransfer = st, st.Transfer
			lcdSPI = 0
			if os.Getenv("RP2350SIM_LCD_LOG") != "" {
				st.Logger = debugLog()
			}
			touch = devices.NewCST816D(c, 0x15, 20, 29)
			c.AttachI2C(0, 0x15, touch)
			c.AddPeriodicHook(rp2350.CyclesPerMicrosecond, touch.Tick)
			imu = devices.NewQMI8658(c, 0x6b, 14, -1)
			c.AttachI2C(0, 0x6b, imu)
			c.AddPeriodicHook(rp2350.CyclesPerMicrosecond, imu.Tick)
			const batteryVolts = float32(3.9 / 3) // battery divider
			c.Pins.SetAnalog(28, batteryVolts)
			c.AddResetHook(func() { c.Pins.SetAnalog(28, batteryVolts) })
			card, err = newRunnerCard(c, 25, *sdImage, *sdDir, *sdFormat)
			if err != nil {
				log.Error("sd card", slog.Any("err", err))
				exit(1)
			}
		} else if *sdFlag {
			card, err = newRunnerCard(c, 23, *sdImage, *sdDir, *sdFormat)
			if err != nil {
				log.Error("sd card", slog.Any("err", err))
				exit(1)
			}
			spiCardBus, sdCS = 0, 23
		}
	}

	if err := attachOneWire(c, oneWireSpecs); err != nil {
		log.Error("onewire", slog.Any("err", err))
		exit(2)
	}
	if err := attachWireDevices(c, dhtSpecs, ultrasonicSpecs); err != nil {
		log.Error("wire device", slog.Any("err", err))
		exit(2)
	}
	if err := attachGPS(c, gpsSpec); err != nil {
		log.Error("gps", slog.Any("err", err))
		exit(2)
	}
	for _, raw := range oneWireSpecs {
		if pin, temp, err := parseOneWireSpec(raw); err == nil {
			log.Info("onewire attached", slog.Int("pin", pin), slog.Float64("celsius", temp))
		}
	}

	if os.Getenv("RP2350SIM_DMA_LOG") != "" {
		dmaLog := debugLog()
		c.OnDMA = func(ch int, ra, wa, count, ctrl uint32) {
			dmaLog.Debug("dma transfer",
				slog.Int("channel", ch),
				slog.String("read", hex(ra)),
				slog.String("write", hex(wa)),
				slog.Int("count", int(count)),
				slog.String("ctrl", hex(ctrl)))
		}
	}
	if !boardMode {
		if *ethFlag && *w6300Flag {
			log.Error("-eth and -w6300 are mutually exclusive")
			exit(2)
		}
		if *w6300Flag {
			ethKind = "w6300"
		}
		if *ethFlag {
			ethKind = "w5500"
		}
		ch9120On = *ch9120Flag
	}

	var w5500 *devices.W5500
	var w6300 *devices.W6300
	var ch9120 *devices.CH9120
	if ethKind == "w6300" {
		w6300 = devices.NewW6300(c, ethCS)
		if os.Getenv("RP2350SIM_W6300_LOG") != "" {
			w6300.Logger = debugLog()
		}
	}
	if ethKind == "w5500" {
		w5500 = devices.NewW5500(c, ethCS)
		if os.Getenv("RP2350SIM_ETH_LOG") != "" {
			w5500.Logger = debugLog()
		}
	}

	if *wsPin >= 0 {
		ws := devices.NewWS2812B(c, *wsPin)
		ws.Logger = log
	}

	spiLog := os.Getenv("RP2350SIM_SPI_LOG") != ""
	spiLogger := log
	if spiLog {
		spiLogger = debugLog()
	}
	var spi0, spi1 []spiDev
	if canSpec != "" {
		if canBus != 0 && canBus != 1 {
			log.Error("can-bus", slog.Int("bus", canBus), slog.String("err", "must be 0 or 1"))
			exit(2)
		}
		m, cs, err := attachCAN(c, canSpec)
		if err != nil {
			log.Error("can", slog.Any("err", err))
			exit(2)
		}
		if canBus == 1 {
			spi1 = append(spi1, spiDev{cs, m.Transfer})
		} else {
			spi0 = append(spi0, spiDev{cs, m.Transfer})
		}
	}
	var nrf24 *devices.NRF24
	if nrf24Spec != "" {
		if nrf24Bus != 0 && nrf24Bus != 1 {
			log.Error("nrf24-bus", slog.Int("bus", nrf24Bus), slog.String("err", "must be 0 or 1"))
			exit(2)
		}
		var cs int
		nrf24, cs, err = attachNRF24(c, nrf24Spec)
		if err != nil {
			log.Error("nrf24", slog.Any("err", err))
			exit(2)
		}
		if nrf24Bus == 1 {
			spi1 = append(spi1, spiDev{cs, nrf24.Transfer})
		} else {
			spi0 = append(spi0, spiDev{cs, nrf24.Transfer})
		}
	}
	if w6300 != nil {
		if ethSPI == 1 {
			spi1 = append(spi1, spiDev{ethCS, w6300.Transfer})
		} else {
			spi0 = append(spi0, spiDev{ethCS, w6300.Transfer})
		}
	}
	if w5500 != nil {
		if ethSPI == 1 {
			spi1 = append(spi1, spiDev{ethCS, w5500.Transfer})
		} else {
			spi0 = append(spi0, spiDev{ethCS, w5500.Transfer})
		}
	}
	if lcdTransfer != nil {
		if lcdSPI == 1 {
			spi1 = append(spi1, spiDev{lcdCS, lcdTransfer})
		} else {
			spi0 = append(spi0, spiDev{lcdCS, lcdTransfer})
		}
	}
	if card != nil {
		if spiCardBus == 0 {
			spi0 = append(spi0, spiDev{sdCS, card.Transfer})
		} else {
			spi1 = append(spi1, spiDev{sdCS, card.Transfer})
		}
	}
	i2cSpecs, err := parseBusBridgeSpecs(devices.BusI2C, i2cTCPFlag)
	if err != nil {
		log.Error("i2c-tcp", slog.Any("err", err))
		exit(2)
	}
	spiSpecs, err := parseBusBridgeSpecs(devices.BusSPI, spiTCPFlag)
	if err != nil {
		log.Error("spi-tcp", slog.Any("err", err))
		exit(2)
	}
	i2cPresets, err := parseBusPresetSpecs(devices.BusI2C, i2cPresetFlag)
	if err != nil {
		log.Error("i2c-preset", slog.Any("err", err))
		exit(2)
	}
	spiPresets, err := parseBusPresetSpecs(devices.BusSPI, spiPresetFlag)
	if err != nil {
		log.Error("spi-preset", slog.Any("err", err))
		exit(2)
	}
	addSPI := func(bus, cs int, fn func(byte) byte) {
		if bus == 0 {
			spi0 = append(spi0, spiDev{cs, fn})
		} else {
			spi1 = append(spi1, spiDev{cs, fn})
		}
	}
	pluginSelects := map[int]func(bool){}
	var loadedPlugins []*deviceplugin.Plugin
	defer func() {
		for _, p := range loadedPlugins {
			_ = p.Close()
		}
	}()
	loadPlugins := func(kind string, specs []string) {
		for _, raw := range specs {
			spec, err := parsePluginSpec(kind, raw)
			if err != nil {
				log.Error("plugin", slog.String("spec", raw), slog.Any("err", err))
				exit(2)
			}
			p, err := loadPlugin(kind, spec, c, log)
			if err != nil {
				log.Error("plugin", slog.String("spec", raw), slog.Any("err", err))
				exit(2)
			}
			loadedPlugins = append(loadedPlugins, p)
			switch kind {
			case "i2c":
				c.AttachI2C(spec.bus, uint8(spec.addr), deviceplugin.NewI2C(p, uint8(spec.addr)))
			case "spi":
				spi := deviceplugin.NewSPI(p)
				if spec.bus == 1 {
					spi1 = append(spi1, spiDev{spec.cs, spi.Transfer})
				} else {
					spi0 = append(spi0, spiDev{spec.cs, spi.Transfer})
				}
				pluginSelects[spec.cs] = spi.Select
			case "uart":
				c.AttachUART(spec.uart, deviceplugin.NewUART(p))
			}
		}
	}
	loadPlugins("i2c", i2cPluginFlag)
	loadPlugins("spi", spiPluginFlag)
	loadPlugins("uart", uartPluginFlag)
	if boardMode {
		presetSelects, pluginBusSelects, plugins, boardNRF, err := attachBoardDevices(c, boardDef, log, addSPI)
		if err != nil {
			log.Error("board devices", slog.Any("err", err))
			exit(1)
		}
		if boardNRF != nil {
			nrf24 = boardNRF
		}
		loadedPlugins = append(loadedPlugins, plugins...)
		if len(presetSelects) > 0 {
			c.Pins.OnChange = chainPinCallbacks(c.Pins.OnChange, func(pin int, level bool) {
				if f := presetSelects[pin]; f != nil && !level {
					f()
				}
			})
		}
		maps.Copy(pluginSelects, pluginBusSelects)
	}
	if len(pluginSelects) > 0 {
		c.Pins.OnChange = chainPinCallbacks(c.Pins.OnChange, func(pin int, level bool) {
			if f := pluginSelects[pin]; f != nil {
				f(!level)
			}
		})
	}

	var busBridges []*devices.BusBridge
	var spiBridges []*devices.SPIBridge
	busBridges, spiBridges, err = attachBusBridges(c, log, *busTimeout, *busWait, i2cSpecs, spiSpecs, addSPI)
	if err != nil {
		log.Error("bus bridge", slog.Any("err", err))
		exit(2)
	}
	defer func() {
		for _, br := range busBridges {
			br.Close()
		}
	}()
	if err := attachBusPresets(c, log, append(i2cPresets, spiPresets...), addSPI); err != nil {
		log.Error("bus preset", slog.Any("err", err))
		exit(2)
	}
	// A controller may carry several devices; each needs its own CS pin, and
	// a pin cannot serve two controllers.
	type spiKey struct{ bus, cs int }
	seenCS := map[spiKey]bool{}
	pinBus := map[int]int{}
	for bus, devs := range [][]spiDev{spi0, spi1} {
		for _, d := range devs {
			if d.cs < 0 {
				continue
			}
			k := spiKey{bus: bus, cs: d.cs}
			if seenCS[k] {
				log.Error("two SPI devices share a chip select",
					slog.Int("spi", bus), slog.Int("cs", d.cs))
				exit(2)
			}
			seenCS[k] = true
			if prev, ok := pinBus[d.cs]; ok && prev != bus {
				log.Error("one GPIO is used as CS on two SPI controllers",
					slog.Int("gpio", d.cs), slog.Int("spi", prev), slog.Int("other", bus))
				exit(2)
			}
			pinBus[d.cs] = bus
		}
	}
	if card != nil {
		c.AddPeriodicHook(rp2350.CyclesPerMicrosecond, card.Tick)
	}
	spiHandler := func(devs []spiDev) func(byte) byte {
		return func(tx byte) byte {
			rx := byte(0xFF)
			for _, d := range devs {
				if d.cs >= 0 && c.Pins.Level(d.cs) {
					continue
				}
				rx = d.fn(tx)
				break
			}
			if spiLog {
				spiLogger.Debug("spi tx", slog.String("byte", fmt.Sprintf("%02x", tx)), slog.String("rx", fmt.Sprintf("%02x", rx)))
			}
			return rx
		}
	}
	c.OnSPI0 = spiHandler(spi0)
	c.OnSPI1 = spiHandler(spi1)
	expects := &expectSet{}
	for _, w := range expectFlag {
		expects.add(w)
	}
	if os.Getenv("RP2350SIM_I2C_LOG") != "" {
		i2cLog := debugLog()
		c.OnI2C = func(bus int, cycles uint64, kind string, addr uint8, data byte, ack bool) {
			i2cLog.Debug("i2c", slog.Int("bus", bus), slog.String("kind", kind),
				slog.String("addr", fmt.Sprintf("%02x", addr)), slog.String("data", fmt.Sprintf("%02x", data)), slog.Bool("ack", ack))
		}
	}
	// scriptRunner is installed after the console queues exist; the taps must
	// feed it from the start so wait_console can match early banner output.
	var scriptRunner *automation.Runner
	consoleByte := func(b byte) {
		expects.console([]byte{b})
		if scriptRunner != nil {
			scriptRunner.FeedConsole([]byte{b})
		}
	}
	c.OnUART0 = func(b byte) { consoleByte(b) }
	c.OnUART1 = func(b byte) { consoleByte(b) }
	c.SetUSBCDC(func(b []byte) {
		expects.console(b)
		if scriptRunner != nil {
			scriptRunner.FeedConsole(b)
		}
	})

	if *touchStr != "" {
		if touch == nil {
			log.Error("-touch needs a board with touch (or -touch-lcd2)")
			exit(2)
		}
		parts := strings.Split(*touchStr, ",")
		if len(parts) != 2 {
			log.Error("-touch expects x,y")
			exit(2)
		}
		x, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		y, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 != nil || err2 != nil {
			log.Error("-touch expects integer x,y")
			exit(2)
		}
		at := uint64(touchAt.Seconds() * 150e6)
		end := at + uint64(touchHold.Seconds()*150e6)
		if end <= at {
			end = at + 1
		}
		c.AddDeadline(func() {
			log.Debug("inject touch", "x", x, "y", y, "cycles", c.Cycles)
			touch.SetTouch(x, y, true)
		}).Schedule(at)
		c.AddDeadline(func() {
			log.Debug("release touch", "cycles", c.Cycles)
			touch.SetTouch(x, y, false)
		}).Schedule(end)
	}

	if ch9120On {
		ch9120 = devices.NewCH9120(c, chUART, chCfg0, chRST, chTCPCS)
		if os.Getenv("RP2350SIM_CH9120_LOG") != "" {
			ch9120.Logger = debugLog()
		}
		ch9120.Attach()
	}

	var bridges []*devices.UARTBridge
	var usbBridge *devices.USBBridge
	if *serialTCP != "" {
		for spec := range strings.SplitSeq(*serialTCP, ",") {
			target, addr, ok := strings.Cut(spec, ":")
			if !ok || addr == "" {
				log.Warn("serial-tcp: bad spec", slog.String("spec", spec), slog.String("want", "uart:host:port or usb:host:port"))
				continue
			}
			if target == "usb" {
				if usbBridge != nil {
					log.Warn("serial-tcp: usb bridge already configured")
					continue
				}
				br := devices.NewUSBBridge(addr)
				br.Logger = log
				if err := br.Start(); err != nil {
					log.Warn("serial-tcp: usb bridge failed", slog.Any("err", err))
					continue
				}
				usbBridge = br
				c.SetUSBCDC(func(b []byte) {
					expects.console(b)
					if scriptRunner != nil {
						scriptRunner.FeedConsole(b)
					}
					br.Write(b)
				})
				continue
			}
			idx, err := strconv.Atoi(target)
			if err != nil || idx < 0 || idx > 1 {
				log.Warn("serial-tcp: bad UART", slog.String("uart", target))
				continue
			}
			br := devices.NewUARTBridge(c, idx, addr)
			br.Logger = log
			if err := br.Start(); err != nil {
				log.Warn("serial-tcp: bridge failed", slog.Int("uart", idx), slog.Any("err", err))
				continue
			}
			bridges = append(bridges, br)
			if idx == 0 {
				prev := c.OnUART0
				c.OnUART0 = func(b byte) {
					if prev != nil {
						prev(b)
					}
					br.Write([]byte{b})
				}
			} else {
				prev := c.OnUART1
				c.OnUART1 = func(b byte) {
					if prev != nil {
						prev(b)
					}
					br.Write([]byte{b})
				}
			}
		}
		defer func() {
			if usbBridge != nil {
				usbBridge.Close()
			}
			for _, br := range bridges {
				br.Close()
			}
		}()
	}
	wanted := map[int]bool{}
	for s := range strings.SplitSeq(*tracePins, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err == nil {
			wanted[n] = true
		}
	}
	if *tracePins != "" || len(spiBridges) > 0 {
		c.Pins.OnChange = chainPinCallbacks(c.Pins.OnChange, func(pin int, level bool) {
			if wanted[pin] {
				log.Info("pin change",
					slog.Int("pin", pin), slog.Bool("level", level),
					slog.Float64("ms", float64(c.NowMicros())/1000))
			}
			for _, br := range spiBridges {
				br.SetCS(pin, level)
			}
		})
	}

	if *traceN > 0 {
		n := 0
		started := traceFrom == 0
		c.CPU0.TracePC = func(cpu *m33.CPU, pc uint32, hw1 uint16) {
			if !started {
				if pc != traceFrom {
					return
				}
				started = true
			}
			if n >= *traceN {
				return
			}
			n++
			attrs := append([]any{
				slog.String("pc", hex(pc)),
				slog.String("opcode", fmt.Sprintf("%04x", hw1)),
			}, regAttrs(cpu)...)
			log.Info("trace", attrs...)
		}
	}

	var bp uint64
	bpSet := *bpStr != ""
	if bpSet {
		addr, err := resolveAddress(*bpStr, dbgInfo)
		if err != nil {
			log.Error("breakpoint", slog.Any("err", err))
			exit(2)
		}
		bp = uint64(addr)
	}
	var bp2 uint64
	bp2Set := *bp2Str != ""
	if bp2Set {
		addr, err := resolveAddress(*bp2Str, dbgInfo)
		if err != nil {
			log.Error("secondary breakpoint", slog.Any("err", err))
			exit(2)
		}
		bp2 = uint64(addr)
	}
	var ring []string
	zeros := 0
	bpHits := 0
	if *traceLast || bpSet || bp2Set || *regStr != "" || *stopOnMMIO {
		prevTrace := c.CPU0.TracePC
		watchReg := -1
		lastReg := uint32(0)
		if *regStr != "" {
			n, err := strconv.Atoi(*regStr)
			if err != nil || n < 0 || n > 15 {
				log.Error("-watch-reg needs a register number 0..15", slog.String("value", *regStr))
				exit(2)
			}
			watchReg = n
		}
		maxAddr := uint32(0)
		if img != nil {
			maxAddr = img.MaxAddr()
		}
		c.CPU0.TracePC = func(cpu *m33.CPU, pc uint32, hw1 uint16) {
			if prevTrace != nil {
				prevTrace(cpu, pc, hw1)
			}
			if img != nil && pc >= maxAddr && pc < rp2350.FlashBase+c.FlashSize() {
				log.Error("pc outside image",
					slog.String("pc", hex(pc)), slog.String("lr", hex(cpu.R[14])), slog.String("sp", hex(cpu.R[13])))
				start := 0
				if len(ring) > 40 {
					start = len(ring) - 40
				}
				for _, l := range ring[start:] {
					log.Info("trace back", slog.String("line", l))
				}
				c.Halted = true
				exit(1)
			}
			if watchReg >= 0 {
				if v := cpu.R[watchReg]; v != lastReg {
					log.Info("register change",
						slog.Int("reg", watchReg),
						slog.String("from", hex(lastReg)),
						slog.String("to", hex(v)),
						slog.String("pc", hex(pc)),
						slog.String("opcode", fmt.Sprintf("%04x", hw1)))
					lastReg = v
				}
			}
			if bp2Set && uint64(pc) == bp2 {
				attrs := append([]any{slog.String("pc", hex(pc))}, regAttrs(cpu)...)
				log.Info("breakpoint", attrs...)
			}
			if bpSet && uint64(pc) == bp {
				if *msgFlag {
					p, n := c.Read32(cpu.R[1]), c.Read32(cpu.R[1]+4)
					b := make([]byte, 0, n)
					for i := uint32(0); i < n && i < 200; i++ {
						b = append(b, c.Read8(p+i))
					}
					log.Info("runtime message", slog.String("text", string(b)))
				}
				attrs := append([]any{slog.String("pc", hex(pc))}, regAttrs(cpu)...)
				if dbgInfo != nil {
					if fn, ok := dbgInfo.FunctionAt(uint32(pc)); ok {
						attrs = append(attrs, slog.String("symbol", fn.Name))
					}
					if file, line, ok := dbgInfo.LineAt(uint32(pc)); ok {
						attrs = append(attrs, slog.String("file", file), slog.Int("line", line))
					}
				}
				log.Info("break", attrs...)
				bpHits++
				if bpHits >= 200 {
					c.Halted = true
					exit(1)
				}
				return
			}
			if !*traceLast && !*stopOnMMIO {
				return
			}
			if hw1 == 0 {
				zeros++
			} else {
				zeros = 0
				line := fmt.Sprintf("%08x %04x r0=%08x r1=%08x r2=%08x r3=%08x sp=%08x lr=%08x", pc, hw1, cpu.R[0], cpu.R[1], cpu.R[2], cpu.R[3], cpu.R[13], cpu.R[14])
				if len(ring) < 4096 {
					ring = append(ring, line)
				} else {
					copy(ring, ring[1:])
					ring[4095] = line
				}
			}
			if zeros > 64 {
				start := 0
				if len(ring) > 60 {
					start = len(ring) - 60
				}
				for _, l := range ring[start:] {
					log.Info("trace back", slog.String("line", l))
				}
				c.Halted = true
				exit(1)
			}
		}
	}

	for _, poke := range pokes {
		c.Write32(poke.addr, poke.val)
	}

	if *valStr != "" {
		c.OnWrite = func(addr uint32, val uint32, size int) {
			if val == watchValue {
				log.Info("write value match",
					slog.String("addr", hex(addr)), slog.String("value", hex(val)),
					slog.Int("size", size),
					slog.String("pc", hex(c.CPU0.R[15])), slog.String("lr", hex(c.CPU0.R[14])))
			}
		}
	}

	if *watchStr != "" {
		wa, err := resolveAddress(*watchStr, dbgInfo)
		if err != nil {
			log.Error("watchpoint", slog.Any("err", err))
			exit(2)
		}
		prevWrite := c.OnWrite
		c.OnWrite = func(addr uint32, val uint32, size int) {
			if prevWrite != nil {
				prevWrite(addr, val, size)
			}
			if addr == wa {
				log.Info("watched write",
					slog.String("addr", hex(addr)), slog.String("value", hex(val)),
					slog.Int("size", size),
					slog.String("pc", hex(c.CPU0.R[15])), slog.String("lr", hex(c.CPU0.R[14])))
			}
		}
	}

	if *stopOnMMIO {
		c.OnUnhandled = func(addr uint32, write bool, val uint32) {
			op := "read"
			if write {
				op = "write"
			}
			c.Halted = true
			log.Error("unmapped access",
				slog.String("op", op), slog.String("addr", hex(addr)),
				slog.String("value", hex(val)), slog.String("pc", hex(c.CPU0.R[15])))
			for _, l := range ring {
				log.Info("trace back", slog.String("line", l))
			}
		}
	}

	// Console input: USB CDC is flow-controlled by the emulated host, UART0 is
	// queue-safe, so stdin and -input feed both without disturbing the CPU.
	var usbPending []byte
	var hidPending []byte
	flushHIDLocked := func() {
		if len(hidPending) > 0 && c.USBHIDReady() {
			c.SendUSBHID(hidPending)
			hidPending = nil
		}
	}
	flushUSBLocked := func() {
		if usbBridge != nil {
			var buf [64]byte
			if n := usbBridge.Read(buf[:]); n > 0 {
				usbPending = append(usbPending, buf[:n]...)
			}
		}
		for len(usbPending) > 0 && c.USBCDCReady() {
			n := min(len(usbPending), 64)
			c.SendUSBCDC(usbPending[:n])
			usbPending = usbPending[n:]
		}
		flushHIDLocked()
	}
	flushUSB := func() {
		debugMu.Lock()
		defer debugMu.Unlock()
		flushUSBLocked()
	}
	queueConsole := func(data []byte) {
		debugMu.Lock()
		defer debugMu.Unlock()
		c.SendUART(0, data)
		usbPending = append(usbPending, data...)
		if len(usbPending) > 8192 {
			dropped := len(usbPending) - 4096
			log.Warn("USB console input queue full, dropping oldest bytes", slog.Int("dropped", dropped))
			usbPending = append([]byte(nil), usbPending[len(usbPending)-4096:]...)
		}
		flushUSBLocked()
	}

	// Scripted interactions: a named boards.yaml scenario plus repeatable -do
	// actions. The runner ticks on a 1 ms virtual grid; the hook is only
	// registered when requested, so a normal run keeps its idle fast-forward.
	scriptName := ""
	if len(doFlag) > 0 || *scenarioName != "" {
		var controls *boardControls
		var geom automation.Geometry
		var inputs map[string]string
		switch {
		case boardMode:
			controls = newBoardControls(c, boardDef, *bootsel)
			geom = boardDef.TouchGeometry()
			inputs = inputKinds(boardDef)
		case touch != nil:
			geom = automation.Geometry{DisplayW: 320, DisplayH: 240, PanelW: 240, PanelH: 320, Rotation: 90, HasLCD: true}
		case lcd != nil:
			// -lcd without touch is unrotated; its panel is the display.
			b := lcd.Framebuffer().Bounds()
			geom = automation.Geometry{
				DisplayW: b.Dx(), DisplayH: b.Dy(),
				PanelW: b.Dx(), PanelH: b.Dy(),
				HasLCD: true,
			}
		}
		steps, name, err := compileScript(boardDef, *scenarioName, doFlag, geom, inputs)
		if err != nil {
			log.Error("scenario", slog.Any("err", err))
			exit(2)
		}
		if len(steps) > 0 {
			host := &cliScriptHost{
				chip: c, debugInfo: dbgInfo, lcd: lcd, touch: touch, nrf: nrf24, controls: controls,
				console: func(data []byte) {
					c.SendUART(0, data)
					usbPending = append(usbPending, data...)
					if len(usbPending) > 8192 {
						usbPending = append([]byte(nil), usbPending[len(usbPending)-4096:]...)
					}
				},
				logf: func(line string) {
					log.Info("script", slog.String("name", name), slog.String("line", line))
				},
			}
			scriptRunner = automation.New(host, geom, steps)
			scriptName = name
			c.AddPeriodicHook(automation.CyclesPerMillisecond, scriptRunner.Tick)
			log.Info("scenario started", slog.String("name", name), slog.Int("steps", len(steps)))
		}
	}

	var stdinMu sync.Mutex
	var stdinBuf []byte
	if *stdinFlag {
		go func() {
			buf := make([]byte, 256)
			for {
				stdinMu.Lock()
				full := len(stdinBuf) > 64*1024
				stdinMu.Unlock()
				if full {
					time.Sleep(time.Millisecond)
					continue
				}
				n, err := os.Stdin.Read(buf)
				if n > 0 {
					stdinMu.Lock()
					stdinBuf = append(stdinBuf, buf[:n]...)
					stdinMu.Unlock()
				}
				if err != nil {
					return
				}
			}
		}()
	}
	drainStdin := func() {
		stdinMu.Lock()
		n := min(len(stdinBuf), 64)
		var chunk []byte
		if n > 0 {
			chunk = append([]byte(nil), stdinBuf[:n]...)
			stdinBuf = stdinBuf[n:]
		}
		stdinMu.Unlock()
		if len(chunk) > 0 {
			queueConsole(chunk)
		}
	}

	inputData := []byte(*inputStr)
	if *inputFile != "" {
		b, err := os.ReadFile(*inputFile)
		if err != nil {
			log.Error("input file", slog.String("path", *inputFile), slog.Any("err", err))
			exit(1)
		}
		inputData = append(inputData, b...)
	}
	inputCycles := uint64(0)
	if *inputAt > 0 {
		inputCycles = uint64(float64(*inputAt) / float64(time.Second) * 150_000_000)
	}

	if logicCap != nil {
		logicCap.attach(c)
	}
	var audioDec *devices.AudioDecoder
	// A board's audio block (e.g. the LCD-4 buzzer) only supplies decoder
	// defaults; it must not force -audio-out on every run. Only an
	// explicitly given source flag requires an output file.
	explicitAudio := false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "audio-i2s", "audio-pdm", "audio-pwm":
			explicitAudio = true
		}
	})
	if *audioOut != "" || *audioPlay || explicitAudio {
		if *audioOut == "" && !*audioPlay {
			log.Error("-audio-i2s/-audio-pdm/-audio-pwm need -audio-out or -audio-play")
			exit(2)
		}
		if *audioI2S == "" && *audioPDM == "" && *audioPWM < 0 {
			log.Error("-audio-play needs an audio source (-audio-i2s, -audio-pdm, -audio-pwm or a board audio block)")
			exit(2)
		}
		var audioErr error
		audioDec, audioErr = newAudioDecoder(c, *audioI2S, *audioPDM, *audioPWM, *audioRate)
		if audioErr != nil {
			log.Error("audio", slog.Any("err", audioErr))
			exit(2)
		}
	}
	var midiBr *midiBridge
	if *usbMIDI || *midiUART >= 0 || *midiUDP != "" || *midiMonitor {
		midiBr = newMIDIBridge(c, *usbMIDI, *midiUART, *midiMonitor, log)
		if *midiUDP != "" {
			if err := midiBr.listenUDP(*midiUDP); err != nil {
				log.Error("midi udp", slog.Any("err", err))
				exit(2)
			}
		}
	}
	if *usbHID {
		c.SetUSBHID(func(ev rp2350.USBHIDEvent) {
			log.Info("usb hid",
				slog.Int("interface", ev.Interface),
				slog.String("kind", ev.Kind),
				slog.String("report", ev.Text),
				slog.String("bytes", fmt.Sprintf("% x", ev.Data)))
		})
	}
	if *hidOut != "" {
		data, err := hexpkg.DecodeString(strings.TrimSpace(*hidOut))
		if err != nil {
			log.Error("hid-out", slog.Any("err", err))
			exit(2)
		}
		hidPending = data
	}
	if *keepAfter {
		c.ContinueAfterHalt = true
		*allowHalt = true
	}
	netLog := &networkReporter{log: log}
	if *gdbAddr != "" {
		c.Debug = rp2350.NewDebugger()
		tgt := &gdbTarget{chip: c, mu: &debugMu}
		ln, err := net.Listen("tcp", *gdbAddr)
		if err != nil {
			log.Error("gdb listen", slog.String("addr", *gdbAddr), slog.Any("err", err))
			exit(2)
		}
		srv := gdb.NewServer(tgt, func(msg string, args ...any) {
			if !*quiet {
				log.Info(msg, args...)
			}
		})
		gdbSrv = srv
		gdbDone = make(chan struct{})
		go func() {
			defer close(gdbDone)
			if err := srv.Serve(ln); err != nil {
				log.Error("gdb server", slog.Any("err", err))
			}
		}()
		if !*quiet {
			log.Info("gdb server listening", slog.String("addr", ln.Addr().String()))
		}
	}
	if *snapshotLoad != "" {
		debugMu.Lock()
		loadErr := c.LoadSnapshot(*snapshotLoad)
		cycles := c.Cycles
		debugMu.Unlock()
		if loadErr != nil {
			log.Error("snapshot load", slog.String("path", *snapshotLoad), slog.Any("err", loadErr))
			exit(1)
		}
		lastBoot = c.BootCount()
		if !*quiet {
			log.Info("snapshot restored",
				slog.String("path", *snapshotLoad),
				slog.Uint64("cycles", cycles))
		}
	}
	if len(faultConfigs) > 0 {
		if *snapshotLoad != "" {
			if err := addFaultPlans(c, faultPlans); err != nil {
				log.Error("fault", slog.Any("err", err))
				exit(2)
			}
		} else {
			installFaultPlans(c, faultPlans)
		}
		if !*quiet {
			logFaultConfigs(log, faultConfigs)
		}
	}
	installFaultLogger(c, log)
	if len(trapConfigs) > 0 {
		c.SetTraps(trapConfigs)
		if !*quiet {
			logTrapConfigs(log, trapConfigs)
		}
	}
	installTrapLogger(c, log)
	start := time.Now()
	timedOut := false
	if *sampleN == 0 {
		runCycles := uint64(*steps)
		if *secs > 0 {
			runCycles = uint64(*secs * 150_000_000)
		}
		if *gdbAddr != "" && !explicitBudget {
			// A debugger session is usually longer than the default 50M-cycle
			// budget; run like a real board until the user stops or detaches.
			runCycles = 1 << 62
		}
		const chunk = 1_000_000
		if len(inputData) > 0 {
			warmLeft := min(inputCycles, runCycles)
			var warmed uint64
			for warmLeft > 0 {
				n := min(warmLeft, chunk)
				debugMu.Lock()
				ran := c.Run(n)
				debugMu.Unlock()
				if ran == 0 {
					break // a GDB halt parks the warm-up without consuming budget
				}
				warmed += ran
				warmLeft -= ran
			}
			runCycles -= warmed
			flushUSB()
			if *stdinFlag {
				drainStdin()
			}
			queueConsole(inputData)
		}
		for runCycles > 0 {
			if *stopExpect && expects.all {
				break
			}
			if *wallLimit > 0 && time.Since(start) > *wallLimit {
				timedOut = true
				break
			}
			n := min(runCycles, chunk)
			debugMu.Lock()
			if c.CPU0.Halted || c.CPU1.Halted || c.Halted {
				debugMu.Unlock()
				break
			}
			done := c.Run(n)
			if c.Hang != nil {
				debugMu.Unlock()
				break
			}
			if midiBr != nil {
				midiBr.tick()
			}
			stopped := c.Debug != nil && c.Debug.Stopped
			boots := c.BootCount()
			var resetReason string
			var resetEntry uint32
			if boots != lastBoot {
				resetReason = c.LastResetReason()
				resetEntry = c.BootEntry()
			}
			debugMu.Unlock()
			if snapshotSignal.Swap(false) {
				saveSnapshot("signal")
			}
			if snapshotTarget > 0 && !snapshotSaved && c.Cycles >= snapshotTarget {
				saveSnapshot("at")
			}
			runCycles -= done
			netLog.report(w5500, w6300, ch9120, cyw)
			if boots != lastBoot {
				lastBoot = boots
				log.Info("reset",
					slog.Uint64("boot", boots),
					slog.String("reason", resetReason),
					slog.String("entry", hex(resetEntry)))
				saveFlash()
			}
			flushUSB()
			if *stdinFlag {
				drainStdin()
			}
			if stopped && done == 0 {
				// The GDB client is in control; poll cheaply instead of
				// spinning the interpreter while it is stopped.
				time.Sleep(2 * time.Millisecond)
			}
		}
		flushUSB()
	} else {
		if len(inputData) > 0 {
			warm := min(inputCycles, uint64(*sampleN)*10_000_000)
			if warm > 0 {
				debugMu.Lock()
				c.Run(warm)
				debugMu.Unlock()
				flushUSB()
				if *stdinFlag {
					drainStdin()
				}
			}
			queueConsole(inputData)
		}
		for i := 0; i < *sampleN; i++ {
			if c.CPU0.Halted || c.CPU1.Halted || c.Halted {
				break
			}
			if *stopExpect && expects.all {
				break
			}
			if *wallLimit > 0 && time.Since(start) > *wallLimit {
				timedOut = true
				break
			}
			c.Run(10_000_000)
			if snapshotSignal.Swap(false) {
				saveSnapshot("signal")
			}
			if snapshotTarget > 0 && !snapshotSaved && c.Cycles >= snapshotTarget {
				saveSnapshot("at")
			}
			if c.Hang != nil {
				break
			}
			if midiBr != nil {
				midiBr.tick()
			}
			netLog.report(w5500, w6300, ch9120, cyw)
			if b := c.BootCount(); b != lastBoot {
				lastBoot = b
				log.Info("reset",
					slog.Uint64("boot", b),
					slog.String("reason", c.LastResetReason()),
					slog.String("entry", hex(c.BootEntry())))
				saveFlash()
			}
			log.Info("sample",
				slog.Int("index", i),
				slog.String("pc", hex(c.CPU0.R[15])), slog.String("lr", hex(c.CPU0.R[14])),
				slog.String("sp", hex(c.CPU0.R[13])),
				slog.String("r0", hex(c.CPU0.R[0])), slog.String("r1", hex(c.CPU0.R[1])))
			flushUSB()
			if *stdinFlag {
				drainStdin()
			}
		}
	}
	if gdbSrv != nil {
		if err := gdbSrv.Close(); err != nil {
			log.Warn("gdb close", slog.Any("err", err))
		}
		<-gdbDone
	}
	if !snapshotSaved {
		saveSnapshot("exit")
	}
	netLog.report(w5500, w6300, ch9120, cyw)
	saveFlash()
	logicPath := ""
	logicSamples := 0
	if logicCap != nil {
		if writeTrace {
			var logicErr error
			logicPath, logicErr = logicCap.write(*logicOut)
			if logicErr != nil {
				log.Error("logic trace", slog.String("path", logicPath), slog.Any("err", logicErr))
			} else {
				logicSamples = logicCap.samples
				log.Info("logic trace saved",
					slog.String("path", logicPath),
					slog.Int("samples", logicSamples))
			}
		}
		if *vcdOut != "" {
			vcdPath, err := logicCap.writeVCD(*vcdOut)
			if err != nil {
				log.Error("vcd", slog.String("path", vcdPath), slog.Any("err", err))
			} else {
				log.Info("vcd saved", slog.String("path", vcdPath))
			}
		}
	}
	wall := time.Since(start)
	_, trapped := c.TrapHit()
	halted := c.CPU0.Halted || c.CPU1.Halted || c.Halted
	missing := expects.missing()
	scriptFailed := ""
	scriptDone := true
	scriptPos, scriptSteps := 0, 0
	if scriptRunner != nil {
		st := scriptRunner.State()
		scriptPos, scriptSteps = st.Position, st.Steps
		scriptFailed = st.Failed
		scriptDone = st.Done
	}

	exitCode := 0
	switch {
	case timedOut:
		exitCode = 5
	case trapped:
		exitCode = 7
	case len(missing) > 0:
		exitCode = 4
	case scriptFailed != "":
		exitCode = 6
	case scriptRunner != nil && !scriptDone && (!*stopExpect || !expects.all):
		// -stop-on-expect intentionally ends the run early; an unfinished
		// scenario is not a failure in that case.
		exitCode = 6
	case halted && !*allowHalt:
		exitCode = 3
	}
	if scriptFailed != "" {
		log.Error("scenario failed",
			slog.String("name", scriptName),
			slog.String("detail", scriptFailed),
			slog.Int("step", scriptPos),
			slog.Int("steps", scriptSteps))
	} else if scriptRunner != nil && !scriptDone && (!*stopExpect || !expects.all) {
		log.Error("scenario incomplete",
			slog.String("name", scriptName),
			slog.Int("step", scriptPos),
			slog.Int("steps", scriptSteps))
	} else if scriptRunner != nil && !*quiet {
		log.Info("scenario complete",
			slog.String("name", scriptName),
			slog.Int("steps", scriptSteps))
	}
	if timedOut {
		log.Error("wall timeout", slog.Duration("after", *wallLimit))
	}
	if len(missing) > 0 {
		log.Error("missing expected output", slog.Any("missing", missing))
	}

	if !*quiet {
		log.Info("run finished",
			slog.Uint64("cycles", c.Cycles),
			slog.Float64("virtual_seconds", float64(c.Cycles)/150e6),
			slog.Float64("wall_seconds", wall.Seconds()))
		log.Info("core0",
			slog.String("pc", hex(c.CPU0.R[15])), slog.String("sp", hex(c.CPU0.R[13])), slog.String("lr", hex(c.CPU0.R[14])))
		log.Info("core1",
			slog.String("pc", hex(c.CPU1.R[15])), slog.String("sp", hex(c.CPU1.R[13])),
			slog.String("lr", hex(c.CPU1.R[14])), slog.Bool("parked", c.CPU1.Parked))
		log.Info("runtime",
			slog.Uint64("irqs", c.IRQCount),
			slog.Uint64("sio_pushes", c.SIOPushes()),
			slog.Uint64("core1_launches", c.Core1Launches()))
		// These are TinyGo task-scheduler internals for the pico2 runtime; the
		// absolute addresses are version-specific and meaningless for C images.
		log.Debug("runqueue",
			slog.String("head", hex(c.Read32(0x200017c0))),
			slog.String("tail", hex(c.Read32(0x200017c4))),
			slog.String("sleep", hex(c.Read32(0x2000179c))),
			slog.String("current", hex(c.Read32(0x2000175c))),
			slog.Uint64("main_exited", uint64(c.Read32(0x20001758))))
	}
	if c.CPU0.Halted {
		log.Error("core0 halted",
			slog.String("reason", c.CPU0.HaltReason),
			slog.String("pc", hex(c.CPU0.R[15])), slog.String("lr", hex(c.CPU0.R[14])), slog.String("sp", hex(c.CPU0.R[13])))
	}
	if c.CPU1.Halted {
		log.Error("core1 halted",
			slog.String("reason", c.CPU1.HaltReason),
			slog.String("pc", hex(c.CPU1.R[15])), slog.String("lr", hex(c.CPU1.R[14])), slog.String("sp", hex(c.CPU1.R[13])))
	}
	if lcd != nil && !*quiet {
		log.Info("lcd", slog.Uint64("pixels", lcd.PixelCount()), slog.Bool("on", lcd.On()))
	}
	if card != nil {
		if err := card.Sync(); err != nil {
			log.Warn("sd sync", slog.Any("err", err))
		}
	}
	if cyw != nil && !*quiet {
		log.Info("cyw43439",
			slog.Bool("firmware_up", cyw.FirmwareUp()),
			slog.Bool("link_up", cyw.LinkUp()),
			slog.String("ssid", cyw.SSID()),
			slog.Bool("led", cyw.LED()))
		if *cywPcap != "" {
			log.Info("cyw43439 pcap", slog.String("path", *cywPcap),
				slog.Uint64("frames", cyw.PcapTotal()))
		}
		if st, ok := cyw.BLEStatus(); ok {
			log.Info("cyw43439 ble",
				slog.Bool("connected", st.Connected),
				slog.Int("connections", st.Connections),
				slog.String("peer", net.HardwareAddr(st.Peer[:]).String()),
				slog.Bool("encrypted", st.Encrypted),
				slog.Bool("paired", st.Paired),
				slog.Int("pending", st.Pending))
		}
	}
	if bleCtrl != nil && !*quiet {
		st := bleCtrl.Status()
		role := "central"
		if st.Role == 1 {
			role = "peripheral"
		}
		log.Info("ble",
			slog.Int("connections", st.Connections),
			slog.String("role", role),
			slog.Bool("encrypted", st.Encrypted),
			slog.Bool("paired", st.Paired),
			slog.Bool("notifications", st.Notifications),
			slog.Int("pending", st.Pending))
	}
	if !*quiet && (otpSeeded > 0 || c.OTPWrites() > 0) {
		log.Info("otp",
			slog.Int("rows", c.OTPProgrammedRows()),
			slog.Uint64("writes", c.OTPWrites()))
	}
	if *otpOut != "" {
		if err := otpfile.Save(c, *otpOut); err != nil {
			log.Error("otp dump", slog.String("path", *otpOut), slog.Any("err", err))
			if exitCode == 0 {
				exitCode = 1
			}
		}
	}
	if *sensorsOut {
		attrs := []any{}
		if touch != nil {
			tx, ty, pressed := touch.Last()
			attrs = append(attrs, "touch", fmt.Sprintf("%d,%d", tx, ty), "pressed", pressed)
		}
		if imu != nil {
			ax, ay, az := imu.Accel()
			attrs = append(attrs, "accel", fmt.Sprintf("%.2f,%.2f,%.2f", ax, ay, az))
			attrs = append(attrs, "temp", imu.Temperature())
		}
		if card != nil {
			attrs = append(attrs, "sd_blocks", card.Blocks(), "sd_source", card.Source())
		}
		if *touchLCD2 {
			attrs = append(attrs, "battery", 3.9, "backlight", c.PinBrightness(15))
		}
		if boardMode {
			if b := boardDef.Battery; b != nil {
				attrs = append(attrs, "battery", b.Volts)
			}
			if l := boardDef.LCD; l != nil && l.Backlight != nil {
				attrs = append(attrs, "backlight", c.PinBrightness(*l.Backlight))
			}
		}
		log.Info("sensors", attrs...)
	}
	if *dviPNG != "" {
		if img := c.HSTXFrame(); img == nil {
			log.Error("dvi png: no frame captured", slog.String("path", *dviPNG))
		} else if f, err := os.Create(*dviPNG); err != nil {
			log.Error("dvi png", slog.String("path", *dviPNG), slog.Any("err", err))
		} else {
			err := png.Encode(f, img)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				log.Error("dvi png", slog.String("path", *dviPNG), slog.Any("err", err))
			} else if !*quiet {
				log.Info("dvi frame saved", slog.String("path", *dviPNG),
					slog.Int("width", img.Bounds().Dx()), slog.Int("height", img.Bounds().Dy()))
			}
		}
	}
	if lcd != nil && *lcdPNG != "" {
		if err := lcd.WritePNG(*lcdPNG); err != nil {
			log.Error("lcd png", slog.String("path", *lcdPNG), slog.Any("err", err))
		}
	}
	if audioDec != nil && *audioOut != "" {
		if err := audioDec.WriteWAV(*audioOut); err != nil {
			log.Error("audio wav", slog.String("path", *audioOut), slog.Any("err", err))
		} else if !*quiet {
			log.Info("audio saved", slog.String("path", *audioOut), slog.Int("samples", audioDec.Len()))
		}
	}
	if audioDec != nil && *audioPlay {
		if err := playAudioCapture(audioDec, log); err != nil {
			log.Error("audio play", slog.Any("err", err))
		}
	}
	if midiBr != nil {
		midiBr.close()
	}

	if *peekStr != "" {
		log.Info("memory", slog.String("addr", hex(peekAddr)), slog.String("value", hex(c.Read32(peekAddr))))
	}

	if *unhandled {
		log.Info("unmapped accesses", slog.String("report", c.DescribeUnhandled()))
	}

	if *profileOn || *coverageOut != "" || *profileOut != "" || *profileTop > 0 {
		writeProfileOutput(c, dbgInfo, log, *coverageOut, *profileOut, *profileTop, *quiet)
	}

	if *summaryOut != "" {
		fLines, fPulses, fPixels, fEng, fBails := c.FusedStats()
		fWhy := c.FusedBailWhy()
		fBlock := c.FusedBlockWhy()
		fWhyOther := uint64(0)
		for _, v := range fWhy[3:] {
			fWhyOther += v
		}
		sum := struct {
			Firmware       string                `json:"firmware"`
			Format         string                `json:"format"`
			Cycles         uint64                `json:"cycles"`
			VirtualSeconds float64               `json:"virtual_seconds"`
			WallSeconds    float64               `json:"wall_seconds"`
			Halted         bool                  `json:"halted"`
			HaltReason     string                `json:"halt_reason,omitempty"`
			Core0PC        uint32                `json:"core0_pc"`
			Core0SP        uint32                `json:"core0_sp"`
			Core1PC        uint32                `json:"core1_pc"`
			Core1SP        uint32                `json:"core1_sp"`
			Core1Parked    bool                  `json:"core1_parked"`
			IRQs           uint64                `json:"irqs"`
			Core1Launches  uint64                `json:"core1_launches"`
			ExpectMatched  bool                  `json:"expectations_matched"`
			ExpectMissing  []string              `json:"missing_expectations,omitempty"`
			Scenario       string                `json:"scenario,omitempty"`
			ScenarioSteps  int                   `json:"scenario_steps,omitempty"`
			ScenarioStep   int                   `json:"scenario_position,omitempty"`
			ScenarioDone   bool                  `json:"scenario_done,omitempty"`
			ScenarioFailed string                `json:"scenario_failed,omitempty"`
			TimedOut       bool                  `json:"wall_timed_out"`
			ExitCode       int                   `json:"exit_code"`
			Network        []devices.NetworkInfo `json:"network,omitempty"`
			FlashPath      string                `json:"flash_path,omitempty"`
			LogicPath      string                `json:"logic_trace,omitempty"`
			Boots          uint64                `json:"boots"`
			FlashWrites    uint64                `json:"flash_writes"`
			ResetReason    string                `json:"reset_reason,omitempty"`
			BootEntry      uint32                `json:"boot_entry,omitempty"`
			PSRAMBytes     uint32                `json:"psram_bytes,omitempty"`
			PSRAMLatency   uint32                `json:"psram_latency_cycles,omitempty"`
			XIPLatency     uint32                `json:"xip_latency_cycles,omitempty"`
			FusedLines     uint64                `json:"fused_lines,omitempty"`
			FusedPulses    uint64                `json:"fused_pulses,omitempty"`
			FusedPixels    uint64                `json:"fused_pixels,omitempty"`
			FusedEngage    uint64                `json:"fused_engagements,omitempty"`
			FusedBails     uint64                `json:"fused_bails,omitempty"`
			FusedBailCfg   uint64                `json:"fused_bail_cfg,omitempty"`
			FusedBailCPU   uint64                `json:"fused_bail_cpu,omitempty"`
			FusedBailTX    uint64                `json:"fused_bail_tx,omitempty"`
			FusedBailOther uint64                `json:"fused_bail_other,omitempty"`
			FusedBlock     []uint64              `json:"fused_block,omitempty"`
			Faults         []faultSummary        `json:"faults,omitempty"`
			Trapped        bool                  `json:"trapped,omitempty"`
			Traps          []trapSummary         `json:"traps,omitempty"`
		}{
			Firmware:       *path,
			Format:         fwFormat,
			Cycles:         c.Cycles,
			VirtualSeconds: float64(c.Cycles) / 150e6,
			WallSeconds:    wall.Seconds(),
			Halted:         halted,
			Core0PC:        c.CPU0.R[15],
			Core0SP:        c.CPU0.R[13],
			Core1PC:        c.CPU1.R[15],
			Core1SP:        c.CPU1.R[13],
			Core1Parked:    c.CPU1.Parked,
			IRQs:           c.IRQCount,
			Core1Launches:  c.Core1Launches(),
			ExpectMatched:  len(missing) == 0 && len(expects.wants) > 0,
			ExpectMissing:  missing,
			Scenario:       scriptName,
			ScenarioSteps:  scriptSteps,
			ScenarioStep:   scriptPos,
			ScenarioDone:   scriptDone && scriptRunner != nil,
			ScenarioFailed: scriptFailed,
			TimedOut:       timedOut,
			ExitCode:       exitCode,
			Network:        netLog.infos(w5500, w6300, ch9120, cyw),
			FlashPath:      flashPath,
			LogicPath:      logicPath,
			Boots:          c.BootCount(),
			FlashWrites:    c.FlashWrites(),
			ResetReason:    c.LastResetReason(),
			BootEntry:      c.BootEntry(),
			PSRAMBytes:     c.PSRAMSize(),
			PSRAMLatency:   c.PSRAMLatency(),
			XIPLatency:     c.XIPLatency(),
			FusedLines:     fLines,
			FusedPulses:    fPulses,
			FusedPixels:    fPixels,
			FusedEngage:    fEng,
			FusedBails:     fBails,
			FusedBailCfg:   fWhy[0],
			FusedBailCPU:   fWhy[1],
			FusedBailTX:    fWhy[2],
			FusedBailOther: fWhyOther,
			FusedBlock:     fBlock[:],
			Faults:         faultSummaries(c),
			Trapped:        trapped,
			Traps:          trapSummaries(c),
		}
		if c.CPU0.Halted {
			sum.HaltReason = c.CPU0.HaltReason
		} else if c.CPU1.Halted {
			sum.HaltReason = c.CPU1.HaltReason
		}
		b, _ := json.MarshalIndent(sum, "", "  ")
		b = append(b, '\n')
		if err := os.WriteFile(*summaryOut, b, 0o644); err != nil {
			log.Error("summary file", slog.String("path", *summaryOut), slog.Any("err", err))
			if exitCode == 0 {
				exitCode = 1
			}
		}
	}

	// Flush a CPU profile on a successful run too. exit() also stops it, but
	// main must return normally so the deferred plugin and bridge cleanup runs.
	if stopCPUProfile != nil {
		stopCPUProfile()
		stopCPUProfile = nil
	}
	if exitCode != 0 {
		exit(exitCode)
	}
}

// writeProfileOutput writes the requested coverage/profile artefacts and logs
// a short summary. Instruction coverage needs an ELF debug view; samples alone
// still produce a valid report.
func writeProfileOutput(c *rp2350.Chip, info *debug.Info, log *slog.Logger, lcovPath, jsonPath string, top int, quiet bool) {
	data, ok := c.ProfileData()
	if !ok {
		log.Error("profile: no data collected")
		return
	}
	in := coverage.Input{
		Counts:        data.Coverage,
		Samples:       data.Samples,
		SampleCycles:  data.SampleCycles,
		ElapsedCycles: data.ElapsedCycles,
		IRQHist:       data.IRQHist[:],
		IRQSlowest:    data.IRQSlowest,
		IRQCount:      data.IRQCount,
	}
	for i := range data.Stack {
		in.Stack[i] = coverage.StackWater{
			MSPMin: data.Stack[i].MSPMin, PSPMin: data.Stack[i].PSPMin,
			MSPValid: data.Stack[i].MSPValid, PSPValid: data.Stack[i].PSPValid,
		}
	}
	var src coverage.Symbolizer
	if info != nil {
		src = info
	}
	rep := coverage.Build(src, in, func(addr uint32, size int) ([]byte, bool) {
		return c.PeekBytes(addr, size)
	})

	if lcovPath != "" {
		if info == nil {
			log.Error("coverage: no ELF debug info, writing an empty tracefile")
		}
		f, err := os.Create(lcovPath)
		if err != nil {
			log.Error("coverage", slog.String("path", lcovPath), slog.Any("err", err))
		} else {
			err = coverage.WriteLCOV(f, rep)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				log.Error("coverage", slog.String("path", lcovPath), slog.Any("err", err))
			} else if !quiet {
				log.Info("coverage saved", slog.String("path", lcovPath),
					slog.Int("lines", len(rep.Lines)),
					slog.Int("functions", len(rep.Functions)))
			}
		}
	}
	if jsonPath != "" {
		b, err := json.MarshalIndent(rep, "", "  ")
		if err == nil {
			err = os.WriteFile(jsonPath, append(b, '\n'), 0o644)
		}
		if err != nil {
			log.Error("profile", slog.String("path", jsonPath), slog.Any("err", err))
		} else if !quiet {
			log.Info("profile saved", slog.String("path", jsonPath))
		}
	}

	var coveredPct float64
	if rep.TotalInstructions > 0 {
		coveredPct = 100 * float64(rep.ExecutedInstructions) / float64(rep.TotalInstructions)
	}
	log.Info("profile",
		slog.Float64("virtual_ms", float64(rep.ElapsedCycles)/150_000),
		slog.Uint64("samples", rep.TotalSamples),
		slog.Uint64("instructions_executed", rep.ExecutedInstructions),
		slog.Uint64("instructions_total", rep.TotalInstructions),
		slog.Float64("instruction_cover_pct", coveredPct),
		slog.Uint64("irqs", rep.IRQCount),
		slog.Uint64("irq_slowest_cycles", rep.IRQSlowest))

	if top <= 0 {
		return
	}
	if top > len(rep.Functions) {
		top = len(rep.Functions)
	}
	lines := make([]string, 0, top)
	for _, f := range rep.Functions[:top] {
		var pct float64
		if rep.TotalSamples > 0 {
			pct = 100 * float64(f.Samples) / float64(rep.TotalSamples)
		} else if rep.TotalHits > 0 {
			pct = 100 * float64(f.Hits) / float64(rep.TotalHits)
		}
		lines = append(lines, fmt.Sprintf("%5.1f%% %6d samples %6d hits %s", pct, f.Samples, f.Hits, f.Name))
	}
	log.Info("profile top", slog.Any("functions", lines))
}
