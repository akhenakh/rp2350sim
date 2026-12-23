package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/akhenakh/rp2350sim/internal/board"
	"github.com/akhenakh/rp2350sim/internal/sim"
	"github.com/akhenakh/rp2350sim/internal/simmcp"
)

type mcpConfig struct {
	stdio     bool
	http      string
	boards    string
	boardID   string
	firmware  string
	flashPath string
	quiet     bool
}

// runMCP serves the interactive machine over MCP instead of the one-shot run
// loop. The normal CLI path is untouched when neither flag is set.
func runMCP(cfg mcpConfig) {
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	// The MCP machine has no display to pace for: an agent's sim_run_for should
	// advance as fast as the host allows. sim_control set_turbo can still turn
	// real-time pacing back on.
	m := sim.New(sim.Options{Turbo: true, Logger: log})
	defer m.Close()
	defer m.SaveFlash()
	defer m.SaveOTP()
	defer func() {
		if b := m.Board(); b != nil && b.SD != nil {
			if err := m.SyncSD(); err != nil {
				log.Warn("sd sync", slog.Any("err", err))
			}
		}
	}()

	b, err := selectBoard(cfg.boards, cfg.boardID)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		exit(2)
	}
	if b == nil {
		// The UI machine needs a board for its device attach and run gate.
		// Start from the plain Pico 2; load_board switches it.
		var deviceFlags []string
		flag.Visit(func(f *flag.Flag) {
			if boardDeviceFlags[f.Name] {
				deviceFlags = append(deviceFlags, "-"+f.Name)
			}
		})
		if len(deviceFlags) > 0 {
			fmt.Fprintf(os.Stderr, "MCP mode needs -board/-boards with device flags (%s)\n", strings.Join(deviceFlags, ", "))
			exit(2)
		}
		bs, err := board.Load()
		if err != nil {
			log.Error("boards", slog.Any("err", err))
			exit(1)
		}
		b, err = board.Find(bs, "pico2")
		if err != nil {
			log.Error("default board", slog.Any("err", err))
			exit(1)
		}
	}
	if b != nil {
		if err := rejectDeviceFlags(flag.CommandLine, b); err != nil {
			fmt.Fprintln(os.Stderr, err)
			exit(2)
		}
		m.SetBoard(b)
	}
	if cfg.flashPath != "" {
		m.SetFlashPath(cfg.flashPath)
	}
	if cfg.firmware != "" {
		if err := m.Load(cfg.firmware); err != nil {
			log.Error("firmware load", slog.String("path", cfg.firmware), slog.Any("err", err))
			exit(1)
		}
	} else if cfg.flashPath != "" {
		if err := m.LoadFlash(cfg.flashPath); err != nil {
			log.Error("flash load", slog.String("path", cfg.flashPath), slog.Any("err", err))
			exit(1)
		}
	}

	srv := simmcp.NewServer(m, simmcp.NoopHost{}, version)
	if cfg.stdio {
		if !cfg.quiet {
			log.Info("MCP stdio server ready", slog.String("version", version))
		}
		if err := simmcp.ServeStdio(srv); err != nil {
			log.Error("mcp stdio", slog.Any("err", err))
			exit(1)
		}
		return
	}

	httpSrv, err := simmcp.StartHTTPAuto(srv, cfg.http)
	if err != nil {
		log.Error("mcp http", slog.String("addr", cfg.http), slog.Any("err", err))
		exit(1)
	}
	defer func() { _ = httpSrv.Close() }()
	log.Info("MCP HTTP server ready",
		slog.String("streamable", httpSrv.MCPURL()),
		slog.String("sse", httpSrv.SSEURL()))
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
}
