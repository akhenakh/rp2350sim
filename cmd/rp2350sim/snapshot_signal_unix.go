//go:build unix

package main

import (
	"os"
	"os/signal"
	"syscall"
)

// watchSnapshotSignal turns SIGUSR1 into a snapshot request. The handler only
// raises a flag; the run loop writes the snapshot between chunks so the chip is
// never read while an instruction is executing.
func watchSnapshotSignal() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGUSR1)
	go func() {
		for range ch {
			snapshotSignal.Store(true)
		}
	}()
}
