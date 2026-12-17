package main

import (
	"context"
	"flag"

	"github.com/kalik1/cloister/operator/internal/metal/agent"
)

func init() {
	commands["agent"] = command{short: "Run on a physical machine that started from a Cloister boot media", run: runAgent}
}

func runAgent(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("cloister agent", flag.ContinueOnError)
	o := agent.Options{}
	fs.StringVar(&o.ConfigPath, "config", "/etc/cloister/agent.json", "the file the boot media put there")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return agent.Run(ctx, o)
}
