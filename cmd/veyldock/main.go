// VeylDock — self-hosted disposable email service.
// Copyright (c) 2026 DML Labs. Apache 2.0 License.
//
// Usage:
//
//	veyldock                       # start the server (default)
//	veyldock serve [flags]         # start the server explicitly
//	veyldock new [flags]           # create a mailbox and print its address
//	veyldock list <address> [flags]# list emails in a mailbox
//	veyldock read <address> <id>   # display a single email
//	veyldock watch <address> [flags]# stream new emails in real time
//	veyldock send <to> [flags]     # send a test email via SMTP
//	veyldock healthcheck           # check server health (for Docker)
//	veyldock version               # print version and runtime info
//	veyldock help                  # print this help

//go:generate goversioninfo -icon=../../assets/brand/veyldock-logo-512.ico -manifest=veyldock.exe.manifest
package main

import (
	"fmt"
	"os"
	"runtime"
)

var (
	version = "dev"
	commit  = "unknown"
	date    = "unknown"
)

type subcommand func(args []string)

var commands = map[string]subcommand{
	"serve":       runServe,
	"server":      runServe,
	"new":         runNew,
	"list":        runList,
	"ls":          runList,
	"read":        runRead,
	"cat":         runRead,
	"watch":       runWatch,
	"send":        runSend,
	"healthcheck": runHealthcheck,
	"version":     runVersion,
	"help":        runHelp,
	"-h":          runHelp,
	"--help":      runHelp,
	"-v":          runVersion,
	"--version":   runVersion,
}

func main() {
	if len(os.Args) < 2 {
		runServe(nil)
		return
	}

	verb := os.Args[1]
	if fn, ok := commands[verb]; ok {
		fn(os.Args[2:])
		return
	}

	if len(verb) > 0 && verb[0] == '-' {
		runServe(os.Args[1:])
		return
	}

	fmt.Fprintf(os.Stderr, "veyldock: unknown command %q\n\n", verb)
	printUsage()
	os.Exit(1)
}

func runVersion(_ []string) {
	fmt.Printf("veyldock %s\n", version)
	fmt.Printf("Go:       %s\n", runtime.Version())
	fmt.Printf("OS/Arch:  %s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Printf("Commit:   %s\n", commit)
	fmt.Printf("Built:    %s\n", date)
	fmt.Printf("Source:   https://github.com/dml-labs/veyldock\n")
}

func runHelp(_ []string) {
	printUsage()
}

func printUsage() {
	fmt.Print(`VeylDock — self-hosted disposable email (https://github.com/dml-labs/veyldock)

USAGE
  veyldock [command] [flags]

COMMANDS
  serve       Start the VeylDock server (HTTP + SMTP + WebSocket)
  new         Create a temporary mailbox and print its address
  list        List emails in a mailbox
  read        Display a single email
  watch       Stream new emails in real time (WebSocket)
  send        Send a test email via SMTP
  healthcheck Probe local /api/v1/health endpoint (for Docker)
  version     Print version and runtime information
  help        Print this help

FLAGS (serve)
  --debug     Enable debug-level logging
  --verbose   Alias for --debug
  --config    Path to a .env file (default: looks for .env in CWD)

Run "veyldock <command> -h" for command-specific flags.

With no command given, "serve" is the default.

Environment: https://github.com/dml-labs/veyldock/blob/main/docs/configuration.md
`)
}
