//go:build js

package main

// The browser build has no MCP transport: net/http and process stdio are not
// useful there, and keeping the package out of the wasm binary avoids pulling
// the MCP runtime into the page.
func registerMCPFlags() {}

func startMCPIfRequested() {}

// mcpToolbarButton is a no-op in the browser.
func mcpToolbarButton() {}

func mcpHTTPURL() string { return "" }
