// Package bootserver is `cloister boot`: it serves the boot media and answers the agents of the machines that
// started from them. It is the one part of Cloister that strangers can reach, so every request proves something:
// a signed link, a boot media's token, or a host's credential.
package bootserver

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/address"
	"github.com/kalik1/cloister/operator/internal/metal/imagecache"
	"github.com/kalik1/cloister/operator/internal/metal/installerfiles"
	"github.com/kalik1/cloister/operator/internal/metal/keys"
	"github.com/kalik1/cloister/operator/internal/metal/netboot"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
)

// Options of the boot server.
type Options struct {
	// Client reads straight from the API server, without a cache: what a machine may do is decided on the
	// objects as they are now.
	Client client.Client
	// Namespace of Cloister. Empty: cloister-system.
	Namespace string
	// DataDir is the volume for the Fedora CoreOS images.
	DataDir string
	// AgentsDir holds the agent as cloister-linux-amd64 and cloister-linux-arm64.
	AgentsDir string
	// DownloadsDir may hold a proxy and a CA for downloads (downloadClient).
	DownloadsDir string
	// HTTPSAddr and HTTPAddr to listen on, as ":8443" and ":8080".
	HTTPSAddr, HTTPAddr string
	// StreamsURL is Fedora's list of releases, or a mirror's. Empty: Fedora's.
	StreamsURL string
	Log        *slog.Logger
}

type server struct {
	Options
	keys   *keys.Store
	cache  *imagecache.Cache
	agents *agentBinaries
	// installers are the files of k4all's installer.
	installers *installerfiles.Store
	// loaders are what firmware starts from the network.
	loaders *netboot.Store
	live    atomic.Pointer[settings]
	// asked remembers how far the last network start of each media came.
	asked networkStarts
	// tickets remembers which machine used a ticket of a network start.
	tickets ticketBook
	now     func() time.Time
}

// settings change while the server runs: it looks at them every minute.
type settings struct {
	urls          address.URLs
	ca            []byte
	certificate   *tls.Certificate
	signingKey    []byte
	enrolmentKey  []byte
	lifetimeHours int32
	stream        string
}

// Run serves until the context ends.
func Run(ctx context.Context, o Options) error {
	s := newServer(o)
	if err := s.refresh(ctx); err != nil {
		// An address that is not known yet is no reason to crash: the probe says not ready, the log says why.
		s.Log.Error("not ready yet", "error", err)
	}

	secure := &http.Server{
		Addr: s.HTTPSAddr, Handler: s.httpsHandler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: s.certificate},
		ErrorLog:  slog.NewLogLogger(s.Log.Handler(), slog.LevelDebug),
	}
	plain := &http.Server{
		Addr: s.HTTPAddr, Handler: s.httpHandler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute,
		ErrorLog: slog.NewLogLogger(s.Log.Handler(), slog.LevelDebug),
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() { cancel(secure.ListenAndServeTLS("", "")) }()
	go func() { cancel(plain.ListenAndServe()) }()
	go s.keepFresh(ctx)
	go s.keepImages(ctx)
	go s.keepInstallers(ctx)
	go s.keepLoaders(ctx)
	go s.keepListening(ctx)
	s.Log.Info("serving", "https", s.HTTPSAddr, "http", s.HTTPAddr)

	<-ctx.Done()
	stop, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	_ = secure.Shutdown(stop)
	_ = plain.Shutdown(stop)
	if err := context.Cause(ctx); !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func newServer(o Options) *server {
	if o.Namespace == "" {
		o.Namespace = v1alpha1.SystemNamespace
	}
	if o.StreamsURL == "" {
		o.StreamsURL = imagecache.StreamsURL
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	internet := &http.Client{Transport: downloads(o.DownloadsDir)}
	return &server{
		Options: o,
		keys:    &keys.Store{Client: o.Client, Namespace: o.Namespace},
		cache:   &imagecache.Cache{Dir: o.DataDir, Client: internet, StreamsURL: o.StreamsURL},
		agents:  &agentBinaries{dir: o.AgentsDir},
		now:     time.Now,

		installers: &installerfiles.Store{Dir: o.DataDir, Client: internet},
		loaders:    &netboot.Store{Dir: o.DataDir, Client: internet, Release: netboot.Pinned},
	}
}

func (s *server) keepFresh(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := s.refresh(ctx); err != nil {
				s.Log.Error("could not refresh the settings; going on with the last ones", "error", err)
			}
		}
	}
}

// refresh reads the settings, the keys and the address, and makes a new certificate when one is due.
func (s *server) refresh(ctx context.Context) error {
	cfg := &v1alpha1.CloisterConfig{}
	if err := s.Client.Get(ctx, client.ObjectKey{Name: v1alpha1.ConfigName}, cfg); err != nil {
		return fmt.Errorf("read the CloisterConfig: %w", err)
	}
	next := &settings{lifetimeHours: cfg.Spec.Metal.MediaLifetimeHours, stream: cfg.Spec.Metal.Stream}
	if next.stream == "" {
		next.stream = "stable"
	}
	var err error
	if next.signingKey, err = s.keys.SigningKey(ctx); err != nil {
		return err
	}
	if next.enrolmentKey, err = s.keys.EnrolmentKey(ctx); err != nil {
		return err
	}
	if next.urls, err = address.Resolve(ctx, s.Client, s.Namespace); err != nil {
		return err
	}
	now := s.now()
	if next.certificate, err = s.keys.Certificate(ctx, []string{next.urls.Host}, now); err != nil {
		return err
	}
	if next.ca, err = s.keys.CA(ctx, now); err != nil {
		return err
	}
	s.live.Store(next)
	return nil
}

func (s *server) certificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	if c := s.live.Load(); c != nil {
		return c.certificate, nil
	}
	return nil, errors.New("the boot server is not ready yet")
}

// httpsHandler has everything that is secret or must not be changed on the way.
func (s *server) httpsHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /media/{file}", s.signed(s.serveISO))
	mux.HandleFunc("GET /start/{media}/{host}/{file}", s.signed(s.serveStart))
	mux.HandleFunc("GET "+protocol.PathBinary+"{file}", s.serveAgent)
	mux.HandleFunc("POST "+protocol.PathEnrol, post(s, s.enrol))
	mux.HandleFunc("POST "+protocol.PathReport, hostPost(s, s.report))
	mux.HandleFunc("POST "+protocol.PathInstall, hostPost(s, s.install))
	mux.HandleFunc("POST "+protocol.PathInstaller, hostPost(s, s.installer))
	mux.HandleFunc("POST "+protocol.PathInstallerData, hostPost(s, s.installerData))
	mux.HandleFunc("POST "+protocol.PathInstallerStart, hostPost(s, s.installerStart))
	mux.HandleFunc("POST "+protocol.PathInstallerReport+"{event}", s.installerReport)
	mux.HandleFunc("GET "+pathInstallerFiles+"{proof}/{arch}/{list}/{place...}", s.serveInstaller)
	mux.HandleFunc("GET /readyz", s.ready)
	return mux
}

// httpHandler has what iPXE and a starting kernel cannot fetch over HTTPS with a private CA. Nothing in it is
// secret.
func (s *server) httpHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /pxe/{media}/{file}", s.signed(s.servePXE))
	mux.HandleFunc("GET /pxe/{media}/{pass}/{file}", s.serveFolder)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ok") })
	mux.HandleFunc("GET /readyz", s.ready)
	return mux
}

func (s *server) ready(w http.ResponseWriter, _ *http.Request) {
	if s.live.Load() == nil {
		http.Error(w, "the settings could not be read yet; see the log", http.StatusServiceUnavailable)
		return
	}
	fmt.Fprintln(w, "ok")
}
