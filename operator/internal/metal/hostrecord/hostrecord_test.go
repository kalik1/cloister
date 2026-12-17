package hostrecord

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

func host(name string) *v1alpha1.Host {
	return &v1alpha1.Host{ObjectMeta: metav1.ObjectMeta{Namespace: "cloister-system", Name: name}}
}

func TestInstallIsTakenOnce(t *testing.T) {
	ctx, c, h := t.Context(), fake.NewClientBuilder().Build(), host("one")
	if err := SaveInstall(ctx, c, h, Install{Task: "t1", Ignition: []byte(`{"a":1}`)}); err != nil {
		t.Fatal(err)
	}
	if in, err := LoadInstall(ctx, c, h); err != nil || in.Task != "t1" || string(in.Ignition) != `{"a":1}` {
		t.Fatalf("%+v %v", in, err)
	}
	if in, err := LoadInstall(ctx, c, host("two")); in != nil || err != nil {
		t.Errorf("another host got %+v, %v", in, err)
	}
	if err := TakeInstall(ctx, c, h, "t0"); !errors.Is(err, ErrTaken) {
		t.Errorf("data that was replaced: %v", err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	taken := 0
	for range 10 {
		wg.Go(func() {
			if TakeInstall(ctx, c, h, "t1") == nil {
				mu.Lock()
				taken++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if taken != 1 {
		t.Errorf("taken %d times", taken)
	}
}

// Many machines start at once and share the Secret: no record may get lost.
func TestRecordsOfManyHosts(t *testing.T) {
	ctx, c := t.Context(), fake.NewClientBuilder().Build()
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			h := host(fmt.Sprint("h", i))
			if err := Change(ctx, c, h, func(r *Record) { r.CredentialHash = h.Name }); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for i := range 12 {
		h := host(fmt.Sprint("h", i))
		if r, err := Load(ctx, c, h); err != nil || r.CredentialHash != h.Name {
			t.Errorf("%s: %+v %v", h.Name, r, err)
		}
	}
	if err := Forget(ctx, c, host("h1")); err != nil {
		t.Fatal(err)
	}
	if r, _ := Load(ctx, c, host("h1")); r.CredentialHash != "" {
		t.Error("a forgotten host is still known")
	}
	if r, _ := Load(ctx, c, host("h2")); r.CredentialHash != "h2" {
		t.Error("its neighbour is gone too")
	}
}
