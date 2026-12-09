// HANDCIUM: one binary for the Dia bridge, the MCP server, the HANDCIUM ACP
// agent, and the setup tools.
//
//	handcium serve          MCP server over stdio (the old dia-mcp / pagehands entry)
//	handcium bridge serve   local bridge on 127.0.0.1:9777
//	handcium agent          HANDCIUM ACP agent over stdio (T3 Code provider)
//	handcium hands          tools server the web brain calls
//	handcium setup|register|rotate-token|selftest
//
// Invoked as `dia-mcp` or `pagehands`, the binary serves MCP, so existing
// harness configs keep working unchanged.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jayptl-me/handcium/handcium/hands"
	"github.com/jayptl-me/handcium/internal/bridge"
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

func run(argv []string) int {
	prog := filepath.Base(argv[0])
	prog = strings.TrimSuffix(prog, ".exe")
	args := argv[1:]
	cmd := ""
	if len(args) > 0 && subcommands[args[0]] {
		cmd = args[0]
		args = args[1:]
	} else if prog == "dia-mcp" || prog == "pagehands" {
		cmd = "serve"
	} else if len(args) == 0 {
		cmd = "serve"
	}
	ctx := context.Background()
	switch cmd {
	case "serve":
		if err := mcpserver.Run(ctx); err != nil {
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
		if len(args) > 0 && args[0] == "allow" {
			return hands.AllowMain(ctx, args[1:])
		}
		if err := hands.Serve(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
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
		fmt.Fprintf(os.Stderr, "usage: %s [serve|bridge|agent|hands|setup|register|rotate-token|selftest]\n", prog)
		return 2
	}
}
