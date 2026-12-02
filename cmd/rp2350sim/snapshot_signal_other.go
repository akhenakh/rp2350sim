//go:build !unix

package main

// watchSnapshotSignal is a no-op where SIGUSR1 does not exist. The snapshot is
// still written at -snapshot-at or at exit.
func watchSnapshotSignal() {}
