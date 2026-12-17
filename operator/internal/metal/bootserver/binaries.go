package bootserver

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// agentBinaries are the agents the image brings. They are public: who has the program has nothing.
type agentBinaries struct {
	dir  string
	mu   sync.Mutex
	sums map[string]string
}

func (a *agentBinaries) path(arch string) string {
	return filepath.Join(a.dir, "cloister-linux-"+arch)
}

// sum is the SHA-256 of an agent. The files of an image do not change, so it is counted once.
func (a *agentBinaries) sum(arch string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s, ok := a.sums[arch]; ok {
		return s, nil
	}
	f, err := os.Open(a.path(arch))
	if err != nil {
		return "", fmt.Errorf("this image of Cloister has no agent for %s: %w", arch, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	if a.sums == nil {
		a.sums = map[string]string{}
	}
	a.sums[arch] = hex.EncodeToString(h.Sum(nil))
	return a.sums[arch], nil
}

func (s *server) serveAgent(w http.ResponseWriter, r *http.Request) {
	arch, wantSum := strings.CutSuffix(r.PathValue("file"), ".sha256")
	if arch != "amd64" && arch != "arm64" {
		http.NotFound(w, r)
		return
	}
	sum, err := s.agents.sum(arch)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if wantSum {
		fmt.Fprintf(w, "%s  cloister-linux-%s\n", sum, arch)
		return
	}
	f, err := os.Open(s.agents.path(arch))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("ETag", `"`+sum+`"`)
	http.ServeContent(w, r, "", time.Time{}, f)
}
