package hosted

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	clocktesting "k8s.io/utils/clock/testing"
)

// Which failure of a call costs everybody their connection to the cluster, and what the caller is told.
func TestFailed(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	for _, tc := range []struct {
		name        string
		err         error
		bodyFailure error
		answered    bool

		// kept: the connection stays. rechecked: its Secret is read again before the usual time.
		kept, rechecked bool
		code            int
		text            string
	}{
		{name: "the hosted API server is gone", err: refused, code: 503, text: "does not answer"},
		{name: "the hosted API server breaks off", err: io.ErrUnexpectedEOF, code: 503, text: "does not answer"},
		{name: "a 401", err: errUnauthorized, kept: true, rechecked: true, code: 503, text: "not signed in (401)"},
		{name: "a redirect to another server", err: errRedirect, kept: true, code: 503, text: "redirect to another server"},
		{name: "the caller's body breaks off", err: io.ErrUnexpectedEOF, bodyFailure: io.ErrUnexpectedEOF, kept: true, code: 400, text: "could not be read to its end"},
		{name: "the session cannot be handed to the caller", err: errors.New("hijack failed"), answered: true, kept: true, code: 503, text: "the session could not be opened"},
		// A 401 is no accepted answer, whatever else went wrong: it still has the Secret read again.
		{name: "a 401 and a broken body", err: errUnauthorized, bodyFailure: io.ErrUnexpectedEOF, kept: true, rechecked: true, code: 503, text: "not signed in (401)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := clocktesting.NewFakePassiveClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
			connector := &Connector{Clock: now}
			conn := newConnection("demo", "uid/1", &credentials{host: "demo-cp.cloister-demo.svc:6443"}, nil)
			e := connector.entry("demo")
			e.conn, e.checked = conn, now.Now()

			var told error
			f := Forwarding{Conn: conn, Connections: connector, Fail: func(_ http.ResponseWriter, err error) { told = err }}
			f.failed(httptest.NewRecorder(), tc.err, tc.bodyFailure, tc.answered)

			if kept := connector.entry("demo").conn == conn; kept != tc.kept {
				t.Errorf("the connection was kept: %v", kept)
			}
			if rechecked := e.checked.Before(now.Now()); tc.kept && rechecked != tc.rechecked {
				t.Errorf("the Secret is read again early: %v", rechecked)
			}
			if told == nil {
				t.Fatal("the caller got no answer")
			}
			var status apierrors.APIStatus
			if !errors.As(told, &status) || int(status.Status().Code) != tc.code || !strings.Contains(told.Error(), tc.text) {
				t.Errorf("the caller was told %v", told)
			}
			// What the caller reads names no address, key or inner error.
			if strings.Contains(told.Error(), "connection refused") || strings.Contains(told.Error(), "hijack") || strings.Contains(told.Error(), "EOF") {
				t.Errorf("the answer carries the inner error: %v", told)
			}
		})
	}
}

// The transport closes the caller's body when the hosted API server fails first. A read that fails after that says
// nothing about the caller.
func TestCallerBody(t *testing.T) {
	broken := errors.New("the caller's connection broke")
	for _, tc := range []struct {
		name        string
		closedFirst bool
		err         error
		failed      bool
	}{
		{"the end of the body", false, io.EOF, false},
		{"a read that fails", false, broken, true},
		{"a read that fails after the body was closed", true, broken, false},
	} {
		body := &callerBody{ReadCloser: io.NopCloser(failingReader{tc.err})}
		if tc.closedFirst {
			_ = body.Close()
		}
		if _, err := body.Read(make([]byte, 8)); !errors.Is(err, tc.err) {
			t.Errorf("%s: the read gave %v", tc.name, err)
		}
		if failed := body.failure() != nil; failed != tc.failed {
			t.Errorf("%s: counted as the caller's failure: %v", tc.name, failed)
		}
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }
