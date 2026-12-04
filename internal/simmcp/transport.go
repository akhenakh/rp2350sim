package simmcp

import (
	"context"
	"net"
	"net/http"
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
