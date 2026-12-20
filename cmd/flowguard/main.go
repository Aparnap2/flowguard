// Command flowguard runs the FlowGuard reliability control plane.
package main

import (
	"fmt"
	"os"
)

// Build metadata, injected with -ldflags at release time.
var (
	version = "dev"
	commit  = "none"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "flowguard: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	command := "serve"
	if len(args) > 0 {
		command = args[0]
		args = args[1:]
	}
	switch command {
	case "serve":
		return runServe(args)
	case "migrate":
		return runMigrate(args)
	case "admin":
		return runAdmin(args)
	case "healthcheck":
		return runHealthcheck(args)
	case "version", "--version", "-v":
		fmt.Printf("flowguard %s (commit %s)\n", version, commit)
		return nil
	case "help", "-h", "--help":
		fmt.Print(usageText)
		return nil
	default:
		return fmt.Errorf("unknown command %q\n\n%s", command, usageText)
	}
}

const usageText = `FlowGuard — reliability control plane for n8n

Usage:
  flowguard [command] [flags]

Commands:
  serve        Run the HTTP server (default)
  migrate      Apply database migrations and exit
  admin        Account administration (admin create)
  healthcheck  Probe the local /healthz endpoint (used by Docker)
  version      Print build information
  help         Show this help

Configuration is read from FLOWGUARD_* environment variables; see
docs/OPERATIONS.md for the full reference.
`
