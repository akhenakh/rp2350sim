package board

import (
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/akhenakh/rp2350sim/internal/automation"
	"github.com/akhenakh/rp2350sim/internal/devices"
	"github.com/akhenakh/rp2350sim/internal/devices/cyw43439"
	"github.com/akhenakh/rp2350sim/internal/faultinj"
	"github.com/akhenakh/rp2350sim/internal/otpfile"
	"github.com/akhenakh/rp2350sim/internal/trap"
	"gopkg.in/yaml.v3"
)

//go:embed boards.yaml
var embeddedBoards []byte

// BoardDef describes one selectable board and the devices attached to it.
type BoardDef struct {
	ID          string             `yaml:"id"`
	Name        string             `yaml:"name"`
	Description string             `yaml:"description"`
	LCD         *LCDDevice         `yaml:"lcd"`
	Touch       *TouchDevice       `yaml:"touch"`
	IMU         *IMUDevice         `yaml:"imu"`
	Battery     *BatteryDevice     `yaml:"battery"`
	SD          *SDDevice          `yaml:"sd"`
	Ethernet    *EthDevice         `yaml:"ethernet"`
	WS2812      *LEDDevice         `yaml:"ws2812"`
	PSRAM       *PSRAMDevice       `yaml:"psram"`
	Analog      []SignalDef        `yaml:"analog"`
	Inputs      []InputDef         `yaml:"inputs"`
	Scope       []int              `yaml:"scope"`
	Logic       *LogicDevice       `yaml:"logic"`
	Serial      []SerialDevice     `yaml:"serial"`
	I2CTCP      []I2CTCPBridge     `yaml:"i2c_tcp"`
	SPITCP      []SPITCPBridge     `yaml:"spi_tcp"`
	I2CPresets  []I2CPresetDef     `yaml:"i2c_presets"`
	SPIPresets  []SPIPresetDef     `yaml:"spi_presets"`
	OneWire     []OneWireDevice    `yaml:"onewire"`
	DHT         []DHTDevice        `yaml:"dht"`
	Ultrasonic  []UltrasonicDevice `yaml:"ultrasonic"`
	GPS         *GPSDevice         `yaml:"gps"`
	CAN         *CANDevice         `yaml:"can"`
	NRF24       *NRF24Device       `yaml:"nrf24"`
	I2CPlugins  []I2CPluginDef     `yaml:"i2c_plugins"`
	SPIPlugins  []SPIPluginDef     `yaml:"spi_plugins"`
	UARTPlugins []UARTPluginDef    `yaml:"serial_plugins"`
	Wifi        *WifiDevice        `yaml:"wifi"`
	BLE         *BLEDevice         `yaml:"ble"`
	Audio       *AudioDevice       `yaml:"audio"`
	MIDI        *MIDIDevice        `yaml:"midi"`
	OTP         *OTPDevice         `yaml:"otp"`
	// Faults are deterministic CPU triggers installed before each boot of
	// this board. Scenario `fault` steps can arm additional triggers at run
	// time.
	Faults []faultinj.Spec `yaml:"faults"`
	// Traps are sentinel PCs that should never be reached in normal execution.
	Traps []trap.Spec `yaml:"traps"`
	// Scenarios are named scripted touch/input runs. They run from the CLI
	// with -scenario NAME or from the UI's LCD tab.
	Scenarios []automation.Scenario `yaml:"scenarios"`
	// Package selects the RP2350 variant: qfn60 (RP2350A, 30 GPIOs) or
	// qfn80 (RP2350B, 48 GPIOs).
	Package string `yaml:"package"`
	// HSTX enables the DVI tab: it decodes the HSTX command stream into a
	// framebuffer for Pico DVI demos.
	HSTX bool `yaml:"hstx"`
	// FlashSizeMB is the external flash size in MiB (1, 2, 4, 8, 16 or 32).
	// Zero means the default 16 MiB. A 32 MiB part uses both QMI chip selects
	// (CS0 + CS1) and replaces PSRAM on CS1.
	FlashSizeMB int `yaml:"flash_size_mb"`
}

// FlashSizeBytes returns the board's flash size in bytes, defaulting to 16 MiB.
func (b *BoardDef) FlashSizeBytes() uint32 {
	if b == nil || b.FlashSizeMB == 0 {
		return 16 << 20
	}
	return uint32(b.FlashSizeMB) << 20
}

// MIDIDevice selects the MIDI source for the MIDI tab.
type MIDIDevice struct {
	Kind string `yaml:"kind"` // usb or uart
	UART int    `yaml:"uart"`
}

// AudioDevice selects an audio decoder for the Audio tab and WAV export.
type AudioDevice struct {
	Kind       string `yaml:"kind"` // i2s, pdm or pwm
	BCLK       int    `yaml:"bclk"`
	LRCLK      int    `yaml:"lrclk"`
	Data       int    `yaml:"data"`
	Clock      int    `yaml:"clock"`
	Pin        int    `yaml:"pin"`
	Format     string `yaml:"format"` // i2s or left (PCM5102A FMT)
	Bits       int    `yaml:"bits"`   // 0 = auto-detect for I2S
	Rate       int    `yaml:"rate"`   // 0 = auto-detect for I2S
	Decimation int    `yaml:"decimation"`
}

// SerialDevice exposes a hardware UART over TCP.
type SerialDevice struct {
	UART   int    `yaml:"uart"`
	Listen string `yaml:"listen"`
}

// I2CTCPBridge exposes one I2C bus as Bus Pirate tokens. Addrs lists the
// 7-bit targets the external device answers.
type I2CTCPBridge struct {
	Bus     int    `yaml:"bus"`
	Addrs   []int  `yaml:"addrs"`
	Listen  string `yaml:"listen"`
	Connect string `yaml:"connect"`
}

// SPITCPBridge exposes one SPI bus + chip select as Bus Pirate tokens.
type SPITCPBridge struct {
	Bus     int    `yaml:"bus"`
	CS      int    `yaml:"cs"`
	Listen  string `yaml:"listen"`
	Connect string `yaml:"connect"`
}

// OneWireDevice attaches a DS18B20-style sensor to one GPIO.
type OneWireDevice struct {
	Pin         int     `yaml:"pin"`
	Type        string  `yaml:"type"`
	Temperature float64 `yaml:"temperature"`
}

// DHTDevice attaches a DHT11/DHT22 single-wire sensor.
type DHTDevice struct {
	Pin         int     `yaml:"pin"`
	Kind        string  `yaml:"kind"`
	Humidity    float64 `yaml:"humidity"`
	Temperature float64 `yaml:"temperature"`
}

// UltrasonicDevice attaches an HC-SR04 on a trigger/echo pair.
type UltrasonicDevice struct {
	Trig       int     `yaml:"trig"`
	Echo       int     `yaml:"echo"`
	DistanceCM float64 `yaml:"distance_cm"`
}

// GPSDevice attaches a simulated NMEA source to one UART.
type GPSDevice struct {
	UART       int     `yaml:"uart"`
	Lat        float64 `yaml:"lat"`
	Lon        float64 `yaml:"lon"`
	Altitude   float64 `yaml:"altitude"`
	SpeedMPS   float64 `yaml:"speed_mps"`
	Course     float64 `yaml:"course"`
	Satellites int     `yaml:"satellites"`
	Fix        *bool   `yaml:"fix"`
	RateMS     int     `yaml:"rate_ms"`
}

// CANDevice attaches an MCP2515 controller and a responding peer.
type CANDevice struct {
	Bus     int    `yaml:"bus"`
	CS      int    `yaml:"cs"`
	INT     *int   `yaml:"int"`
	PeerID  uint32 `yaml:"peer_id"`
	ReplyID uint32 `yaml:"reply_id"`
}

// NRF24Device attaches an nRF24L01+ transceiver and its scripted radio peer.
// IRQ is optional; Channel defaults to 76. Address is an optional 3-5 byte
// peer address filter (hex); empty accepts every destination.
type NRF24Device struct {
	Bus     int    `yaml:"bus"`
	CS      int    `yaml:"cs"`
	CE      int    `yaml:"ce"`
	IRQ     *int   `yaml:"irq"`
	Channel *int   `yaml:"channel"`
	ACK     *bool  `yaml:"ack"`
	Address string `yaml:"address"`
	Addr    []byte `yaml:"-"`
}

// IRQPin returns the IRQ GPIO, or -1 when the board does not wire it.
func (d *NRF24Device) IRQPin() int {
	if d.IRQ == nil {
		return -1
	}
	return *d.IRQ
}

// AckEnabled reports the peer's default auto-ACK setting (true unless set).
func (d *NRF24Device) AckEnabled() bool { return d.ACK == nil || *d.ACK }

// ChannelValue returns the configured RF channel, defaulting to 76.
func (d *NRF24Device) ChannelValue() int {
	if d.Channel == nil {
		return 76
	}
	return *d.Channel
}

// I2CPresetDef attaches a built-in I2C device preset. Addr 0 selects the
// model's default address. Optional pins and inputs feed models that need
// them (MCP23017 interrupt, DS3231 SQW, AT24Cxx persistence).
type I2CPresetDef struct {
	Bus    int    `yaml:"bus"`
	Preset string `yaml:"preset"`
	Addr   int    `yaml:"addr"`

	Int      *int     `yaml:"int"`
	IntA     *int     `yaml:"int_a"`
	IntB     *int     `yaml:"int_b"`
	Sqw      *int     `yaml:"sqw"`
	File     string   `yaml:"file"`
	Inputs   uint16   `yaml:"inputs"`
	Pullups  uint16   `yaml:"pullups"`
	ToggleMS int      `yaml:"toggle_ms"`
	WrMS     int      `yaml:"wr_ms"`
	Temp     *float64 `yaml:"temp"`
	RH       *float64 `yaml:"rh"`
}

// SPIPresetDef attaches a built-in SPI device preset on one chip select.
type SPIPresetDef struct {
	Bus    int       `yaml:"bus"`
	CS     int       `yaml:"cs"`
	Preset string    `yaml:"preset"`
	Volts  []float64 `yaml:"volts"`
}

// PluginDef is the common part of a scripted device model. File is the
// desktop path; URL is the browser source. Config is passed to the plugin.
type PluginDef struct {
	Name   string         `yaml:"name"`
	File   string         `yaml:"file"`
	URL    string         `yaml:"url"`
	Config map[string]any `yaml:"config"`
}

// I2CPluginDef attaches a plugin at one 7-bit address.
type I2CPluginDef struct {
	PluginDef `yaml:",inline"`
	Bus       int `yaml:"bus"`
	Addr      int `yaml:"addr"`
}

// SPIPluginDef attaches a plugin on one SPI chip select.
type SPIPluginDef struct {
	PluginDef `yaml:",inline"`
	Bus       int `yaml:"bus"`
	CS        int `yaml:"cs"`
}

// UARTPluginDef attaches a serial device model to one hardware UART.
type UARTPluginDef struct {
	PluginDef `yaml:",inline"`
	UART      int            `yaml:"uart"`
	Pins      map[string]int `yaml:"pins"`
}

// BLEDevice attaches the virtual CYW43 BLE controller.
type BLEDevice struct {
	Addr     string `yaml:"addr"`
	HostWake int    `yaml:"host_wake"`
	Seed     int64  `yaml:"seed"`
}

// WifiDevice is either the CH9120 UART netdev (kind empty or ch9120) or the// on-board CYW43439 radio modelled at the gSPI pins (kind cyw43439).
type WifiDevice struct {
	Kind string `yaml:"kind"`

	// CH9120 transport.
	UART  int `yaml:"uart"`
	CFG0  int `yaml:"cfg0"`
	RST   int `yaml:"rst"`
	TCPCS int `yaml:"tcpcs"`

	// CYW43439 gSPI wiring.
	RegOn int      `yaml:"reg_on"`
	Data  int      `yaml:"data"`
	CS    int      `yaml:"cs"`
	CLK   int      `yaml:"clk"`
	MAC   string   `yaml:"mac"`
	SSID  string   `yaml:"ssid"`
	Pass  string   `yaml:"password"`
	Hosts HostDefs `yaml:"hosts"`
	// DNS is the DHCP option 6 server list; the first is the default.
	DNS []string `yaml:"dns"`
	// DNSFaults injects a per-server failure: a mode string, or {mode, delay}.
	DNSFaults map[string]DNSFaultDef `yaml:"dns_faults"`
	// DNSIPs, DNSFaultMap and HostIPs are parsed and validated at board load.
	DNSIPs         [][4]byte                     `yaml:"-"`
	DNSFaultMap    map[[4]byte]cyw43439.DNSFault `yaml:"-"`
	HostIPs        map[string][]net.IP           `yaml:"-"`
	DNSRotate      bool                          `yaml:"dns_rotate"`
	NoNet          bool                          `yaml:"no_net"`
	NoHairpin      bool                          `yaml:"no_hairpin"`
	NTPPassthrough bool                          `yaml:"ntp_passthrough"`
}

// HostDefs maps a DNS name to a literal address or a list of them in
// boards.yaml. A list is a round-robin pool when dns_rotate is enabled.
type HostDefs map[string][]string

func (h *HostDefs) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.MappingNode {
		return fmt.Errorf("hosts must be a mapping of name to address or list")
	}
	out := make(HostDefs, len(value.Content)/2)
	for i := 0; i+1 < len(value.Content); i += 2 {
		name := value.Content[i].Value
		v := value.Content[i+1]
		var addrs []string
		switch v.Kind {
		case yaml.ScalarNode:
			addrs = []string{v.Value}
		case yaml.SequenceNode:
			for _, node := range v.Content {
				if node.Kind != yaml.ScalarNode {
					return fmt.Errorf("hosts: %s: want an address or a list of addresses", name)
				}
				addrs = append(addrs, node.Value)
			}
		default:
			return fmt.Errorf("hosts: %s: want an address or a list of addresses", name)
		}
		out[name] = addrs
	}
	*h = out
	return nil
}

// DNSFaultDef is one dns_faults entry: a mode string ("drop", "servfail",
// "nxdomain") or a mapping with mode and delay.
type DNSFaultDef struct {
	Mode  string `yaml:"mode"`
	Delay string `yaml:"delay"`
}

func (f *DNSFaultDef) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		f.Mode = value.Value
		return nil
	}
	type raw DNSFaultDef
	var r raw
	if err := value.Decode(&r); err != nil {
		return err
	}
	*f = DNSFaultDef(r)
	return nil
}

func ParseMAC(s string) ([6]byte, error) {
	var out [6]byte
	if s == "" {
		return out, nil
	}
	m, err := net.ParseMAC(s)
	if err != nil || len(m) != 6 {
		return out, fmt.Errorf("invalid MAC %q", s)
	}
	copy(out[:], m)
	return out, nil
}

type LCDDevice struct {
	// Kind selects the panel transport: "st7789" (SPI + GRAM, the default)
	// or "st7701rgb" (ST7701S on a 16-bit RGB parallel bus driven by PIO,
	// with a bit-banged 9-bit init link on CS/SCK/SDA).
	Kind string `yaml:"kind"`
	SPI  int    `yaml:"spi"`
	CS   int    `yaml:"cs"`
	DC   int    `yaml:"dc"`
	RST  int    `yaml:"rst"`
	// RGB parallel wiring (kind st7701rgb only): DE/VSYNC/HSYNC/PCLK and
	// Data0, the first of sixteen consecutive data pins carrying the
	// RGB565 word, B1 first. SCK/SDA are the init link.
	SCK    int `yaml:"sck"`
	SDA    int `yaml:"sda"`
	DE     int `yaml:"de"`
	VSYNC  int `yaml:"vsync"`
	HSYNC  int `yaml:"hsync"`
	PCLK   int `yaml:"pclk"`
	Data0  int `yaml:"data0"`
	Width  int `yaml:"width"`
	Height int `yaml:"height"`
	// Rotation is the panel's logical rotation (0/90/180/270) used to map
	// pointer input back to native touch coordinates.
	Rotation  int  `yaml:"rotation"`
	Backlight *int `yaml:"backlight"`
	// BacklightInverted reports that a low PWM duty is full brightness
	// (the LCD-4 drives the LED driver's FB pin, an inverse dimming input).
	BacklightInverted bool `yaml:"backlight_inverted"`
}

// DisplayName returns the panel name for UI and MCP listings.
func (d *LCDDevice) DisplayName() string {
	if d.Kind == "st7701rgb" {
		return "ST7701 RGB"
	}
	return "ST7789"
}

// BacklightPin returns the backlight GPIO, or -1 when it is not modelled.
func (d *LCDDevice) BacklightPin() int {
	if d.Backlight == nil {
		return -1
	}
	return *d.Backlight
}

// TouchDevice is a capacitive controller on an I2C bus.
type TouchDevice struct {
	// Kind selects the controller: "cst816d" (the default) or "gt911".
	Kind     string `yaml:"kind"`
	Bus      int    `yaml:"bus"`
	Addr     int    `yaml:"addr"`
	INT      int    `yaml:"int"`
	RST      *int   `yaml:"rst"`
	Width    int    `yaml:"width"`
	Height   int    `yaml:"height"`
	Rotation int    `yaml:"rotation"`
	// Targets are named rectangles in logical display coordinates, so a
	// scenario taps "e2" instead of hard-coded panel pixels.
	Targets []automation.Target `yaml:"targets"`
}

// TouchGeometry maps the logical display frame to the controller's native
// frame. Display coordinates are the post-rotation lcd width/height.
func (b *BoardDef) TouchGeometry() automation.Geometry {
	g := automation.Geometry{}
	if b.LCD != nil {
		g.DisplayW, g.DisplayH = b.LCD.Width, b.LCD.Height
		g.Rotation = b.LCD.Rotation
		g.HasLCD = true
	}
	if b.Touch != nil {
		g.PanelW, g.PanelH = b.Touch.Width, b.Touch.Height
		if b.LCD == nil {
			g.DisplayW, g.DisplayH = b.Touch.Width, b.Touch.Height
			g.Rotation = b.Touch.Rotation
		}
	}
	return g
}

// ControllerName returns the touch chip name for UI and MCP listings.
func (d *TouchDevice) ControllerName() string {
	if d.Kind == "gt911" {
		return "GT911"
	}
	return "CST816D"
}

// RSTPin returns the shared reset GPIO, or -1 when it is not wired.
func (d *TouchDevice) RSTPin() int {
	if d.RST == nil {
		return -1
	}
	return *d.RST
}

// IMUDevice is a QMI8658 on an I2C bus.
type IMUDevice struct {
	Bus  int  `yaml:"bus"`
	Addr int  `yaml:"addr"`
	INT  int  `yaml:"int"`
	INT2 *int `yaml:"int2"`
}

// INT2Pin returns the second interrupt GPIO, or -1.
func (d *IMUDevice) INT2Pin() int {
	if d.INT2 == nil {
		return -1
	}
	return *d.INT2
}

// adcPinRange returns the ADC input pin range for a package: RP2350A
// (qfn60, the default) carries channels 0-3 on GP26-29; RP2350B (qfn80)
// carries channels 0-7 on GP40-47. Mirrors the chip model's
// adcBlock.packageChannels.
func adcPinRange(pkg string) (int, int) {
	if pkg == "qfn80" {
		return 40, 47
	}
	return 26, 29
}

// BatteryDevice is a resistor-divider battery monitor on an ADC pin.
type BatteryDevice struct {
	Pin     int     `yaml:"pin"`
	Divider float64 `yaml:"divider"`
	Volts   float64 `yaml:"volts"`
}

// SDDevice is a microSD card on a hardware SPI bus.
type SDDevice struct {
	SPI   int    `yaml:"spi"`
	CS    int    `yaml:"cs"`
	Image string `yaml:"image"`
	// Dir backs the card with a real host directory: files are packed into
	// the image at startup and firmware writes are mirrored back.
	Dir string `yaml:"dir"`
	// Format selects the host-directory filesystem ("fat16" or "fat32").
	Format string `yaml:"format"`
}

type EthDevice struct {
	Kind string `yaml:"kind"` // "w5500", "w6300" or "ch9120"
	SPI  int    `yaml:"spi"`
	CS   int    `yaml:"cs"`

	// CH9120 wiring.
	UART  int `yaml:"uart"`
	CFG0  int `yaml:"cfg0"`
	RST   int `yaml:"rst"`
	TCPCS int `yaml:"tcpcs"`
}

type LEDDevice struct {
	Pin int `yaml:"pin"`
}

// PSRAMDevice is an external QSPI PSRAM on QMI chip select 1. Latency is the
// extra virtual cycles charged per access; 0 makes it as fast as SRAM.
type PSRAMDevice struct {
	SizeMB  int `yaml:"size_mb"`
	CS      int `yaml:"cs"`
	Latency int `yaml:"latency"`
}

// LatencyCycles returns the configured access stall.
func (d *PSRAMDevice) LatencyCycles() int {
	if d.Latency < 0 {
		return 0
	}
	return d.Latency
}

// OTPDevice pre-programs the antifuse array. File and Persist are resolved
// relative to the boards.yaml directory; Seed and Source are filled by
// LoadBoards after validation.
type OTPDevice struct {
	File    string            `yaml:"file"`
	Rows    []OTPRowDef       `yaml:"rows"`
	Persist string            `yaml:"persist"`
	Seed    []otpfile.SeedRow `yaml:"-"`
	Source  string            `yaml:"-"`
}

// OTPRowDef is one inline yaml row. data is 16 bits and gets a fresh ECC;
// raw is the 24-bit fuse value written verbatim.
type OTPRowDef struct {
	Row  int     `yaml:"row"`
	Data *uint32 `yaml:"data"`
	Raw  *uint32 `yaml:"raw"`
}

// InputDef is one interactive board control on the Board tab: a momentary
// pushbutton, a slide switch, a rotary encoder, an ADC potentiometer/slider or
// the BOOTSEL button.
type InputDef struct {
	Kind string `yaml:"kind"` // button, switch, encoder, adc, bootsel
	ID   string `yaml:"id"`
	// Label is shown on the control; it defaults to the upper-cased id.
	Label string `yaml:"label"`
	// Pin is the single GPIO of a button, switch or ADC input.
	Pin int `yaml:"pin"`
	// PinA/PinB are the two quadrature lines of an encoder.
	PinA int `yaml:"pin_a"`
	PinB int `yaml:"pin_b"`
	// ActiveLow inverts the electrical level (the default, as on the Pico's
	// BOOTSEL and most breakout buttons).
	ActiveLow *bool `yaml:"active_low"`
	// Initial is the switch position at board load (true = closed/on).
	Initial bool `yaml:"initial"`
	// Volts is the initial ADC voltage; it defaults to mid-scale.
	Volts *float64 `yaml:"volts"`
	// Min, Max and Step configure an ADC slider.
	Min  float64 `yaml:"min"`
	Max  float64 `yaml:"max"`
	Step float64 `yaml:"step"`
}

// IsActiveLow reports whether the input is active low (default true).
func (d *InputDef) IsActiveLow() bool {
	return d.ActiveLow == nil || *d.ActiveLow
}

// DefaultVolts returns the initial ADC voltage (mid-scale when unset).
func (d *InputDef) DefaultVolts() float64 {
	if d.Volts != nil {
		return *d.Volts
	}
	return (d.Min + d.Max) / 2
}

// SignalDef describes a generated analog waveform on a pin (scope demo).
type SignalDef struct {
	Pin       int     `yaml:"pin"`
	Wave      string  `yaml:"wave"`
	Hz        float64 `yaml:"hz"`
	Amplitude float64 `yaml:"amplitude"`
	Offset    float64 `yaml:"offset"`
}

// LogicDevice lists the wire protocols the logic analyzer should decode.
type LogicDevice struct {
	UART *UARTDevice `yaml:"uart"`
	I2C  *I2CDevice  `yaml:"i2c"`
	SPI  *SPIDevice  `yaml:"spi"`
}

type UARTDevice struct {
	Bus  int `yaml:"bus"`
	TX   int `yaml:"tx"`
	RX   int `yaml:"rx"`
	Baud int `yaml:"baud"`
}

type I2CDevice struct {
	Bus int `yaml:"bus"`
	SDA int `yaml:"sda"`
	SCL int `yaml:"scl"`
}

type SPIDevice struct {
	Bus  int  `yaml:"bus"`
	SCK  int  `yaml:"sck"`
	MOSI int  `yaml:"mosi"`
	MISO *int `yaml:"miso"`
	CS   *int `yaml:"cs"`
}

// MISOPin returns the MISO pin, or -1 when the line is not wired.
func (d *SPIDevice) MISOPin() int {
	if d.MISO == nil {
		return -1
	}
	return *d.MISO
}

// CSPin returns the chip-select pin, or -1 when it is not wired.
func (d *SPIDevice) CSPin() int {
	if d.CS == nil {
		return -1
	}
	return *d.CS
}

// LogicPins returns the unique pins the configured protocols observe.
func (b *BoardDef) LogicPins() []int {
	seen := map[int]bool{}
	var out []int
	add := func(p int) {
		if p < 0 || p > 47 || seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	if l := b.Logic; l != nil {
		if u := l.UART; u != nil {
			add(u.TX)
			add(u.RX)
		}
		if d := l.I2C; d != nil {
			add(d.SDA)
			add(d.SCL)
		}
		if d := l.SPI; d != nil {
			add(d.SCK)
			add(d.MOSI)
			add(d.MISOPin())
			add(d.CSPin())
		}
	}
	return out
}

// ScopePins returns the default scope channels.
func (b *BoardDef) ScopePins() []int {
	if len(b.Scope) > 0 {
		return append([]int(nil), b.Scope...)
	}
	return []int{0, 1}
}

type boardFile struct {
	Boards []BoardDef `yaml:"boards"`
}

// Load reads the board list: RP2350SIM_BOARDS when set, otherwise the
// embedded boards.yaml. It validates ids and SPI assignment so a bad file
// fails at startup rather than silently attaching the wrong model.
func Load() ([]BoardDef, error) {
	if p := os.Getenv("RP2350SIM_BOARDS"); p != "" {
		return LoadFile(p)
	}
	return parseBoards(embeddedBoards, "")
}

// LoadFile reads one explicit board file. Relative device paths (SD images,
// plugin files, OTP rows) resolve against the file's directory.
func LoadFile(path string) ([]BoardDef, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("boards: %w", err)
	}
	return parseBoards(data, filepath.Dir(path))
}

// Find returns the board with id, or a list of the known ids.
func Find(boards []BoardDef, id string) (*BoardDef, error) {
	for i := range boards {
		if boards[i].ID == id {
			return &boards[i], nil
		}
	}
	ids := make([]string, len(boards))
	for i := range boards {
		ids[i] = boards[i].ID
	}
	return nil, fmt.Errorf("boards: unknown board %q (have %s)", id, strings.Join(ids, ", "))
}

// ParseYAML validates and parses a boards.yaml document. It is the exported
// form of the loader used by the MCP board tools.
func ParseYAML(data []byte, baseDir string) ([]BoardDef, error) {
	return parseBoards(data, baseDir)
}

func parseBoards(data []byte, baseDir string) ([]BoardDef, error) {
	var file boardFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("boards: %w", err)
	}
	if len(file.Boards) == 0 {
		return nil, fmt.Errorf("boards: no boards defined")
	}

	ids := map[string]bool{}
	for i := range file.Boards {
		b := &file.Boards[i]
		if b.ID == "" {
			return nil, fmt.Errorf("boards: entry %d has no id", i+1)
		}
		if ids[b.ID] {
			return nil, fmt.Errorf("boards: duplicate id %q", b.ID)
		}
		ids[b.ID] = true
		if b.Name == "" {
			b.Name = b.ID
		}
		switch b.FlashSizeMB {
		case 0, 1, 2, 4, 8, 16:
		case 32:
			if b.PSRAM != nil {
				return nil, fmt.Errorf("boards: %s: flash_size_mb 32 uses QMI chip select 1 and conflicts with psram", b.ID)
			}
		default:
			return nil, fmt.Errorf("boards: %s: flash_size_mb must be 0 (16 MiB default), 1, 2, 4, 8, 16 or 32", b.ID)
		}
		if b.OTP != nil {
			if err := PrepareOTP(b.OTP, baseDir); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
		}
		if err := faultinj.ValidateList(b.Faults); err != nil {
			return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
		}
		if err := trap.ValidateList(b.Traps); err != nil {
			return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
		}
		if b.BLE != nil {
			if b.Wifi != nil && b.Wifi.Kind == "cyw43439" {
				return nil, fmt.Errorf("boards: %s: wifi kind cyw43439 and ble are mutually exclusive", b.ID)
			}
			if b.BLE.HostWake == 0 {
				b.BLE.HostWake = 24
			}
		}
		spi := map[spiPin]string{}
		spiCS := map[int]spiPin{}
		var uartOwner [2]string
		claimUART := func(uart int, who string) error {
			if uartOwner[uart] != "" {
				return fmt.Errorf("%s and %s both use UART%d", uartOwner[uart], who, uart)
			}
			uartOwner[uart] = who
			return nil
		}
		i2cAddrs := map[struct {
			bus  int
			addr int
		}]string{}
		addI2C := func(bus, addr int, who string) error {
			if bus != 0 && bus != 1 {
				return fmt.Errorf("%s: bus must be 0 or 1", who)
			}
			if addr < 0x08 || addr > 0x77 {
				return fmt.Errorf("%s: address %#x is not 7-bit", who, addr)
			}
			key := struct {
				bus  int
				addr int
			}{bus, addr}
			if prev, ok := i2cAddrs[key]; ok {
				return fmt.Errorf("%s and %s both use I2C%d address %#x", prev, who, bus, addr)
			}
			i2cAddrs[key] = who
			return nil
		}
		if d := b.LCD; d != nil {
			switch d.Kind {
			case "", "st7789":
				d.Kind = "st7789"
				if err := validSPI(spi, spiCS, d.SPI, d.CS, "lcd"); err != nil {
					return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
				}
				if d.DC < 0 || d.RST < 0 {
					return nil, fmt.Errorf("boards: %s: lcd needs dc and rst pins", b.ID)
				}
			case "st7701rgb":
				// The init link is bit-banged on GPIO and shares its pins
				// with the CAN controller's SPI0, so this panel claims no
				// SPI bus. The sixteen data pins must fit the package.
				if d.SCK < 0 || d.SDA < 0 || d.DE < 0 || d.VSYNC < 0 || d.HSYNC < 0 || d.PCLK < 0 || d.Data0 < 0 || d.Data0 > 32 {
					return nil, fmt.Errorf("boards: %s: st7701rgb lcd needs sck, sda, de, vsync, hsync, pclk and data0 pins (data0..data0+15)", b.ID)
				}
			default:
				return nil, fmt.Errorf("boards: %s: unknown lcd kind %q", b.ID, d.Kind)
			}
			if d.Width <= 0 || d.Height <= 0 {
				return nil, fmt.Errorf("boards: %s: lcd needs positive width and height", b.ID)
			}
			if d.Rotation != 0 && d.Rotation != 90 && d.Rotation != 180 && d.Rotation != 270 {
				return nil, fmt.Errorf("boards: %s: lcd rotation must be 0, 90, 180 or 270", b.ID)
			}
		}
		if d := b.Touch; d != nil {
			switch d.Kind {
			case "":
				d.Kind = "cst816d"
			case "cst816d", "gt911":
			default:
				return nil, fmt.Errorf("boards: %s: unknown touch kind %q", b.ID, d.Kind)
			}
			if d.Bus != 0 && d.Bus != 1 {
				return nil, fmt.Errorf("boards: %s: touch bus must be 0 or 1", b.ID)
			}
			if err := addI2C(d.Bus, d.Addr, "touch"); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
			if d.Width <= 0 || d.Height <= 0 {
				return nil, fmt.Errorf("boards: %s: touch needs width and height", b.ID)
			}
			if d.Rotation != 0 && d.Rotation != 90 && d.Rotation != 180 && d.Rotation != 270 {
				return nil, fmt.Errorf("boards: %s: touch rotation must be 0, 90, 180 or 270", b.ID)
			}
			if d.INT < 0 {
				return nil, fmt.Errorf("boards: %s: touch needs an interrupt pin", b.ID)
			}
			if lcd := b.LCD; lcd != nil {
				w, h := lcd.Width, lcd.Height
				if lcd.Rotation == 90 || lcd.Rotation == 270 {
					w, h = h, w
				}
				if d.Width != w || d.Height != h {
					return nil, fmt.Errorf("boards: %s: touch geometry %dx%d does not match native LCD %dx%d", b.ID, d.Width, d.Height, w, h)
				}
			}
		}
		if d := b.IMU; d != nil {
			if d.Bus != 0 && d.Bus != 1 {
				return nil, fmt.Errorf("boards: %s: imu bus must be 0 or 1", b.ID)
			}
			if err := addI2C(d.Bus, d.Addr, "imu"); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
			if d.INT < 0 {
				return nil, fmt.Errorf("boards: %s: imu needs an interrupt pin", b.ID)
			}
		}
		if d := b.Battery; d != nil {
			if lo, hi := adcPinRange(b.Package); d.Pin < lo || d.Pin > hi {
				return nil, fmt.Errorf("boards: %s: battery pin must be an ADC pin (%d-%d)", b.ID, lo, hi)
			}
			if d.Divider <= 0 {
				d.Divider = 1
			}
			if d.Volts <= 0 {
				d.Volts = 3.9
			}
		}
		if d := b.Ethernet; d != nil {
			switch d.Kind {
			case "":
				d.Kind = "w5500"
			case "w5500", "w6300":
				if err := validSPI(spi, spiCS, d.SPI, d.CS, "ethernet"); err != nil {
					return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
				}
			case "ch9120":
				if d.UART < 0 || d.UART > 1 {
					return nil, fmt.Errorf("boards: %s: ch9120 uart must be 0 or 1", b.ID)
				}
				if err := claimUART(d.UART, "ethernet ch9120"); err != nil {
					return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
				}
			default:
				return nil, fmt.Errorf("boards: %s: unknown ethernet kind %q", b.ID, d.Kind)
			}
		}
		if d := b.SD; d != nil {
			if err := validSPI(spi, spiCS, d.SPI, d.CS, "sd"); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
			if d.Image != "" && d.Dir != "" {
				return nil, fmt.Errorf("boards: %s: sd image and dir are mutually exclusive", b.ID)
			}
			if d.Format != "" && d.Format != "fat16" && d.Format != "fat32" {
				return nil, fmt.Errorf("boards: %s: sd format %q must be fat16 or fat32", b.ID, d.Format)
			}
			if d.Dir != "" {
				d.Dir = expandPath(d.Dir)
				if !filepath.IsAbs(d.Dir) && baseDir != "" {
					d.Dir = filepath.Join(baseDir, d.Dir)
				}
			}
			if d.Image != "" {
				d.Image = expandPath(d.Image)
				if !filepath.IsAbs(d.Image) && baseDir != "" {
					d.Image = filepath.Join(baseDir, d.Image)
				}
			}
		}
		for _, sd := range b.Serial {
			if sd.UART < 0 || sd.UART > 1 {
				return nil, fmt.Errorf("boards: %s: serial uart must be 0 or 1", b.ID)
			}
			// An empty listen address means 127.0.0.1:0 (kernel-chosen port).
		}
		if d := b.Audio; d != nil {
			pinOK := func(p int) bool { return p >= 0 && p <= 47 }
			audioPins := map[int]bool{}
			addAudioPin := func(p int) error {
				if !pinOK(p) {
					return fmt.Errorf("invalid GPIO %d", p)
				}
				if audioPins[p] {
					return fmt.Errorf("audio pins must be distinct")
				}
				audioPins[p] = true
				return nil
			}
			var pins []int
			switch d.Kind {
			case "i2s":
				pins = []int{d.BCLK, d.LRCLK, d.Data}
			case "pdm":
				pins = []int{d.Data, d.Clock}
			case "pwm":
				pins = []int{d.Pin}
			default:
				return nil, fmt.Errorf("boards: %s: unknown audio kind %q", b.ID, d.Kind)
			}
			for _, pin := range pins {
				if err := addAudioPin(pin); err != nil {
					return nil, fmt.Errorf("boards: %s: audio %s: %w", b.ID, d.Kind, err)
				}
			}
			switch strings.ToLower(d.Format) {
			case "", "i2s", "philips":
				d.Format = "i2s"
			case "left", "lj", "left-justified", "leftjustified":
				d.Format = "left"
			default:
				return nil, fmt.Errorf("boards: %s: audio format must be i2s or left", b.ID)
			}
			if d.Kind != "i2s" && d.Format != "i2s" {
				return nil, fmt.Errorf("boards: %s: audio format only applies to kind i2s", b.ID)
			}
			if d.Bits < 0 || d.Bits > 32 {
				return nil, fmt.Errorf("boards: %s: audio bits must be 0 (auto) or 1..32", b.ID)
			}
			if d.Kind == "i2s" {
				// Zero selects automatic slot-width and rate detection, as
				// the PCM5102A does.
			} else {
				if d.Bits == 0 {
					d.Bits = 16
				}
				if d.Rate <= 0 {
					d.Rate = 48000
				}
			}
			if d.Rate < 0 || d.Rate > 384000 {
				return nil, fmt.Errorf("boards: %s: audio rate must be 0 (auto) or 1..384000", b.ID)
			}
			if d.Decimation <= 0 {
				d.Decimation = 64
			}
		}
		if d := b.MIDI; d != nil {
			switch d.Kind {
			case "usb":
			case "uart":
				if d.UART < 0 || d.UART > 1 {
					return nil, fmt.Errorf("boards: %s: midi uart must be 0 or 1", b.ID)
				}
			default:
				return nil, fmt.Errorf("boards: %s: unknown midi kind %q", b.ID, d.Kind)
			}
		}
		switch b.Package {
		case "":
			b.Package = "qfn60"
		case "qfn60", "qfn80":
		default:
			return nil, fmt.Errorf("boards: %s: unknown package %q (qfn60 or qfn80)", b.ID, b.Package)
		}
		maxPin := 29
		if b.Package == "qfn80" {
			maxPin = 47
		}
		pinInPackage := func(pin int) bool { return pin >= 0 && pin <= maxPin }
		seenOneWire := map[int]bool{}
		for i := range b.OneWire {
			d := &b.OneWire[i]
			if !pinInPackage(d.Pin) {
				return nil, fmt.Errorf("boards: %s: onewire pin must be 0..%d", b.ID, maxPin)
			}
			if d.Type != "" && d.Type != "ds18b20" {
				return nil, fmt.Errorf("boards: %s: unknown onewire device %q", b.ID, d.Type)
			}
			if seenOneWire[d.Pin] {
				return nil, fmt.Errorf("boards: %s: onewire pin %d used twice", b.ID, d.Pin)
			}
			seenOneWire[d.Pin] = true
			d.Type = "ds18b20"
			if d.Temperature == 0 {
				d.Temperature = 22.5
			}
		}
		if g := b.GPS; g != nil {
			if g.UART < 0 || g.UART > 1 {
				return nil, fmt.Errorf("boards: %s: gps uart must be 0 or 1", b.ID)
			}
			if g.Lat == 0 && g.Lon == 0 {
				g.Lat, g.Lon = 45.5017, -73.5673
			}
			if g.Satellites == 0 {
				g.Satellites = 9
			}
			if g.RateMS == 0 {
				g.RateMS = 1000
			}
			if g.RateMS < 50 {
				return nil, fmt.Errorf("boards: %s: gps rate_ms must be >= 50", b.ID)
			}
			if err := claimUART(g.UART, "gps"); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
		}
		if can := b.CAN; can != nil {
			if can.Bus != 0 && can.Bus != 1 {
				return nil, fmt.Errorf("boards: %s: can bus must be 0 or 1", b.ID)
			}
			if !pinInPackage(can.CS) {
				return nil, fmt.Errorf("boards: %s: can CS must be 0..%d", b.ID, maxPin)
			}
			if can.INT != nil && !pinInPackage(*can.INT) {
				return nil, fmt.Errorf("boards: %s: can INT must be 0..%d", b.ID, maxPin)
			}
			if can.PeerID == 0 {
				can.PeerID = 0x123
			}
			if can.ReplyID == 0 {
				can.ReplyID = can.PeerID + 1
			}
		}
		if d := b.NRF24; d != nil {
			if err := validSPI(spi, spiCS, d.Bus, d.CS, "nrf24"); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
			if !pinInPackage(d.CS) || !pinInPackage(d.CE) {
				return nil, fmt.Errorf("boards: %s: nrf24 cs and ce must be 0..%d", b.ID, maxPin)
			}
			if d.IRQ != nil && !pinInPackage(*d.IRQ) {
				return nil, fmt.Errorf("boards: %s: nrf24 irq must be 0..%d", b.ID, maxPin)
			}
			if d.CS == d.CE || (d.IRQ != nil && (*d.IRQ == d.CS || *d.IRQ == d.CE)) {
				return nil, fmt.Errorf("boards: %s: nrf24 cs, ce and irq must be distinct pins", b.ID)
			}
			if d.Channel != nil && (*d.Channel < 0 || *d.Channel > 127) {
				return nil, fmt.Errorf("boards: %s: nrf24 channel must be 0..127", b.ID)
			}
			if d.Address != "" {
				addr, err := parseNRF24Address(d.Address)
				if err != nil {
					return nil, fmt.Errorf("boards: %s: nrf24 address: %w", b.ID, err)
				}
				d.Addr = addr
			}
		}
		for i := range b.DHT {
			d := &b.DHT[i]
			if !pinInPackage(d.Pin) {
				return nil, fmt.Errorf("boards: %s: dht pin must be 0..%d", b.ID, maxPin)
			}
			if d.Kind == "" {
				d.Kind = "dht22"
			}
			if d.Kind != "dht11" && d.Kind != "dht22" {
				return nil, fmt.Errorf("boards: %s: unknown dht kind %q", b.ID, d.Kind)
			}
			if d.Humidity == 0 {
				d.Humidity = 45
			}
			if d.Temperature == 0 {
				d.Temperature = 23
			}
		}
		seenUltrasonic := map[int]bool{}
		for i := range b.Ultrasonic {
			d := &b.Ultrasonic[i]
			if !pinInPackage(d.Trig) || !pinInPackage(d.Echo) || d.Trig == d.Echo {
				return nil, fmt.Errorf("boards: %s: invalid ultrasonic pins", b.ID)
			}
			if seenUltrasonic[d.Trig] || seenUltrasonic[d.Echo] {
				return nil, fmt.Errorf("boards: %s: ultrasonic pin reused", b.ID)
			}
			seenUltrasonic[d.Trig], seenUltrasonic[d.Echo] = true, true
			if d.DistanceCM == 0 {
				d.DistanceCM = 100
			}
		}
		for i := range b.I2CTCP {
			br := &b.I2CTCP[i]
			if len(br.Addrs) == 0 {
				return nil, fmt.Errorf("boards: %s: i2c_tcp needs at least one address", b.ID)
			}
			if br.Listen != "" && br.Connect != "" {
				return nil, fmt.Errorf("boards: %s: i2c_tcp listen and connect are mutually exclusive", b.ID)
			}
			for _, addr := range br.Addrs {
				if err := addI2C(br.Bus, addr, "i2c_tcp"); err != nil {
					return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
				}
			}
		}
		for _, br := range b.SPITCP {
			if err := validSPI(spi, spiCS, br.Bus, br.CS, "spi_tcp"); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
			if br.Listen != "" && br.Connect != "" {
				return nil, fmt.Errorf("boards: %s: spi_tcp listen and connect are mutually exclusive", b.ID)
			}
		}
		for i := range b.I2CPresets {
			p := &b.I2CPresets[i]
			info, ok := devices.FindBusPreset(p.Preset)
			if !ok {
				return nil, fmt.Errorf("boards: %s: unknown i2c preset %q", b.ID, p.Preset)
			}
			if info.Kind != devices.BusI2C {
				return nil, fmt.Errorf("boards: %s: preset %q is not an I2C device", b.ID, p.Preset)
			}
			p.Preset = info.Name
			if p.Bus != 0 && p.Bus != 1 {
				return nil, fmt.Errorf("boards: %s: i2c preset %s bus must be 0 or 1", b.ID, p.Preset)
			}
			if p.Addr == 0 {
				p.Addr = int(info.Addresses[0])
			}
			supported := false
			for _, a := range info.Addresses {
				if p.Addr == int(a) {
					supported = true
					break
				}
			}
			if !supported {
				return nil, fmt.Errorf("boards: %s: preset %s does not implement address %#x", b.ID, p.Preset, p.Addr)
			}
			for name, pin := range map[string]*int{
				"int": p.Int, "int_a": p.IntA, "int_b": p.IntB, "sqw": p.Sqw,
			} {
				if pin != nil && !pinInPackage(*pin) {
					return nil, fmt.Errorf("boards: %s: preset %s %s pin GP%d is outside the package", b.ID, p.Preset, name, *pin)
				}
			}
			if p.File != "" {
				p.File = resolveBoardPath(p.File, baseDir)
			}
			if p.WrMS < 0 || p.WrMS > 100 {
				return nil, fmt.Errorf("boards: %s: preset %s wr_ms must be 0..100", b.ID, p.Preset)
			}
			if p.ToggleMS < 0 {
				return nil, fmt.Errorf("boards: %s: preset %s toggle_ms must not be negative", b.ID, p.Preset)
			}
			if err := addI2C(p.Bus, p.Addr, "preset "+p.Preset); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
		}
		for i := range b.SPIPresets {
			p := &b.SPIPresets[i]
			info, ok := devices.FindBusPreset(p.Preset)
			if !ok {
				return nil, fmt.Errorf("boards: %s: unknown spi preset %q", b.ID, p.Preset)
			}
			if info.Kind != devices.BusSPI {
				return nil, fmt.Errorf("boards: %s: preset %q is not an SPI device", b.ID, p.Preset)
			}
			p.Preset = info.Name
			if err := validSPI(spi, spiCS, p.Bus, p.CS, "spi preset "+p.Preset); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
			for _, v := range p.Volts {
				if v < 0 || v > 5 {
					return nil, fmt.Errorf("boards: %s: preset %s volts must be 0..5", b.ID, p.Preset)
				}
			}
		}
		for i := range b.I2CPlugins {
			d := &b.I2CPlugins[i]
			if d.Bus != 0 && d.Bus != 1 {
				return nil, fmt.Errorf("boards: %s: i2c plugin bus must be 0 or 1", b.ID)
			}
			if d.Addr < 0x08 || d.Addr > 0x77 {
				return nil, fmt.Errorf("boards: %s: i2c plugin address %#x is not 7-bit", b.ID, d.Addr)
			}
			if err := preparePlugin(&d.PluginDef, baseDir); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
			if err := addI2C(d.Bus, d.Addr, "plugin "+d.Name); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
		}
		for i := range b.SPIPlugins {
			d := &b.SPIPlugins[i]
			if err := validSPI(spi, spiCS, d.Bus, d.CS, "plugin "+d.Name); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
			if err := preparePlugin(&d.PluginDef, baseDir); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
		}
		for i := range b.UARTPlugins {
			d := &b.UARTPlugins[i]
			if d.UART < 0 || d.UART > 1 {
				return nil, fmt.Errorf("boards: %s: uart plugin uart must be 0 or 1", b.ID)
			}
			if err := preparePlugin(&d.PluginDef, baseDir); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
			if err := claimUART(d.UART, "plugin "+d.Name); err != nil {
				return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
			}
			pluginPins := map[int]string{}
			for name, pin := range d.Pins {
				if !pinInPackage(pin) {
					return nil, fmt.Errorf("boards: %s: uart plugin %s pin %q must be 0..%d", b.ID, d.Name, name, maxPin)
				}
				if prev, ok := pluginPins[pin]; ok {
					return nil, fmt.Errorf("boards: %s: uart plugin %s pins %s and %s both use GP%d", b.ID, d.Name, prev, name, pin)
				}
				pluginPins[pin] = name
			}
		}
		if w := b.Wifi; w != nil {
			switch w.Kind {
			case "", "ch9120":
				if w.UART < 0 || w.UART > 1 {
					return nil, fmt.Errorf("boards: %s: wifi uart must be 0 or 1", b.ID)
				}
				if err := claimUART(w.UART, "wifi"); err != nil {
					return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
				}
			case "cyw43439":
				for name, pin := range map[string]int{
					"reg_on": w.RegOn, "data": w.Data, "cs": w.CS, "clk": w.CLK,
				} {
					if pin < 0 || pin > maxPin {
						return nil, fmt.Errorf("boards: %s: cyw43439 %s pin %d must be 0..%d", b.ID, name, pin, maxPin)
					}
				}
				if _, err := ParseMAC(w.MAC); err != nil {
					return nil, fmt.Errorf("boards: %s: cyw43439 mac: %w", b.ID, err)
				}
				if len(w.Hosts) > 0 {
					parsed := make(map[string][]net.IP, len(w.Hosts))
					for name, addrs := range w.Hosts {
						if name == "" {
							return nil, fmt.Errorf("boards: %s: cyw43439 host name must not be empty", b.ID)
						}
						for _, addr := range addrs {
							ip := net.ParseIP(addr)
							if ip == nil {
								return nil, fmt.Errorf("boards: %s: cyw43439 host %s: invalid address %q", b.ID, name, addr)
							}
							parsed[name] = append(parsed[name], ip)
						}
					}
					w.HostIPs = parsed
				}
				for _, addr := range w.DNS {
					v4 := net.ParseIP(addr).To4()
					if v4 == nil {
						return nil, fmt.Errorf("boards: %s: cyw43439 dns: %q is not an IPv4 address", b.ID, addr)
					}
					var a [4]byte
					copy(a[:], v4)
					w.DNSIPs = append(w.DNSIPs, a)
				}
				if len(w.DNSFaults) > 0 {
					faults := make(map[[4]byte]cyw43439.DNSFault, len(w.DNSFaults))
					for addr, def := range w.DNSFaults {
						v4 := net.ParseIP(addr).To4()
						if v4 == nil {
							return nil, fmt.Errorf("boards: %s: cyw43439 dns_faults: %q is not an IPv4 address", b.ID, addr)
						}
						var a [4]byte
						copy(a[:], v4)
						fault := cyw43439.DNSFault{Mode: def.Mode}
						switch def.Mode {
						case "drop", "servfail", "nxdomain":
							if def.Delay != "" {
								return nil, fmt.Errorf("boards: %s: cyw43439 dns_faults: %s: delay needs the delay mode", b.ID, addr)
							}
						case "delay", "":
							d, err := time.ParseDuration(def.Delay)
							if err != nil {
								return nil, fmt.Errorf("boards: %s: cyw43439 dns_faults: %s: invalid delay %q", b.ID, addr, def.Delay)
							}
							fault.Mode = "delay"
							fault.Delay = d
						default:
							return nil, fmt.Errorf("boards: %s: cyw43439 dns_faults: %s: unknown mode %q", b.ID, addr, def.Mode)
						}
						faults[a] = fault
					}
					w.DNSFaultMap = faults
				}
			default:
				return nil, fmt.Errorf("boards: %s: unknown wifi kind %q", b.ID, w.Kind)
			}
		}
		if p := b.PSRAM; p != nil {
			if p.SizeMB <= 0 || p.SizeMB > 16 || p.SizeMB&(p.SizeMB-1) != 0 {
				return nil, fmt.Errorf("boards: %s: psram size_mb must be 1, 2, 4, 8 or 16", b.ID)
			}
			if p.CS < 0 || p.CS > 47 {
				return nil, fmt.Errorf("boards: %s: psram cs must be a GPIO number", b.ID)
			}
			if p.Latency < 0 {
				return nil, fmt.Errorf("boards: %s: psram latency must not be negative", b.ID)
			}
		}
		if len(b.Scope) > devices.MaxTraceChannels {
			return nil, fmt.Errorf("boards: %s: scope supports at most %d pins", b.ID, devices.MaxTraceChannels)
		}
		seenScope := map[int]bool{}
		for _, pin := range b.Scope {
			if !pinInPackage(pin) || seenScope[pin] {
				return nil, fmt.Errorf("boards: %s: invalid or duplicate scope pin GP%d", b.ID, pin)
			}
			seenScope[pin] = true
		}
		if l := b.Logic; l != nil {
			logicPin := func(pin int, optional bool) error {
				if pin == -1 && optional {
					return nil
				}
				if !pinInPackage(pin) {
					return fmt.Errorf("GP%d is outside the selected package", pin)
				}
				return nil
			}
			if u := l.UART; u != nil {
				if u.Bus != 0 && u.Bus != 1 {
					return nil, fmt.Errorf("boards: %s: logic uart bus must be 0 or 1", b.ID)
				}
				if u.Baud <= 0 {
					return nil, fmt.Errorf("boards: %s: logic uart baud must be positive", b.ID)
				}
				if err := logicPin(u.TX, false); err != nil {
					return nil, fmt.Errorf("boards: %s: logic uart tx: %w", b.ID, err)
				}
				if err := logicPin(u.RX, false); err != nil {
					return nil, fmt.Errorf("boards: %s: logic uart rx: %w", b.ID, err)
				}
			}
			if d := l.I2C; d != nil {
				if d.Bus != 0 && d.Bus != 1 {
					return nil, fmt.Errorf("boards: %s: logic i2c bus must be 0 or 1", b.ID)
				}
				for _, pin := range []int{d.SDA, d.SCL} {
					if err := logicPin(pin, false); err != nil {
						return nil, fmt.Errorf("boards: %s: logic i2c: %w", b.ID, err)
					}
				}
			}
			if d := l.SPI; d != nil {
				if d.Bus != 0 && d.Bus != 1 {
					return nil, fmt.Errorf("boards: %s: logic spi bus must be 0 or 1", b.ID)
				}
				if err := logicPin(d.SCK, false); err != nil {
					return nil, fmt.Errorf("boards: %s: logic spi sck: %w", b.ID, err)
				}
				if err := logicPin(d.MOSI, false); err != nil {
					return nil, fmt.Errorf("boards: %s: logic spi mosi: %w", b.ID, err)
				}
				if err := logicPin(d.MISOPin(), true); err != nil {
					return nil, fmt.Errorf("boards: %s: logic spi miso: %w", b.ID, err)
				}
				if err := logicPin(d.CSPin(), true); err != nil {
					return nil, fmt.Errorf("boards: %s: logic spi cs: %w", b.ID, err)
				}
			}
		}
		devicePins := map[int]string{}
		devicePinErr := ""
		addDevicePin := func(who string, pin int) {
			if pin < 0 {
				return
			}
			if pin > maxPin {
				if devicePinErr == "" {
					devicePinErr = fmt.Sprintf("%s pin GP%d is outside the selected package", who, pin)
				}
				return
			}
			if prev, ok := devicePins[pin]; ok {
				// The Touch-LCD-2 wires the panel and the touch controller to
				// one reset line; both resets legitimately share that GPIO.
				if (prev == "lcd rst" && who == "touch rst") ||
					(prev == "touch rst" && who == "lcd rst") {
					devicePins[pin] = prev + " / " + who
					return
				}
				if devicePinErr == "" {
					devicePinErr = fmt.Sprintf("%s conflicts with %s on GP%d", who, prev, pin)
				}
				return
			}
			devicePins[pin] = who
		}
		if d := b.LCD; d != nil {
			addDevicePin("lcd cs", d.CS)
			addDevicePin("lcd rst", d.RST)
			if d.Kind == "st7701rgb" {
				addDevicePin("lcd sck", d.SCK)
				addDevicePin("lcd sda", d.SDA)
				addDevicePin("lcd de", d.DE)
				addDevicePin("lcd vsync", d.VSYNC)
				addDevicePin("lcd hsync", d.HSYNC)
				addDevicePin("lcd pclk", d.PCLK)
				for i := range 16 {
					addDevicePin("lcd data", d.Data0+i)
				}
			} else {
				addDevicePin("lcd dc", d.DC)
			}
			addDevicePin("lcd backlight", d.BacklightPin())
		}
		if d := b.Touch; d != nil {
			addDevicePin("touch int", d.INT)
			addDevicePin("touch rst", d.RSTPin())
		}
		if d := b.IMU; d != nil {
			addDevicePin("imu int", d.INT)
			addDevicePin("imu int2", d.INT2Pin())
		}
		if d := b.SD; d != nil {
			addDevicePin("sd cs", d.CS)
		}
		if d := b.Ethernet; d != nil {
			if d.Kind == "ch9120" {
				addDevicePin("ch9120 cfg0", d.CFG0)
				addDevicePin("ch9120 rst", d.RST)
				addDevicePin("ch9120 tcpcs", d.TCPCS)
			} else {
				addDevicePin("ethernet cs", d.CS)
			}
		}
		if w := b.Wifi; w != nil && w.Kind == "cyw43439" {
			addDevicePin("wifi reg_on", w.RegOn)
			addDevicePin("wifi data", w.Data)
			addDevicePin("wifi cs", w.CS)
			addDevicePin("wifi clk", w.CLK)
		}
		if d := b.WS2812; d != nil {
			if d.Pin < 0 {
				return nil, fmt.Errorf("boards: %s: ws2812 needs a pin", b.ID)
			}
			addDevicePin("ws2812", d.Pin)
		}
		if d := b.BLE; d != nil {
			addDevicePin("ble host_wake", d.HostWake)
		}
		if d := b.PSRAM; d != nil {
			addDevicePin("psram cs", d.CS)
		}
		for _, p := range b.SPIPresets {
			addDevicePin("preset "+p.Preset+" cs", p.CS)
		}
		for _, d := range b.OneWire {
			addDevicePin("onewire", d.Pin)
		}
		for _, d := range b.DHT {
			addDevicePin("dht", d.Pin)
		}
		for _, d := range b.Ultrasonic {
			addDevicePin("ultrasonic trig", d.Trig)
			addDevicePin("ultrasonic echo", d.Echo)
		}
		if can := b.CAN; can != nil {
			addDevicePin("can cs", can.CS)
			if can.INT != nil {
				addDevicePin("can int", *can.INT)
			}
		}
		if d := b.NRF24; d != nil {
			addDevicePin("nrf24 cs", d.CS)
			addDevicePin("nrf24 ce", d.CE)
			addDevicePin("nrf24 irq", d.IRQPin())
		}
		for _, d := range b.UARTPlugins {
			for name, pin := range d.Pins {
				addDevicePin("uart plugin "+d.Name+" "+name, pin)
			}
		}
		if d := b.Battery; d != nil {
			addDevicePin("battery", d.Pin)
		}
		for i, src := range b.Analog {
			if !pinInPackage(src.Pin) {
				return nil, fmt.Errorf("boards: %s: analog %d pin must be 0..%d", b.ID, i+1, maxPin)
			}
			addDevicePin("analog", src.Pin)
		}
		if d := b.Audio; d != nil {
			var pins []int
			switch d.Kind {
			case "i2s":
				pins = []int{d.BCLK, d.LRCLK, d.Data}
			case "pdm":
				pins = []int{d.Data, d.Clock}
			case "pwm":
				pins = []int{d.Pin}
			}
			for _, pin := range pins {
				if owner, ok := devicePins[pin]; ok {
					return nil, fmt.Errorf("boards: %s: audio pin GP%d conflicts with %s", b.ID, pin, owner)
				}
			}
			switch d.Kind {
			case "i2s":
				addDevicePin("audio bclk", d.BCLK)
				addDevicePin("audio lrclk", d.LRCLK)
				addDevicePin("audio data", d.Data)
			case "pdm":
				addDevicePin("audio data", d.Data)
				addDevicePin("audio clock", d.Clock)
			case "pwm":
				addDevicePin("audio pwm", d.Pin)
			}
		}
		if devicePinErr != "" {
			return nil, fmt.Errorf("boards: %s: %s", b.ID, devicePinErr)
		}
		usedPins := map[int]string{}
		checkPin := func(who string, pin int) error {
			if pin < 0 || pin > maxPin {
				return fmt.Errorf("%s pin must be 0..%d", who, maxPin)
			}
			if owner, ok := devicePins[pin]; ok {
				return fmt.Errorf("%s conflicts with %s on GP%d", who, owner, pin)
			}
			if prev, ok := usedPins[pin]; ok {
				return fmt.Errorf("%s and %s both use GP%d", prev, who, pin)
			}
			usedPins[pin] = who
			return nil
		}
		inputIDs := map[string]bool{}
		bootselCount := 0
		for i := range b.Inputs {
			in := &b.Inputs[i]
			kind := strings.ToLower(strings.TrimSpace(in.Kind))
			switch kind {
			case "pushbutton", "button", "btn":
				kind = "button"
			case "switch", "slide", "toggle":
				kind = "switch"
			case "encoder", "rotary":
				kind = "encoder"
			case "adc", "pot", "potentiometer", "slider":
				kind = "adc"
			case "bootsel", "boot":
				kind = "bootsel"
			default:
				return nil, fmt.Errorf("boards: %s: unknown input kind %q", b.ID, in.Kind)
			}
			in.Kind = kind
			if in.ID == "" {
				return nil, fmt.Errorf("boards: %s: input %d has no id", b.ID, i+1)
			}
			if inputIDs[in.ID] {
				return nil, fmt.Errorf("boards: %s: duplicate input id %q", b.ID, in.ID)
			}
			inputIDs[in.ID] = true
			if in.Label == "" {
				in.Label = strings.ToUpper(in.ID)
			}
			switch kind {
			case "button", "switch":
				if err := checkPin(in.ID, in.Pin); err != nil {
					return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
				}
			case "encoder":
				if in.PinA == in.PinB {
					return nil, fmt.Errorf("boards: %s: encoder %s needs two different pins", b.ID, in.ID)
				}
				if err := checkPin(in.ID+" A", in.PinA); err != nil {
					return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
				}
				if err := checkPin(in.ID+" B", in.PinB); err != nil {
					return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
				}
			case "adc":
				if lo, hi := adcPinRange(b.Package); in.Pin < lo || in.Pin > hi {
					return nil, fmt.Errorf("boards: %s: adc %s pin must be %d..%d", b.ID, in.ID, lo, hi)
				}
				if err := checkPin(in.ID, in.Pin); err != nil {
					return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
				}
				if in.Max <= 0 {
					in.Max = 3.3
				}
				in.Min = max(in.Min, 0)
				in.Max = min(in.Max, 3.3)
				if in.Max <= in.Min {
					return nil, fmt.Errorf("boards: %s: adc %s range must be inside 0..3.3 V", b.ID, in.ID)
				}
				if in.Step <= 0 {
					in.Step = 0.01
				}
				if in.Volts != nil {
					v := min(max(*in.Volts, in.Min), in.Max)
					in.Volts = &v
				}
			case "bootsel":
				bootselCount++
				if bootselCount > 1 {
					return nil, fmt.Errorf("boards: %s: only one bootsel input is allowed", b.ID)
				}
			}
		}
		if bootselCount == 0 {
			// Every Pico-style board has a BOOTSEL button on QSPI_SS; make it
			// available without repeating it in every board entry.
			if inputIDs["bootsel"] {
				return nil, fmt.Errorf("boards: %s: input id \"bootsel\" is reserved", b.ID)
			}
			b.Inputs = append(b.Inputs, InputDef{Kind: "bootsel", ID: "bootsel", Label: "BOOTSEL"})
		}
		if err := prepareAutomation(b); err != nil {
			return nil, fmt.Errorf("boards: %s: %w", b.ID, err)
		}
	}
	return file.Boards, nil
}

// prepareAutomation validates touch targets and compiles every scenario.
// Compiling here means -check-boards and the UI editor catch a bad target or
// input reference at load time, not in the middle of a run.
func prepareAutomation(b *BoardDef) error {
	if b.Touch == nil && len(b.Scenarios) == 0 {
		return nil
	}
	geom := b.TouchGeometry()
	var targets []automation.Target
	if b.Touch != nil {
		targets = b.Touch.Targets
		seen := map[string]bool{}
		for i := range targets {
			t := &targets[i]
			if t.ID == "" {
				return fmt.Errorf("touch target %d has no id", i+1)
			}
			if seen[t.ID] {
				return fmt.Errorf("duplicate touch target %q", t.ID)
			}
			seen[t.ID] = true
			if t.Label == "" {
				t.Label = t.ID
			}
			if geom.Valid() {
				if t.W <= 0 || t.H <= 0 {
					return fmt.Errorf("touch target %q needs a positive width and height", t.ID)
				}
				if t.X < 0 || t.Y < 0 || t.X+t.W > geom.DisplayW || t.Y+t.H > geom.DisplayH {
					return fmt.Errorf("touch target %q %d,%d %dx%d is outside the %dx%d display",
						t.ID, t.X, t.Y, t.W, t.H, geom.DisplayW, geom.DisplayH)
				}
			}
		}
	}
	if len(b.Scenarios) == 0 {
		return nil
	}
	inputs := make(map[string]string, len(b.Inputs))
	for i := range b.Inputs {
		inputs[b.Inputs[i].ID] = b.Inputs[i].Kind
	}
	names := map[string]bool{}
	for i := range b.Scenarios {
		sc := &b.Scenarios[i]
		if sc.Name == "" {
			return fmt.Errorf("scenario %d has no name", i+1)
		}
		if names[sc.Name] {
			return fmt.Errorf("duplicate scenario %q", sc.Name)
		}
		names[sc.Name] = true
		if len(sc.Steps) == 0 {
			return fmt.Errorf("scenario %q has no steps", sc.Name)
		}
		steps, err := automation.Compile(sc.Steps, targets, geom, inputs)
		if err != nil {
			return fmt.Errorf("scenario %q: %w", sc.Name, err)
		}
		sc.Steps = steps
	}
	return nil
}

// prepareOTP resolves the seed and persistence paths and validates the rows
// at board load. A persist file that already exists owns the device state and
// wins over the board's inline rows; inline rows win over `file`. A persist
// target does not have to exist yet.
func PrepareOTP(o *OTPDevice, baseDir string) error {
	origFile, origPersist := o.File, o.Persist
	resolve := func(p string) string {
		p = expandPath(p)
		if p != "" && !filepath.IsAbs(p) && baseDir != "" {
			p = filepath.Join(baseDir, p)
		}
		return p
	}
	o.File = resolve(o.File)
	o.Persist = resolve(o.Persist)

	if o.File == "" && o.Persist == "" && len(o.Rows) == 0 {
		return fmt.Errorf("otp needs file, rows or persist")
	}

	var rows []otpfile.SeedRow
	source := ""
	persistUsed := false
	if o.Persist != "" {
		if _, err := os.Stat(o.Persist); err == nil {
			r, err := otpfile.Load(o.Persist)
			if err != nil {
				return fmt.Errorf("otp persist: %w", err)
			}
			rows, source, persistUsed = r, origPersist, true
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("otp persist: %w", err)
		}
	}
	if !persistUsed && o.File != "" {
		r, err := otpfile.Load(o.File)
		if err != nil {
			return fmt.Errorf("otp: %w", err)
		}
		rows, source = r, origFile
	}

	inline := make([]otpfile.SeedRow, 0, len(o.Rows))
	for _, r := range o.Rows {
		row, err := otpfile.NewRowValues(r.Row, r.Data, r.Raw)
		if err != nil {
			return fmt.Errorf("otp: %w", err)
		}
		inline = append(inline, row)
	}
	if persistUsed {
		// The persist file is the device's current fuse state: a firmware
		// write must not be undone by the board's factory seed on restart.
		rows = otpfile.Merge(inline, rows)
	} else {
		rows = otpfile.Merge(rows, inline)
	}
	switch {
	case source == "" && o.Persist != "":
		source = origPersist + " (new)"
	case source == "":
		source = "inline rows"
	case len(inline) > 0:
		source += " + inline"
	}
	o.Seed, o.Source = rows, source
	return nil
}

// preparePlugin resolves a plugin source and gives it a stable display name.
func preparePlugin(d *PluginDef, baseDir string) error {
	if d.File == "" && d.URL == "" {
		return fmt.Errorf("plugin needs file or url")
	}
	if d.File != "" {
		d.File = expandPath(d.File)
		if !filepath.IsAbs(d.File) && baseDir != "" {
			d.File = filepath.Join(baseDir, d.File)
		}
	}
	if d.Name == "" {
		src := d.File
		if src == "" {
			src = d.URL
		}
		d.Name = filepath.Base(src)
	}
	return nil
}

// resolveBoardPath expands ~ and environment variables and joins a relative
// board path with the directory that contains boards.yaml.
func resolveBoardPath(p, baseDir string) string {
	p = expandPath(p)
	if p != "" && !filepath.IsAbs(p) && baseDir != "" {
		p = filepath.Join(baseDir, p)
	}
	return p
}

// expandPath expands ~ and environment variables in a board path.
func expandPath(p string) string {
	p = os.ExpandEnv(p)
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// spiPin identifies one chip select on an SPI controller. A bus may carry
// several devices as long as each has its own CS.
type spiPin struct {
	bus, cs int
}

// parseNRF24Address decodes a 3-5 byte radio address written as hex with
// optional separators ("e7e7e7e7e7" or "e7:e7:e7:e7:e7").
func parseNRF24Address(s string) ([]byte, error) {
	clean := strings.NewReplacer(
		"0x", "", "0X", "", " ", "", "\t", "", ",", "", ":", "", "_", "", "-", "",
	).Replace(strings.TrimSpace(s))
	if len(clean)%2 != 0 {
		return nil, fmt.Errorf("address needs an even number of hex digits")
	}
	out, err := hex.DecodeString(clean)
	if err != nil {
		return nil, fmt.Errorf("address is not hexadecimal")
	}
	if len(out) < 3 || len(out) > 5 {
		return nil, fmt.Errorf("address must be 3, 4 or 5 bytes")
	}
	return out, nil
}

func validSPI(used map[spiPin]string, csOwners map[int]spiPin, spi, cs int, device string) error {
	if spi != 0 && spi != 1 {
		return fmt.Errorf("%s: spi must be 0 or 1", device)
	}
	if cs < 0 || cs > 47 {
		return fmt.Errorf("%s: cs GP%d is not a valid pin", device, cs)
	}
	key := spiPin{bus: spi, cs: cs}
	if prev, ok := used[key]; ok {
		return fmt.Errorf("%s and %s both use SPI%d CS GP%d", prev, device, spi, cs)
	}
	// A GPIO cannot select a device on two controllers: the pin would be
	// driven by both SPI blocks. Devices sharing a controller keep distinct
	// chip selects and are rejected by the spiPin check above.
	if prev, ok := csOwners[cs]; ok && prev.bus != spi {
		return fmt.Errorf("%s and %s both use GP%d as an SPI chip select (SPI%d and SPI%d)",
			used[prev], device, cs, prev.bus, spi)
	}
	used[key] = device
	csOwners[cs] = key
	return nil
}
