package simmcp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"syscall"
	"time"

	"github.com/mark3labs/mcp-go/server"
)

// ServeStdio serves MCP JSON-RPC on stdin/stdout until the client closes it.
func ServeStdio(s *server.MCPServer) error {
	return server.ServeStdio(s)
}

// HTTPServer is a running HTTP MCP endpoint. It serves Streamable HTTP at
// /mcp and the legacy SSE transport at /sse and /message.
type HTTPServer struct {
	URL  string
	ln   net.Listener
	http *http.Server
}

// HTTPPortAttempts is how many consecutive ports StartHTTPAuto tries when the
// requested one is already in use.
const HTTPPortAttempts = 20

// StartHTTP listens on addr (127.0.0.1:0 picks a free port) and serves MCP in
// the background.
func StartHTTP(s *server.MCPServer, addr string) (*HTTPServer, error) {
	if addr == "" {
		addr = "127.0.0.1:8899"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	streamable := server.NewStreamableHTTPServer(s)
	sse := server.NewSSEServer(s)
	mux := http.NewServeMux()
	mux.Handle("/mcp", streamable)
	mux.Handle("/", sse)
	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	h := &HTTPServer{URL: "http://" + ln.Addr().String(), ln: ln, http: httpSrv}
	go func() {
		_ = httpSrv.Serve(ln)
	}()
	return h, nil
}

// StartHTTPAuto is StartHTTP with a stable default: a nonzero port that is
// already in use is incremented until a free one is found, so a client config
// keeps working across restarts. A zero port still asks the kernel for one
// random free port.
func StartHTTPAuto(s *server.MCPServer, addr string) (*HTTPServer, error) {
	return startHTTPRange(s, addr, HTTPPortAttempts)
}

func startHTTPRange(s *server.MCPServer, addr string, attempts int) (*HTTPServer, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return StartHTTP(s, addr)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port == 0 || attempts <= 0 {
		return StartHTTP(s, addr)
	}
	var lastErr error
	for i := range attempts {
		p := port + i
		if p > 65535 {
			break
		}
		h, err := StartHTTP(s, net.JoinHostPort(host, strconv.Itoa(p)))
		if err == nil {
			return h, nil
		}
		lastErr = err
		if !errors.Is(err, syscall.EADDRINUSE) {
			return nil, err
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no free port at %s", addr)
	}
	return nil, lastErr
}

// Close stops the listener and waits for handlers to finish.
func (h *HTTPServer) Close() error {
	if h == nil || h.http == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := h.http.Shutdown(ctx)
	if h.ln != nil {
		_ = h.ln.Close()
	}
	return err
}

// MCPURL is the Streamable HTTP endpoint.
func (h *HTTPServer) MCPURL() string { return h.URL + "/mcp" }

// SSEURL is the legacy SSE endpoint.
func (h *HTTPServer) SSEURL() string { return h.URL + "/sse" }
