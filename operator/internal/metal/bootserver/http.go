package bootserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/enrol"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/protocol"
	"github.com/kalik1/cloister/operator/internal/metal/signedurl"
)

// maxBody is far more than the inventory of any machine.
const maxBody = 1 << 20

// refusal is an answer the machine or the person gets to read. Every other error is logged and answered with a
// plain "internal error": what it says could help a stranger.
type refusal struct {
	code    int
	message string
}

func (r refusal) Error() string { return r.message }

func refuse(code int, message string) error { return refusal{code, message} }

func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var said refusal
	if !errors.As(err, &said) {
		s.Log.Error("request failed", "path", unsigned(r), "from", r.RemoteAddr, "error", err)
		said = refusal{http.StatusInternalServerError, "the boot server had a problem; its log says which"}
	}
	writeJSON(w, said.code, protocol.Error{Error: said.message})
}

// unsigned is the path of a request for the log. The folder of a network start has its signature in the path, and a log is
// no place for a credential.
func unsigned(r *http.Request) string {
	if pass := r.PathValue("pass"); pass != "" {
		return strings.Replace(r.URL.Path, "/"+pass+"/", "/<pass>/", 1)
	}
	return r.URL.Path
}

func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// post is a JSON request without a credential.
func post[Q, A any](s *server, do func(context.Context, *settings, Q) (A, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		live := s.live.Load()
		if live == nil {
			s.fail(w, r, refuse(http.StatusServiceUnavailable, "the boot server is not ready yet"))
			return
		}
		var q Q
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&q); err != nil {
			s.fail(w, r, refuse(http.StatusBadRequest, "the request is not valid JSON"))
			return
		}
		a, err := do(r.Context(), live, q)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, a)
	}
}

// hostPost is a JSON request of an enrolled machine: the handler gets the host the credential belongs to, and no
// way to name another one.
func hostPost[Q, A any](s *server, do func(context.Context, *v1alpha1.Host, hostrecord.Record, Q) (A, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h, record, err := s.authenticate(r)
		if err == nil {
			err = s.endStart(r.Context(), h, &record)
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		post(s, func(ctx context.Context, _ *settings, q Q) (A, error) { return do(ctx, h, record, q) })(w, r)
	}
}

func (s *server) authenticate(r *http.Request) (*v1alpha1.Host, hostrecord.Record, error) {
	denied := refuse(http.StatusUnauthorized, "this machine must enrol again")
	name, secret, ok := enrol.ParseBearer(r.Header.Get("Authorization"))
	if !ok {
		return nil, hostrecord.Record{}, denied
	}
	h := &v1alpha1.Host{}
	err := s.Client.Get(r.Context(), client.ObjectKey{Namespace: s.Namespace, Name: name}, h)
	if apierrors.IsNotFound(err) || apierrors.IsInvalid(err) || apierrors.IsBadRequest(err) {
		return nil, hostrecord.Record{}, denied
	}
	if err != nil {
		return nil, hostrecord.Record{}, err
	}
	record, err := hostrecord.Load(r.Context(), s.Client, h)
	if err != nil {
		return nil, hostrecord.Record{}, err
	}
	if !enrol.CheckCredential(secret, record.CredentialHash) || !h.DeletionTimestamp.IsZero() {
		return nil, hostrecord.Record{}, denied
	}
	// What was given to a start of an installed machine ends with that node: for anything else the machine enrols
	// again, and is looked at like every machine that comes back.
	if record.DiskOnly && !hoststate.NodeOnDisk(h) {
		return nil, hostrecord.Record{}, denied
	}
	return h, record, nil
}

// endStart ends a start by Cloister once the machine uses the credential it got for it: from here on the token in
// the ISO is worth nothing, whoever reads it.
func (s *server) endStart(ctx context.Context, h *v1alpha1.Host, record *hostrecord.Record) error {
	if record.Start == nil || !record.Start.Enrolled {
		return nil
	}
	nonce := record.Start.Nonce
	record.Start = nil
	return hostrecord.Change(ctx, s.Client, h, func(r *hostrecord.Record) {
		// A newer start, asked for in this very moment, stays.
		if r.Start != nil && r.Start.Enrolled && r.Start.Nonce == nonce {
			r.Start = nil
		}
	})
}

// signed lets a request through when its link was signed for this very path and has not expired.
func (s *server) signed(next func(http.ResponseWriter, *http.Request, *settings)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		live := s.live.Load()
		if live == nil {
			http.Error(w, "the boot server is not ready yet", http.StatusServiceUnavailable)
			return
		}
		if err := signedurl.Verify(live.signingKey, r.URL.Path, r.URL.Query(), s.now()); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		next(w, r, live)
	}
}
