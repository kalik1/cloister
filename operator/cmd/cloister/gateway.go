package main

import (
	"context"
	"flag"

	"github.com/kalik1/cloister/operator/internal/gateway"
)

func init() {
	commands["gateway"] = command{short: "Run the gateway: the way to the hosted API servers, with this cluster's accounts", run: runGateway}
}

func runGateway(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("cloister gateway", flag.ContinueOnError)
	o := gateway.AddFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	return gateway.Run(ctx, *o)
}
