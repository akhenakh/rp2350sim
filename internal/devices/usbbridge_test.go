package devices

import (
	"bytes"
	"net"
	"testing"
	"time"
)

// TestUSBBridgeRoundTrip: host bytes wait for the runner to feed them to the
// CDC OUT endpoint, and firmware console bytes reach the client.
func TestUSBBridgeRoundTrip(t *testing.T) {
	b := NewUSBBridge("127.0.0.1:0")
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)

	listen, _, _ := b.Status()
	conn, err := net.DialTimeout("tcp", listen, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	waitFor(t, "USB bridge client", func() bool {
		_, _, connected := b.Status()
		return connected
	})

	in := []byte("AT+REBOOT\r\n")
	if _, err := conn.Write(in); err != nil {
		t.Fatal(err)
	}
	rx := make([]byte, 64)
	deadline := time.Now().Add(2 * time.Second)
	for got := 0; got < len(in); {
		n := b.Read(rx[got:])
		got += n
		if got >= len(in) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %d/%d bytes", got, len(in))
		}
		time.Sleep(time.Millisecond)
	}
	if !bytes.Equal(rx[:len(in)], in) {
		t.Fatalf("host bytes = %q, want %q", rx[:len(in)], in)
	}

	out := []byte("echo: ready\n")
	b.Write(out)
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	got := make([]byte, len(out))
	if _, err := io_ReadFull(conn, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, out) {
		t.Fatalf("console bytes = %q, want %q", got, out)
	}
}

// io_ReadFull avoids importing io just for ReadFull in this test.
func io_ReadFull(r net.Conn, p []byte) (int, error) {
	n := 0
	for n < len(p) {
		m, err := r.Read(p[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}
