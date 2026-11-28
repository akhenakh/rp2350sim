package devices

import (
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"
)

// USBBridge exposes the emulated USB CDC console over a TCP listener. Bytes
// the firmware writes are forwarded to the connected client; bytes the client
// sends are queued for the runner to feed with Chip.SendUSBCDC, which is
// flow-controlled by the emulated host. The bench firmware can therefore be
// driven by one TCP client over the same CDC channel it uses on the real
// board.
type USBBridge struct {
	ListenAddr string

	// Logger, when non-nil, reports listener and client events.
	Logger *slog.Logger
	// WriteTimeout bounds writes to a non-reading client. Zero uses 2 seconds.
	WriteTimeout time.Duration
	// RXLimit bounds bytes waiting for the firmware. Zero uses 64 KiB.
	RXLimit int

	lifecycle sync.Mutex
	mu        sync.Mutex
	ln        net.Listener
	conn      net.Conn
	client    string
	started   bool
	closed    bool

	rx      []byte
	rxDrops int

	tx   chan []byte
	done chan struct{}
	wg   sync.WaitGroup
}

// NewUSBBridge creates a bridge on the given TCP address. An empty address
// listens on 127.0.0.1:0, so the kernel picks an available port.
func NewUSBBridge(listen string) *USBBridge {
	if listen == "" {
		listen = "127.0.0.1:0"
	}
	return &USBBridge{
		ListenAddr: listen,
		RXLimit:    64 << 10,
		tx:         make(chan []byte, 4096),
		done:       make(chan struct{}),
	}
}

// Start opens the listener and the pump goroutines.
func (b *USBBridge) Start() error {
	b.lifecycle.Lock()
	defer b.lifecycle.Unlock()
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return fmt.Errorf("usb bridge: closed")
	}
	if b.started {
		b.mu.Unlock()
		return fmt.Errorf("usb bridge: already started")
	}
	if b.RXLimit <= 0 {
		b.RXLimit = 64 << 10
	}
	if b.tx == nil {
		b.tx = make(chan []byte, 4096)
	}
	if b.done == nil {
		b.done = make(chan struct{})
	}
	b.started = true
	tx, done := b.tx, b.done
	b.mu.Unlock()

	ln, err := net.Listen("tcp", b.ListenAddr)
	if err != nil {
		b.mu.Lock()
		b.started = false
		b.mu.Unlock()
		return err
	}
	b.mu.Lock()
	b.ln = ln
	b.mu.Unlock()
	b.wg.Go(func() { b.acceptLoop(ln) })
	b.wg.Go(func() { b.txLoop(tx, done) })
	loggerOr(b.Logger).Info("usb bridge listening", slog.String("addr", ln.Addr().String()))
	return nil
}

func (b *USBBridge) acceptLoop(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		b.mu.Lock()
		if b.closed || b.ln != ln {
			b.mu.Unlock()
			_ = conn.Close()
			return
		}
		old := b.conn
		b.conn = conn
		b.client = conn.RemoteAddr().String()
		b.rx = nil
		b.rxDrops = 0
		b.wg.Go(func() { b.readLoop(conn) })
		b.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		loggerOr(b.Logger).Info("usb bridge client", slog.String("remote", conn.RemoteAddr().String()))
	}
}

func (b *USBBridge) readLoop(conn net.Conn) {
	buf := make([]byte, 256)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			b.mu.Lock()
			if room := b.RXLimit - len(b.rx); room > 0 {
				b.rx = append(b.rx, buf[:min(n, room)]...)
			} else {
				b.rxDrops += n
			}
			b.mu.Unlock()
		}
		if err != nil {
			b.dropClient(conn)
			loggerOr(b.Logger).Info("usb bridge client gone")
			return
		}
	}
}

func (b *USBBridge) dropClient(conn net.Conn) {
	_ = conn.Close()
	b.mu.Lock()
	if b.conn == conn {
		b.conn = nil
		b.client = ""
		b.rx = nil
	}
	b.mu.Unlock()
}

func (b *USBBridge) txLoop(tx <-chan []byte, done <-chan struct{}) {
	for {
		select {
		case <-done:
			return
		default:
		}
		select {
		case data := <-tx:
			b.mu.Lock()
			conn := b.conn
			timeout := b.WriteTimeout
			b.mu.Unlock()
			if conn == nil {
				continue
			}
			if _, err := writeNet(conn, data, timeout); err != nil {
				b.dropClient(conn)
			}
		case <-done:
			return
		}
	}
}

// Write queues firmware console bytes for the connected client. It never
// blocks the emulator; data is dropped when no client is connected or the
// queue is full.
func (b *USBBridge) Write(data []byte) {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	tx, done := b.tx, b.done
	b.mu.Unlock()
	if tx == nil {
		return
	}
	select {
	case tx <- append([]byte(nil), data...):
	case <-done:
	default:
	}
}

// Read copies pending host bytes into p without blocking. The runner calls it
// from the emulator loop and feeds the result to Chip.SendUSBCDC when the
// endpoint is ready.
func (b *USBBridge) Read(p []byte) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := copy(p, b.rx)
	b.rx = b.rx[n:]
	if len(b.rx) == 0 {
		b.rx = nil
	}
	return n
}

// Status describes the listener and the current client.
func (b *USBBridge) Status() (listen, client string, connected bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ln != nil {
		listen = b.ln.Addr().String()
	} else {
		listen = b.ListenAddr
	}
	return listen, b.client, b.conn != nil
}

// Close stops the listener, disconnects the client and joins every pump.
func (b *USBBridge) Close() {
	b.lifecycle.Lock()
	defer b.lifecycle.Unlock()
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		b.wg.Wait()
		return
	}
	b.closed = true
	b.started = false
	ln, conn, done := b.ln, b.conn, b.done
	b.ln = nil
	b.conn = nil
	b.client = ""
	b.rx = nil
	b.mu.Unlock()
	if done != nil {
		close(done)
	}
	if conn != nil {
		_ = conn.Close()
	}
	if ln != nil {
		_ = ln.Close()
	}
	b.wg.Wait()
}
