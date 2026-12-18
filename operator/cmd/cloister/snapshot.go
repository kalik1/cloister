package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/kalik1/cloister/operator/internal/core/transfer"
)

func init() {
	commands["snapshot"] = command{short: "Move an etcd snapshot between pods of a control plane (used by restore Jobs)", run: runSnapshot}
}

// runSnapshot is what the Jobs of a restore run: this image has no shell.
func runSnapshot(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("say what to do: sum, serve or fetch")
	}
	fs := flag.NewFlagSet("snapshot "+args[0], flag.ContinueOnError)
	var t transfer.TLSFiles
	file := fs.String("file", "", "The snapshot file")
	fs.StringVar(&t.CA, "ca", "", "PEM file of the CA that signed the other side's certificate")
	fs.StringVar(&t.Cert, "cert", "", "PEM file of this side's certificate")
	fs.StringVar(&t.Key, "key", "", "PEM file of this side's key")
	listen := fs.String("listen", ":8443", "serve: the address to listen on")
	url := fs.String("url", "", "fetch: where the file is served")
	sum := fs.String("sha256", "", "fetch: the checksum the file must have")
	result := fs.String("result", "", "sum: a file that gets the checksum too")
	timeout := fs.Duration("timeout", 10*time.Minute, "fetch: how long to try")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *file == "" {
		return errors.New("--file is needed")
	}
	switch args[0] {
	case "sum":
		got, err := transfer.Sum(*file)
		if err != nil {
			return err
		}
		fmt.Println(got)
		if *result == "" {
			return nil
		}
		return os.WriteFile(*result, []byte(got), 0o644)
	case "serve":
		return transfer.Serve(ctx, *listen, *file, t, nil)
	case "fetch":
		if *url == "" || *sum == "" {
			return errors.New("--url and --sha256 are needed")
		}
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		if err := transfer.Fetch(ctx, *url, *file, *sum, t, 3*time.Second); err != nil {
			return err
		}
		fmt.Printf("fetched %s: its SHA-256 is %s, as expected\n", *file, *sum)
		return nil
	}
	return fmt.Errorf("there is no %q: use sum, serve or fetch", args[0])
}
