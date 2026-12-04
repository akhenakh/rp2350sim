package main

import "github.com/akhenakh/rp2350sim/internal/sim"

// gdbDefaultAddr is the address used by the toolbar button and --gdb.
var gdbDefaultAddr = sim.GDBDefaultAddr

func startGDB(addr string) error {
	_, err := emu.StartGDB(addr)
	return err
}

func stopGDB() { emu.StopGDB() }

func gdbRunning() bool { return emu.GDBRunning() }

func gdbListenAddr() string { return emu.GDBListenAddr() }
