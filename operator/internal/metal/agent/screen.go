package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// screen is the text above the login prompt: a person with a monitor on the machine sees how far it is.
type screen struct {
	path string
	last string
}

// show writes the text when it changed, and tells whether it did.
func (s *screen) show(ctx context.Context, r runner, host, message string) bool {
	if message == s.last {
		return false
	}
	s.last = message
	if host == "" {
		host = "not in the inventory yet"
	}
	// A backslash starts a command of agetty.
	text := strings.ReplaceAll("\nCloister: "+host+"\n"+message+"\n\n", `\`, `\\`)
	if os.MkdirAll(filepath.Dir(s.path), 0o755) == nil && os.WriteFile(s.path, []byte(text), 0o644) == nil {
		_, _ = r.run(ctx, "agetty", "--reload")
	}
	return true
}
