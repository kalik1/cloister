package hosted

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/klog/v2"
)

// failed answers a call that could not be forwarded, and decides what becomes of the connection. Only a fault of
// the connection drops it: a new one costs a read of the cluster's Secret, new TLS sessions and the RBAC applied
// again in the hosted cluster, and whoever may call a cluster could ask for that with every call.
//
// bodyFailure is what went wrong reading the caller's body, if anything. answered says that the hosted API server
// had sent an answer the gateway accepted, so what failed came after.
func (f Forwarding) failed(w http.ResponseWriter, err, bodyFailure error, answered bool) {
	cluster := f.Conn.Cluster
	switch {
	case errors.Is(err, errRedirect):
		klog.ErrorS(err, "Forwarding to a hosted API server", "cluster", cluster)
		f.Fail(w, apierrors.NewServiceUnavailable(fmt.Sprintf("%s answered with a redirect to another server, which the gateway does not follow", cluster)))
	case errors.Is(err, errUnauthorized):
		// The hosted API server may have refused the gateway's certificate, because its keys changed. Or it passed on
		// the refusal of a kubelet or of an aggregated API, which looks the same from here. The next call reads the
		// Secret again soon, and keeps the connection if the keys are the same.
		f.Connections.Recheck(f.Conn)
		klog.ErrorS(err, "Forwarding to a hosted API server", "cluster", cluster)
		f.Fail(w, apierrors.NewServiceUnavailable(fmt.Sprintf(
			"%s answered that the call is not signed in (401). If its keys have just changed, try again in a moment. "+
				"If it goes on, its API server is refused by a node or by an aggregated API of that cluster: look at their logs", cluster)))
	case bodyFailure != nil:
		klog.V(2).InfoS("The body of a call to a hosted API server could not be read", "cluster", cluster, "err", bodyFailure)
		f.Fail(w, apierrors.NewBadRequest("the body of the request could not be read to its end"))
	case answered:
		klog.ErrorS(err, "Switching protocol with a hosted API server", "cluster", cluster)
		f.Fail(w, apierrors.NewServiceUnavailable(fmt.Sprintf(
			"the API server of %s answered, but the session could not be opened: see the gateway's log", cluster)))
	default:
		f.Connections.Invalidate(f.Conn)
		klog.ErrorS(err, "Forwarding to a hosted API server", "cluster", cluster)
		f.Fail(w, apierrors.NewServiceUnavailable(fmt.Sprintf("the API server of %s does not answer: check that its control plane runs", cluster)))
	}
}

// callerBody is the body of the caller's request. It remembers a read that failed: then the call ended for a reason
// of the caller's, and not of the hosted API server.
type callerBody struct {
	io.ReadCloser

	mu     sync.Mutex
	closed bool
	err    error
}

func (b *callerBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		b.mu.Lock()
		// The transport closes the body when the hosted API server fails first: a read that fails after that says
		// nothing about the caller.
		if !b.closed && b.err == nil {
			b.err = err
		}
		b.mu.Unlock()
	}
	return n, err
}

func (b *callerBody) Close() error {
	b.mu.Lock()
	b.closed = true
	b.mu.Unlock()
	return b.ReadCloser.Close()
}

func (b *callerBody) failure() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.err
}
