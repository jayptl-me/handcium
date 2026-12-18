// HANDCIUM: one binary for the Dia bridge, the MCP server, the HANDCIUM ACP
// agent, and the setup tools.
//
//	handcium serve          MCP server over stdio
//	handcium bridge serve   local bridge on 127.0.0.1:9777
//	handcium agent          HANDCIUM ACP agent over stdio (T3 Code provider)
//	handcium hands          tools server the web brain calls
//	handcium setup|register|rotate-token|selftest
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jayptl-me/handcium/handcium/hands"
	"github.com/jayptl-me/handcium/internal/bridge"
	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/jayptl-me/handcium/internal/mcpserver"
	"github.com/jayptl-me/handcium/internal/setuptools"
)

var subcommands = map[string]bool{
	"serve": true, "bridge": true, "agent": true, "hands": true,
	"models": true,
	"setup":  true, "register": true, "rotate-token": true, "selftest": true,
}

func main() {
	os.Exit(run(os.Args))
}

var runMCPServer = mcpserver.Run

const usageFmt = "usage: %s [serve|bridge|agent|hands|models|setup|register|rotate-token|selftest]\n"

func run(argv []string) int {
	if len(argv) == 0 {
		fmt.Fprintf(os.Stderr, usageFmt, "handcium")
		return 2
	}
	prog := filepath.Base(argv[0])
	prog = strings.TrimSuffix(prog, ".exe")
	args := argv[1:]
	cmd := ""
	if len(args) > 0 && subcommands[args[0]] {
		cmd = args[0]
		args = args[1:]
	} else if len(args) == 0 && prog == "handcium" {
		cmd = "serve"
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	defer lease.RunExit()
	switch cmd {
	case "serve":
		if err := runMCPServer(ctx); err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	case "bridge":
		if err := bridge.Serve(ctx, args); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	case "agent":
		if err := runAgent(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	case "hands":
		return runHands(ctx, args)
	case "models":
		return runModels(args)
	case "setup":
		return setuptools.RunSetup(args)
	case "register":
		return setuptools.RunRegister(args)
	case "rotate-token":
		return setuptools.RunRotateToken(args)
	case "selftest":
		return setuptools.RunSelftest(args)
	default:
		fmt.Fprintf(os.Stderr, usageFmt, prog)
		return 2
	}
}

var serveHands = hands.Serve

func runHands(ctx context.Context, args []string) int {
	if len(args) > 0 && args[0] == "allow" {
		return hands.AllowMain(ctx, args[1:])
	}
	fs := flag.NewFlagSet("hands", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var sessionID, cwd string
	fs.StringVar(&sessionID, "session", "", "session ID to bind this hands server to")
	fs.StringVar(&cwd, "cwd", "", "project directory to bind this hands server to")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "handcium hands: %v\nusage: handcium hands --session <id> --cwd <dir>\n", err)
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "handcium hands: unexpected arguments: %s\nusage: handcium hands --session <id> --cwd <dir>\n", strings.Join(fs.Args(), " "))
		return 2
	}
	if strings.TrimSpace(sessionID) == "" {
		sessionID = os.Getenv("HANDCIUM_SESSION_ID")
	}
	if strings.TrimSpace(cwd) == "" {
		cwd = os.Getenv("HANDCIUM_CWD")
	}
	cfg, err := hands.ResolveServerConfig(sessionID, cwd)
	if err != nil {
		fmt.Fprintf(os.Stderr, "handcium hands: %v\n", err)
		return 2
	}
	if err := serveHands(ctx, cfg); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
