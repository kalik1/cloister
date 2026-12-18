package core

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// What is in a hosted cluster is decided by its own people, and one controller with one memory limit reads all of
// them. So everything it reads from one has a size: a cluster that goes over it gets an error of its own, and the
// others never notice.
const (
	// maxHostedAnswer is the most one answer of a hosted API server may weigh. A page of the largest objects that
	// make sense is far below.
	maxHostedAnswer = 32 << 20
	// hostedPage is how many objects are asked for at a time.
	hostedPage = 50
	// maxHostedObjects is the most objects of one kind the controller goes through in a hosted cluster.
	maxHostedObjects = 5000
	// maxKeptBytes is the most it keeps of a list, after dropping what it does not use.
	maxKeptBytes = 8 << 20
	// insideBudget is the time one round may spend in a hosted cluster: a worker is not held for longer.
	insideBudget = 2 * time.Minute
)

// hostedLimitError says that a hosted cluster holds more than the controller reads. Trying again does not help:
// somebody has to remove objects in that cluster.
type hostedLimitError struct{ text string }

func (e *hostedLimitError) Error() string { return e.text }

func overHostedLimit(err error) bool {
	var l *hostedLimitError
	return errors.As(err, &l)
}

func megabytes(n int64) int64 { return n >> 20 }

// limitAnswers makes an answer that is larger than max bytes an error, before it is all in memory. It counts what
// is read, after decompression: the size a server announces proves nothing.
func limitAnswers(max int64) func(http.RoundTripper) http.RoundTripper {
	return func(next http.RoundTripper) http.RoundTripper {
		return roundTripper(func(req *http.Request) (*http.Response, error) {
			resp, err := next.RoundTrip(req)
			if err != nil || resp.Body == nil {
				return resp, err
			}
			resp.Body = &limitedBody{ReadCloser: resp.Body, left: max, max: max, what: req.Method + " " + req.URL.Path}
			return resp, nil
		})
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type limitedBody struct {
	io.ReadCloser
	left, max int64
	what      string
}

func (b *limitedBody) Read(p []byte) (int, error) {
	// One byte more than allowed is asked for: only so is "exactly the limit" told from "more".
	if int64(len(p)) > b.left+1 {
		p = p[:b.left+1]
	}
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	if b.left < 0 {
		return 0, &hostedLimitError{fmt.Sprintf("the hosted API server answered %s with more than %d MiB, which Cloister does not read: "+
			"the cluster holds very large objects of this kind. Remove them or make them smaller", b.what, megabytes(b.max))}
	}
	return n, err
}

// eachPage goes through a kind of the hosted cluster page by page and hands each page to visit, so that the
// controller never holds the whole list. list stays empty: it says which kind is wanted. What visit keeps of a page
// is its own to limit.
func eachPage[L client.ObjectList](ctx context.Context, c client.Reader, list L, visit func(L) error, opts ...client.ListOption) error {
	seen, token := 0, ""
	for {
		// A new list each time: a decoder may leave fields of the page before in one that is used again.
		page := list.DeepCopyObject().(L)
		if err := c.List(ctx, page, append([]client.ListOption{client.Limit(hostedPage), client.Continue(token)}, opts...)...); err != nil {
			return err
		}
		if seen += meta.LenList(page); seen > maxHostedObjects {
			return &hostedLimitError{fmt.Sprintf("the hosted cluster has more than %d objects of the kind %T, and Cloister does not read more: remove some", maxHostedObjects, list)}
		}
		if err := visit(page); err != nil {
			return err
		}
		if token = page.GetContinue(); token == "" {
			return nil
		}
	}
}

// keepBudget counts what is kept of a list.
type keepBudget struct{ left int }

// take books n bytes, and refuses when that is too much.
func (b *keepBudget) take(n int, kind string) error {
	if b.left -= n; b.left < 0 {
		return &hostedLimitError{fmt.Sprintf("the %s of the hosted cluster are more than Cloister keeps in memory (%d MiB): remove some, or make them smaller", kind, megabytes(maxKeptBytes))}
	}
	return nil
}
