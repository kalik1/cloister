package bootserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"io"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/enrol"
	"github.com/kalik1/cloister/operator/internal/metal/imagecache"
	"github.com/kalik1/cloister/operator/internal/metal/isoeditor"
	"github.com/kalik1/cloister/operator/internal/metal/liveconfig"
	"github.com/kalik1/cloister/operator/internal/metal/media"
	"github.com/kalik1/cloister/operator/internal/metal/signedurl"
)

// pxeLinkLifetime covers one start of a machine on a slow network.
const pxeLinkLifetime = 2 * time.Hour

// usable reads a BootMedia that may be downloaded now.
func (s *server) usable(ctx context.Context, live *settings, name string) (*v1alpha1.BootMedia, error) {
	m := &v1alpha1.BootMedia{}
	err := s.Client.Get(ctx, client.ObjectKey{Namespace: s.Namespace, Name: name}, m)
	if apierrors.IsNotFound(err) {
		return nil, refuse(http.StatusNotFound, "this boot media does not exist any more")
	}
	if err != nil {
		return nil, err
	}
	if media.Revoked(m) {
		return nil, refuse(http.StatusGone, "this boot media was revoked")
	}
	if !s.now().Before(media.ExpiresAt(m, live.lifetimeHours)) {
		return nil, refuse(http.StatusGone, "this boot media has expired; make a new one")
	}
	return m, nil
}

func (s *server) openBase(m *v1alpha1.BootMedia) (*os.File, *isoeditor.Image, imagecache.Base, error) {
	base, ok := s.cache.Current(media.Architecture(m))
	if !ok {
		return nil, nil, base, refuse(http.StatusServiceUnavailable, "the Fedora CoreOS image is still downloading; try again in a few minutes")
	}
	f, err := os.Open(base.Path)
	if err != nil {
		return nil, nil, base, err
	}
	image, err := isoeditor.Open(f, base.Size)
	if err != nil {
		f.Close()
		return nil, nil, base, err
	}
	return f, image, base, nil
}

// serveISO streams the cached image with the media's own config laid over it.
func (s *server) serveISO(w http.ResponseWriter, r *http.Request, live *settings) {
	name, isISO := strings.CutSuffix(r.PathValue("file"), ".iso")
	if !isISO {
		http.NotFound(w, r)
		return
	}
	s.serveImage(w, r, live, name, func(m *v1alpha1.BootMedia) string {
		return enrol.MediaToken(live.enrolmentKey, m.Name, string(m.UID))
	})
}

// serveStart streams the ISO for one start of one host through its baseboard controller. Its token is of no use to
// any other machine, and to this one only once: nothing worth reading stays in the virtual drive.
func (s *server) serveStart(w http.ResponseWriter, r *http.Request, live *settings) {
	nonce, isISO := strings.CutSuffix(r.PathValue("file"), ".iso")
	if !isISO {
		http.NotFound(w, r)
		return
	}
	s.serveImage(w, r, live, r.PathValue("media"), func(m *v1alpha1.BootMedia) string {
		return enrol.StartToken(live.enrolmentKey, m.Name, string(m.UID), r.PathValue("host"), nonce)
	})
}

func (s *server) serveImage(w http.ResponseWriter, r *http.Request, live *settings, name string, token func(*v1alpha1.BootMedia) string) {
	m, err := s.usable(r.Context(), live, name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, image, base, err := s.openBase(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer f.Close()
	config, err := liveconfig.Render(liveconfig.Options{
		BootURL: live.urls.HTTPS, CA: live.ca, Media: m,
		Token: token(m),
	})
	if err != nil {
		s.fail(w, r, refuse(http.StatusConflict, err.Error()))
		return
	}
	iso, err := image.Customize(config, m.Spec.KernelArguments)
	if err != nil {
		s.fail(w, r, refuse(http.StatusConflict, err.Error()))
		return
	}
	w.Header().Set("Content-Type", "application/vnd.efi.iso")
	w.Header().Set("Content-Disposition", `attachment; filename="cloister-`+m.Name+`.iso"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("ETag", etag(base.SHA256, string(config), strings.Join(m.Spec.KernelArguments, " ")))
	if r.Header.Get("Range") == "" {
		s.Log.Info("boot media downloaded", "media", m.Name, "from", r.RemoteAddr)
	}
	// ServeContent does ranges, and If-Range with the tag: a download that goes on after the media changed starts
	// again instead of mixing two ISOs.
	http.ServeContent(w, r, "", time.Time{}, io.NewSectionReader(iso, 0, base.Size))
}

func etag(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	return strconv.Quote(hex.EncodeToString(h.Sum(nil)[:16]))
}

// Files of a start over the network, by their place in the ISO.
var pxeImages = map[string]string{
	"kernel": "images/pxeboot/vmlinuz",
	"initrd": "images/pxeboot/initrd.img",
	"rootfs": "images/pxeboot/rootfs.img",
}

func (s *server) servePXE(w http.ResponseWriter, r *http.Request, live *settings) {
	m, err := s.usable(r.Context(), live, r.PathValue("media"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.asked.note(m, r, s.now())
	switch file := r.PathValue("file"); file {
	case shimFile:
		s.serveShim(w, r, m)
	case "boot.ipxe":
		script, err := s.ipxeScript(live, m)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, script)
	case "config.ign":
		// This travels in the clear: it holds a ticket that only lets a machine ask, and public things.
		config, err := liveconfig.Render(liveconfig.Options{
			BootURL: live.urls.HTTPS, CA: live.ca, Media: m,
			Token: enrol.NewTicket(live.enrolmentKey, m.Name, string(m.UID), s.now()),
		})
		if err != nil {
			s.fail(w, r, refuse(http.StatusConflict, err.Error()))
			return
		}
		w.Header().Set("Content-Type", "application/vnd.coreos.ignition+json")
		w.Write(config)
	default:
		path, ok := pxeImages[file]
		if !ok {
			http.Error(w, "the boot server has no such file for a network start", http.StatusNotFound)
			return
		}
		f, image, base, err := s.openBase(m)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		defer f.Close()
		e, err := image.Find(path)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("ETag", etag(base.SHA256, file))
		http.ServeContent(w, r, "", time.Time{}, image.Section(e))
	}
}

func (s *server) ipxeScript(live *settings, m *v1alpha1.BootMedia) (string, error) {
	if _, ok := s.cache.Current(media.Architecture(m)); !ok {
		return "", refuse(http.StatusServiceUnavailable, "the Fedora CoreOS image is still downloading; try again in a few minutes")
	}
	if err := isoeditor.CheckKernelArguments(m.Spec.KernelArguments); err != nil {
		return "", refuse(http.StatusConflict, err.Error())
	}
	link := map[string]string{}
	for _, file := range []string{"kernel", "initrd", "rootfs", "config.ign", shimFile} {
		u, err := signedurl.Sign(live.signingKey, live.urls.HTTP, "/pxe/"+m.Name+"/"+file, s.now().Add(pxeLinkLifetime))
		if err != nil {
			return "", err
		}
		link[file] = u
	}
	args := append([]string{
		"initrd=initrd", "coreos.live.rootfs_url=" + link["rootfs"],
		"ignition.firstboot", "ignition.platform.id=metal", "ignition.config.url=" + link["config.ign"],
	}, m.Spec.KernelArguments...)
	// Under Secure Boot the kernel is checked with the shim of who signed it. An iPXE without the command shim goes
	// on without it, as it always did.
	return fmt.Sprintf("#!ipxe\n# Cloister boot media %s\necho Starting the Cloister live system\nkernel %s %s\ninitrd --name initrd %s\n"+
		"iseq ${platform} efi && shim %s ||\nboot\n",
		m.Name, link["kernel"], strings.Join(args, " "), link["initrd"], link[shimFile]), nil
}
