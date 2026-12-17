// Cloister runs Kubernetes clusters inside a Kubernetes cluster. One binary, one subcommand per part.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
)

// version is set when the image is built: -ldflags "-X main.version=v0.1.0".
var version = "dev"

// command is a part of Cloister. It runs until ctx ends.
type command struct {
	short string
	run   func(ctx context.Context, args []string) error
}

// commands are added by each part's own file.
var commands = map[string]command{}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	name := os.Args[1]
	switch name {
	case "version", "--version":
		fmt.Println(version, buildRevision())
		return
	case "help", "-h", "--help":
		usage()
		return
	}
	c, ok := commands[name]
	if !ok {
		fmt.Fprintf(os.Stderr, "cloister: there is no command %q\n\n", name)
		usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := c.run(ctx, os.Args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintf(os.Stderr, "cloister %s: %v\n", name, err)
		os.Exit(1)
	}
}

func usage() {
	var b strings.Builder
	b.WriteString("Cloister runs Kubernetes clusters inside a Kubernetes cluster.\n\nUsage: cloister <command> [flags]\n\n")
	var names []string
	for n := range commands {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		fmt.Fprintf(&b, "  %-12s %s\n", n, commands[n].short)
	}
	b.WriteString("  version      Print the version\n\nAsk a command for its flags with -h.\n")
	fmt.Fprint(os.Stderr, b.String())
}

// buildRevision is the commit the binary was built from, when Go knows it.
func buildRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			return s.Value
		}
	}
	return ""
}
