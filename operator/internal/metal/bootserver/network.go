package bootserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/media"
	"github.com/kalik1/cloister/operator/internal/metal/netboot"
	"github.com/kalik1/cloister/operator/internal/metal/signedurl"
)

// This file is the first step of a start over the network: what firmware and iPXE fetch before the live system's own
// files. It is plain HTTP for whoever has the address, so it holds public files and signed links, and nothing else.

// shimFile is the shim of Fedora CoreOS among the files of a network start.
const shimFile = "shim.efi"

// fedoraShims are the shims in the EFI image of the ISO, by architecture.
var fedoraShims = map[string]string{"x86_64": "EFI/BOOT/BOOTX64.EFI", "aarch64": "EFI/BOOT/BOOTAA64.EFI"}

func (s *server) serveShim(w http.ResponseWriter, r *http.Request, m *v1alpha1.BootMedia) {
	f, image, _, err := s.openBase(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer f.Close()
	shim, err := image.EFIFile(fedoraShims[media.Architecture(m)])
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/efi")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(shim))
}

// serveFolder has the files that the DHCP server names, and those that the loaders look for beside themselves. Every
// refusal is a text: firmware waits a minute for an answer without one.
func (s *server) serveFolder(w http.ResponseWriter, r *http.Request) {
	live := s.live.Load()
	if live == nil {
		http.Error(w, "the boot server is not ready yet", http.StatusServiceUnavailable)
		return
	}
	name, file := r.PathValue("media"), r.PathValue("file")
	if err := signedurl.VerifyFolder(live.signingKey, name, r.PathValue("pass"), s.now()); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	m, err := s.usable(r.Context(), live, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	arch := media.Architecture(m)
	if !netboot.Served(arch, file) {
		http.Error(w, "no such file here; there are "+strings.Join(netboot.TFTPFiles(arch), ", ")+" and "+netboot.AutoScript, http.StatusNotFound)
		return
	}
	s.asked.note(m, r, s.now())
	w.Header().Set("Cache-Control", "no-store")
	if file == netboot.Script || file == netboot.AutoScript {
		script, err := signedurl.IPXEURL(live.signingKey, live.urls.HTTP, m.Name, media.ExpiresAt(m, live.lifetimeHours))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "#!ipxe\nchain %s\n", script)
		return
	}
	f, l, err := s.loaders.Open(arch, file)
	if errors.Is(err, os.ErrNotExist) {
		err = refuse(http.StatusServiceUnavailable, "the boot server is still fetching iPXE; try again in a minute, and see its log if it stays so")
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", contentType(file))
	w.Header().Set("ETag", `"`+l.SHA256+`"`)
	http.ServeContent(w, r, "", time.Time{}, io.NewSectionReader(f, 0, l.Size))
}

func contentType(file string) string {
	if path.Ext(file) == ".efi" {
		return "application/efi" // by this UEFI HTTP Boot knows a program
	}
	return "application/octet-stream"
}

// keepLoaders fetches the loaders as soon as there is a boot media that a machine could start from.
func (s *server) keepLoaders(ctx context.Context) {
	for wait := time.Duration(0); !s.loaders.Ready(); wait = 10 * time.Second {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		live := s.live.Load()
		if live == nil || live.urls.HTTP == "" {
			continue
		}
		list := &v1alpha1.BootMediaList{}
		if err := s.Client.List(ctx, list, client.InNamespace(s.Namespace)); err != nil || !s.anyUsable(live, list.Items) {
			continue
		}
		if err := s.loaders.Ensure(ctx); err != nil && ctx.Err() == nil {
			s.Log.Error("network starts: Cloister tries again in a minute", "error", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Minute):
			}
		}
	}
}

func (s *server) anyUsable(live *settings, all []v1alpha1.BootMedia) bool {
	for i := range all {
		if !media.Revoked(&all[i]) && s.now().Before(media.ExpiresAt(&all[i], live.lifetimeHours)) {
			return true
		}
	}
	return false
}

// networkStarts remembers the last file that a machine asked for, for each boot media. The media's status shows it: so
// a person can tell a wrong DHCP server, where nothing arrives here, from what goes wrong later.
type networkStarts struct {
	mu   sync.Mutex
	seen map[string]v1alpha1.NetworkStartStatus
}

func (n *networkStarts) note(m *v1alpha1.BootMedia, r *http.Request, now time.Time) {
	file := r.PathValue("file")
	if file != "rootfs" && file != "config.ign" && byAPerson(r) {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.seen == nil {
		n.seen = map[string]v1alpha1.NetworkStartStatus{}
	}
	n.seen[string(m.UID)] = v1alpha1.NetworkStartStatus{File: file, At: metav1.NewTime(now.UTC().Truncate(time.Second))}
}

// byAPerson tells that a file goes to somebody who fills a TFTP server, and to no machine that starts. Firmware has
// many names for itself, so what is not known counts as a machine.
func byAPerson(r *http.Request) bool {
	for _, program := range []string{"curl/", "Wget/", "Mozilla/"} {
		if strings.HasPrefix(r.UserAgent(), program) {
			return true
		}
	}
	return false
}

// last is what the media's status should say. After a restart of the boot server it goes on with what is there.
func (n *networkStarts) last(m *v1alpha1.BootMedia) *v1alpha1.NetworkStartStatus {
	n.mu.Lock()
	defer n.mu.Unlock()
	if s, ok := n.seen[string(m.UID)]; ok {
		return &s
	}
	return m.Status.NetworkStart
}
