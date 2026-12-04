package main

import (
	"time"

	"go.hasen.dev/shirei"
)

// uiActions carries state changes requested by the MCP server onto the Shirei
// UI thread. The server handlers run on HTTP/stdio goroutines; touching
// package globals such as selectedBoard from there would race RootView.
var uiActions = make(chan func(), 64)

// uiDo runs fn on the UI thread and waits for it. A timeout keeps a stuck or
// not-yet-started UI from hanging an MCP call forever. Queueing an action also
// requests a frame: a paused machine produces no repaints on its own, and
// without the wake-up the action would wait for a click that may never come.
func uiDo(fn func()) bool {
	done := make(chan struct{})
	select {
	case uiActions <- func() { fn(); close(done) }:
		shirei.RequestNextFrame()
	case <-time.After(2 * time.Second):
		return false
	}
	select {
	case <-done:
		return true
	case <-time.After(2 * time.Second):
		return false
	}
}

// drainUIActions runs queued UI-thread work. Called at the top of RootView.
func drainUIActions() {
	for {
		select {
		case fn := <-uiActions:
			fn()
		default:
			return
		}
	}
}
