package main

import (
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/deviceplugin"
	"github.com/akhenakh/rp2350sim/internal/devices"
	"github.com/akhenakh/rp2350sim/internal/otpfile"
	"github.com/akhenakh/rp2350sim/internal/rp2350"
)

// spiDev is one device on an SPI controller. The handlers skip a device while
// its chip select is high, so a shared bus routes by CS.
type spiDev struct {
	cs int
	fn func(byte) byte
}

// boardDeviceFlags are the on-the-fly hardware flags. A board file already
// describes all of them, so mixing the two would create an ambiguous machine.
var boardDeviceFlags = map[string]bool{
	"lcd": true, "touch-lcd2": true, "sd": true,
	"eth": true, "w6300": true, "ch9120": true,
	"cyw43439": true, "cyw43439-pins": true, "cyw43439-reg-on": true,
	"cyw43439-data": true, "cyw43439-cs": true, "cyw43439-clk": true,
	"cyw43439-mac": true, "cyw43439-ssid": true, "cyw43439-password": true,
	"cyw43439-dns": true, "cyw43439-dns-fault": true, "cyw43439-dns-rotate": true,
	"cyw43439-host": true, "cyw43439-no-hairpin": true,
	"cyw43439-ntp-passthrough": true, "cyw43439-no-net": true,
	"cyw43439-no-ble": true, "cyw43439-ble-addr": true, "cyw43439-ble-seed": true,
	"ble": true, "ble-addr": true, "ble-host-wake": true, "ble-seed": true,
	"ws2812":    true,
	"audio-i2s": true, "audio-pdm": true, "audio-pwm": true, "audio-rate": true,
	"usb-midi": true, "midi-uart": true,
	"gps": true, "can": true, "can-bus": true,
	"nrf24": true, "nrf24-bus": true,
	"onewire": true, "dht": true, "ultrasonic": true,
	"psram": true, "psram-cs": true, "psram-latency": true,
	"i2c-tcp": true, "spi-tcp": true,
	"i2c-preset": true, "spi-preset": true,
	"i2c-plugin": true, "spi-plugin": true, "uart-plugin": true,
	"serial-tcp": true, "rp2350b": true,
}

// selectBoard loads and selects a board. Nil means flag mode.
func selectBoard(path, id string) (*board.BoardDef, error) {
	if path == "" && id == "" {
		return nil, nil
	}
	var (
		boards []board.BoardDef
		err    error
	)
	if path != "" {
		boards, err = board.LoadFile(path)
	} else {
		boards, err = board.Load()
	}
	if err != nil {
		return nil, err
	}
	if id == "" {
		if len(boards) == 1 {
			return &boards[0], nil
		}
		ids := make([]string, len(boards))
		for i := range boards {
			ids[i] = boards[i].ID
		}
		return nil, fmt.Errorf("boards: %d boards in the file; pick one with -board (%s)",
			len(boards), strings.Join(ids, ", "))
	}
	return board.Find(boards, id)
}

// printBoards lists the embedded list or an explicit file.
func printBoards(path string) {
	var (
		boards []board.BoardDef
		err    error
	)
	if path != "" {
		boards, err = board.LoadFile(path)
	} else {
		boards, err = board.Load()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		exit(2)
	}
	for i := range boards {
		b := &boards[i]
		fmt.Printf("%-28s %-34s %s\n", b.ID, b.Name, b.Description)
	}
}

// rejectDeviceFlags enforces one hardware description per run.
func rejectDeviceFlags(fs *flag.FlagSet, b *board.BoardDef) error {
	var bad []string
	fs.Visit(func(f *flag.Flag) {
		if boardDeviceFlags[f.Name] {
			bad = append(bad, "-"+f.Name)
		}
	})
	if len(bad) == 0 {
		return nil
	}
	sort.Strings(bad)
	return fmt.Errorf("-boards/-board cannot be combined with %s:\n  board %q already describes the hardware (%s)\n  Remove the flag(s), or run without -boards/-board and use the flags alone",
		strings.Join(bad, ", "), b.ID, boardHardware(b))
}

// boardHardware is a short human summary for the rejection message.
func boardHardware(b *board.BoardDef) string {
	var out []string
	if d := b.LCD; d != nil {
		out = append(out, fmt.Sprintf("LCD SPI%d CS GP%d", d.SPI, d.CS))
	}
	if d := b.SD; d != nil {
		out = append(out, fmt.Sprintf("SD SPI%d CS GP%d", d.SPI, d.CS))
	}
	if d := b.Wifi; d != nil {
		if d.Kind == "cyw43439" {
			out = append(out, "CYW43439")
		} else {
			out = append(out, "CH9120")
		}
	}
	if d := b.Ethernet; d != nil {
		out = append(out, strings.ToUpper(d.Kind))
	}
	if b.BLE != nil {
		out = append(out, "BLE")
	}
	if b.CAN != nil {
		out = append(out, "CAN")
	}
	if b.NRF24 != nil {
		out = append(out, "nRF24L01+")
	}
	if len(b.I2CPresets)+len(b.SPIPresets) > 0 {
		out = append(out, "bus presets")
	}
	if len(b.I2CPlugins)+len(b.SPIPlugins)+len(b.UARTPlugins) > 0 {
		out = append(out, "device plugins")
	}
	if len(out) == 0 {
		return "no external devices"
	}
	return strings.Join(out, ", ")
}

func applyOTPRows(c *rp2350.Chip, rows []otpfile.SeedRow) int {
	return otpfile.Apply(c, rows)
}

func joinDNS(ips [][4]byte) string {
	out := make([]string, len(ips))
	for i, ip := range ips {
		out[i] = fmt.Sprintf("%d.%d.%d.%d", ip[0], ip[1], ip[2], ip[3])
	}
	return strings.Join(out, ",")
}

// boardPresetOptions mirrors the UI's conversion of a YAML preset definition
// into the model options.
func boardPresetOptions(c *rp2350.Chip, d *board.I2CPresetDef) devices.PresetOptions {
	opts := devices.PresetOptions{
		Chip:     c,
		File:     d.File,
		Inputs:   d.Inputs,
		Pullups:  d.Pullups,
		ToggleMS: d.ToggleMS,
		WrMS:     d.WrMS,
	}
	pins := map[string]int{}
	for name, p := range map[string]*int{"int": d.Int, "int_a": d.IntA, "int_b": d.IntB, "sqw": d.Sqw} {
		if p != nil {
			pins[name] = *p
		}
	}
	if len(pins) > 0 {
		opts.Pins = pins
	}
	if d.Temp != nil || d.RH != nil {
		opts.Values = map[string]float64{}
		if d.Temp != nil {
			opts.Values["temperature"] = *d.Temp
		}
		if d.RH != nil {
			opts.Values["humidity"] = *d.RH
		}
	}
	return opts
}

// attachBoardDevices attaches the bus devices, plugins and timed sensors.
// The caller has already attached the LCD/touch/IMU/SD/battery and the
// Ethernet/CYW/BLE blocks.
func attachBoardDevices(c *rp2350.Chip, b *board.BoardDef, log *slog.Logger, addSPI func(bus, cs int, fn func(byte) byte)) (map[int]func(), map[int]func(bool), []*deviceplugin.Plugin, *devices.NRF24, error) {
	presetSelects := map[int]func(){}
	pluginSelects := map[int]func(bool){}
	var plugins []*deviceplugin.Plugin
	var nrf24 *devices.NRF24
	for i := range b.I2CPresets {
		d := &b.I2CPresets[i]
		dev, addr, err := devices.NewI2CPreset(d.Preset, d.Addr, boardPresetOptions(c, d))
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("I2C%d %s: %w", d.Bus, d.Preset, err)
		}
		c.AttachI2C(d.Bus, addr, dev)
	}
	for i := range b.SPIPresets {
		d := &b.SPIPresets[i]
		p, err := devices.NewSPIPreset(d.Preset, devices.PresetOptions{Chip: c, Volts: d.Volts})
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("SPI%d CS%d %s: %w", d.Bus, d.CS, d.Preset, err)
		}
		addSPI(d.Bus, d.CS, p.Transfer)
		presetSelects[d.CS] = p.Select
	}

	plugin := boardPluginLoader(c, log)
	for i := range b.I2CPlugins {
		d := &b.I2CPlugins[i]
		p, err := plugin(d.PluginDef, fmt.Sprintf("I2C%d 0x%02x", d.Bus, d.Addr), "i2c", nil, -1)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		if p != nil {
			c.AttachI2C(d.Bus, uint8(d.Addr), deviceplugin.NewI2C(p, uint8(d.Addr)))
			plugins = append(plugins, p)
		}
	}
	for i := range b.SPIPlugins {
		d := &b.SPIPlugins[i]
		p, err := plugin(d.PluginDef, fmt.Sprintf("SPI%d CS%d", d.Bus, d.CS), "spi", nil, -1)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		if p != nil {
			spi := deviceplugin.NewSPI(p)
			addSPI(d.Bus, d.CS, spi.Transfer)
			pluginSelects[d.CS] = spi.Select
			plugins = append(plugins, p)
		}
	}
	for i := range b.UARTPlugins {
		d := &b.UARTPlugins[i]
		p, err := plugin(d.PluginDef, fmt.Sprintf("UART%d", d.UART), "uart", d.Pins, d.UART)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		if p != nil {
			c.AttachUART(d.UART, deviceplugin.NewUART(p))
			plugins = append(plugins, p)
		}
	}

	for _, d := range b.Analog {
		wave := devices.WaveSine
		switch d.Wave {
		case "square":
			wave = devices.WaveSquare
		case "triangle":
			wave = devices.WaveTriangle
		case "ramp", "saw":
			wave = devices.WaveRamp
		case "noise":
			wave = devices.WaveNoise
		}
		hz := d.Hz
		if hz <= 0 {
			hz = 1000
		}
		amp, off := d.Amplitude, d.Offset
		if amp == 0 && off == 0 {
			amp, off = 1.65, 1.65
		}
		src := devices.NewSignalSource(c, d.Pin, wave, hz, amp, off)
		c.AddPeriodicHook(src.Interval, src.Tick)
	}

	if g := b.GPS; g != nil {
		dev := devices.NewGPS(c, g.UART, devices.GPSConfig{
			Lat: g.Lat, Lon: g.Lon, Altitude: g.Altitude,
			SpeedMPS: g.SpeedMPS, Course: g.Course,
			Satellites: g.Satellites,
			Fix:        g.Fix != nil && *g.Fix, FixSet: g.Fix != nil,
			Rate: time.Duration(g.RateMS) * time.Millisecond,
		})
		c.AttachUART(g.UART, dev)
	}
	if d := b.CAN; d != nil {
		bus := devices.NewCANBus(c)
		ext := d.PeerID > 0x7FF || d.ReplyID > 0x7FF
		devices.NewCANPeer(bus, d.PeerID, d.ReplyID, ext)
		intPin := -1
		if d.INT != nil {
			intPin = *d.INT
		}
		m := devices.NewMCP2515(c, bus, d.CS, intPin)
		addSPI(d.Bus, d.CS, m.Transfer)
		c.Pins.AddMaskChangeListener(1<<uint(d.CS), func(pin int, level bool) {
			if !level {
				m.Select()
			}
		})
	}
	if d := b.NRF24; d != nil {
		nrf24 = devices.NewNRF24(c, devices.NRF24Config{
			CS: d.CS, CE: d.CE, IRQ: d.IRQPin(),
			Channel: d.ChannelValue(), ACK: d.AckEnabled(), Address: d.Addr,
		})
		addSPI(d.Bus, d.CS, nrf24.Transfer)
	}
	for _, d := range b.OneWire {
		devices.NewDS18B20(devices.NewWire(c, d.Pin), devices.DS18B20Config{
			TemperatureC: d.Temperature,
			OnRead: func(t float64, raw []byte) {
				log.Debug("onewire", slog.Float64("celsius", t), slog.Int("raw", len(raw)))
			},
		})
	}
	for _, d := range b.DHT {
		devices.NewDHT(devices.NewWire(c, d.Pin), devices.DHTConfig{
			Kind: d.Kind, Humidity: d.Humidity, Temperature: d.Temperature,
			OnRead: func(kind string, humidity, temperature float64, raw []byte) {
				log.Debug("dht", slog.String("kind", kind), slog.Float64("humidity", humidity), slog.Float64("celsius", temperature))
			},
		})
	}
	for _, d := range b.Ultrasonic {
		us := devices.NewHCSR04(devices.NewWire(c, d.Trig), devices.NewWire(c, d.Echo), d.DistanceCM)
		us.OnMeasure = func(distance float64, echoUS uint64) {
			log.Debug("ultrasonic", slog.Float64("cm", distance), slog.Uint64("echo_us", echoUS))
		}
	}

	applyBoardInputs(c, b)
	return presetSelects, pluginSelects, plugins, nrf24, nil
}

// boardLogicSPI renders a board's SPI logic configuration as the
// -logic-spi flag form. Optional pins use -1 so the parser can keep the CS
// field when MISO is not wired.
func boardLogicSPI(d *board.SPIDevice) string {
	spec := fmt.Sprintf("%d,%d", d.SCK, d.MOSI)
	miso, cs := d.MISOPin(), d.CSPin()
	if miso >= 0 {
		spec += fmt.Sprintf(",%d", miso)
	} else if cs >= 0 {
		spec += ",-1"
	}
	if cs >= 0 {
		spec += fmt.Sprintf(",%d", cs)
	}
	return spec
}

// applyBoardInputs drives the declared controls at their initial state and
// reinstalls them after a watchdog or bootrom reset clears the pin model.
func applyBoardInputs(c *rp2350.Chip, b *board.BoardDef) {
	apply := func() {
		for i := range b.Inputs {
			in := &b.Inputs[i]
			low := in.IsActiveLow()
			switch in.Kind {
			case "button", "switch":
				level := in.Initial
				if low {
					level = !level
				}
				c.Pins.SetExternal(in.Pin, level)
			case "encoder":
				a, b := boardQuadrature(0)
				if low {
					a, b = !a, !b
				}
				c.Pins.SetExternal(in.PinA, a)
				c.Pins.SetExternal(in.PinB, b)
			case "adc":
				c.Pins.SetAnalog(in.Pin, float32(in.DefaultVolts()))
			case "bootsel":
				// The -bootsel flag owns QSPI_CSN in the headless runner.
			}
		}
	}
	apply()
	c.AddResetHook(apply)
}

// applyBoardBattery drives the battery divider onto its ADC pin and reinstalls
// the voltage after a reset clears the analog state.
func applyBoardBattery(c *rp2350.Chip, d *board.BatteryDevice) {
	if d == nil {
		return
	}
	volts := float32(d.Volts / d.Divider)
	c.Pins.SetAnalog(d.Pin, volts)
	c.AddResetHook(func() { c.Pins.SetAnalog(d.Pin, volts) })
}

func boardQuadrature(phase uint8) (a, b bool) {
	switch phase & 3 {
	case 1:
		return true, false
	case 2:
		return true, true
	case 3:
		return false, true
	default:
		return false, false
	}
}

// boardPluginLoader builds the plugin factory used by i2c/spi/uart entries.
func boardPluginLoader(c *rp2350.Chip, log *slog.Logger) func(def board.PluginDef, slot, kind string, pins map[string]int, uart int) (*deviceplugin.Plugin, error) {
	return func(def board.PluginDef, slot, kind string, pins map[string]int, uart int) (*deviceplugin.Plugin, error) {
		name := def.Name
		if name == "" {
			name = kind + " plugin"
		}
		if def.File == "" {
			return nil, fmt.Errorf("%s: url-only plugins cannot run headless; use a file", name)
		}
		lang, err := deviceplugin.LanguageForPath(def.File)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		cfgMap := map[string]any{}
		maps.Copy(cfgMap, def.Config)
		if len(pins) > 0 {
			pinMap := map[string]any{}
			for k, v := range pins {
				pinMap[k] = v
			}
			cfgMap["pins"] = pinMap
		}
		config, err := deviceplugin.ConfigBytes(lang, cfgMap)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		source, err := os.ReadFile(def.File)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		allowed := map[int]bool{}
		for _, pin := range pins {
			allowed[pin] = true
		}
		cfg := deviceplugin.Config{
			Name:   name,
			Lang:   lang,
			Source: source,
			Config: config,
			Log: func(line string) {
				log.Debug("plugin", slog.String("name", name), slog.String("line", line))
			},
			GPIORead: func(pin int) int {
				if len(allowed) > 0 && !allowed[pin] {
					return 0
				}
				if c.Pins.Level(pin) {
					return 1
				}
				return 0
			},
			GPIOWrite: func(pin int, level bool) {
				if len(allowed) > 0 && !allowed[pin] {
					return
				}
				c.Pins.SetExternal(pin, level)
			},
		}
		if uart >= 0 {
			cfg.UARTWrite = func(data []byte) {
				c.SendUART(uart, data)
			}
		}
		p, err := deviceplugin.Load(cfg)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		c.AddPeriodicHook(rp2350.CyclesPerMicrosecond*1000, func() {
			p.Tick(c.NowMicros())
		})
		log.Debug("plugin attached", slog.String("name", name), slog.String("slot", slot))
		return p, nil
	}
}

// checkBoardFile validates a boards.yaml file and exits with status 2 on the
// first error. "-" checks the embedded list.
func checkBoardFile(path string) {
	var (
		data    []byte
		baseDir string
		label   = path
	)
	if path == "-" {
		data = board.EmbeddedYAML()
		label = "embedded boards.yaml"
	} else {
		b, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "boards: %v\n", err)
			exit(2)
		}
		data = b
		baseDir = filepath.Dir(path)
	}
	res := board.Check(data, baseDir)
	if len(res.Issues) > 0 {
		for _, issue := range res.Issues {
			fmt.Fprintf(os.Stderr, "%s:%d:%d: %s\n", label, issue.Line, issue.Column, issue.Message)
			if issue.Fix != "" {
				fmt.Fprintf(os.Stderr, "  fix: %s\n", issue.Fix)
			}
		}
		exit(2)
	}
	fmt.Printf("%s: ok (%d boards)\n", label, res.Boards)
}

func printBoardSchema() {
	if _, err := os.Stdout.Write(board.Schema()); err != nil {
		fmt.Fprintf(os.Stderr, "boards schema: %v\n", err)
		exit(1)
	}
}
