package agent

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// runner starts the system's programs. Tests replace it: what the agent runs erases disks.
type runner interface {
	// run returns the program's standard output. An error holds the end of what it wrote to standard error.
	run(ctx context.Context, name string, args ...string) (string, error)
	// watch gives everything the program writes to out while it runs.
	watch(ctx context.Context, out io.Writer, name string, args ...string) error
}

type execRunner struct{ log *slog.Logger }

func (r execRunner) run(ctx context.Context, name string, args ...string) (string, error) {
	var out, problems bytes.Buffer
	c := exec.CommandContext(ctx, name, args...)
	c.Stdout, c.Stderr = &out, &problems
	if err := c.Run(); err != nil {
		return out.String(), fmt.Errorf("%s: %w: %s", name, err, lastLine(problems.String()))
	}
	return out.String(), nil
}

func (r execRunner) watch(ctx context.Context, out io.Writer, name string, args ...string) error {
	r.log.Info("running", "command", name, "arguments", args)
	c := exec.CommandContext(ctx, name, args...)
	c.Stdout, c.Stderr = out, out
	if err := c.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func lastLine(s string) string {
	lines := strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' })
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return "no message"
}

// writePrivate writes a file only root can read.
func writePrivate(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.WriteFile(path, content, 0o600)
}
