package policytest_test

import (
	"context"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/policytest"
)

func nodeApproval(name string) *k4allv1.NodeApproval {
	return &k4allv1.NodeApproval{ObjectMeta: policytest.Meta(policytest.Namespace, name), Spec: k4allv1.NodeApprovalSpec{
		HostName: "host-1", Start: "0011223344556677", KickstartSecretName: name, ExpiresAt: metav1.NewTime(time.Now().Add(time.Hour).Truncate(time.Second)),
		Disk:      k4allv1.ApprovedDisk{Path: "/dev/disk/by-id/ata-A", Serial: "A", Bytes: 500_000_000_000},
		Installer: k4allv1.InstallerSource{Release: "v2.8.6", ListURL: "https://example.com/installer-files.json", ListSHA256: strings.Repeat("a", 64)},
	}}
}

// Who may say that a machine becomes a node of the cluster that Cloister runs on, with the boot server alone as with
// hosted clusters. "opal" stands for k4all's operator, with a role that only an administrator of the cluster can make.
func TestOnlyK4allApprovesItsNodes(t *testing.T) {
	e := policytest.StartWith(t, "hostedClusters.enabled=false")
	ctx := t.Context()
	e.Create(t, &rbacv1.ClusterRole{ObjectMeta: policytest.Meta("", "k4all-operator"), Rules: []rbacv1.PolicyRule{
		{APIGroups: []string{k4allv1.GroupVersion.Group}, Resources: []string{"nodeapprovals", "nodeapprovals/status"}, Verbs: []string{"*"}},
	}}, &corev1.Secret{ObjectMeta: policytest.Meta(policytest.Namespace, "one"), Data: map[string][]byte{"kickstart": []byte("join data")}})
	e.Grant(t, "opal", "k4all-operator")
	for user, role := range map[string]string{"vic": "cloister-viewer", "olga": "cloister-operator", "ada": "cloister-admin"} {
		e.Grant(t, user, role)
	}
	opal := e.As(t, "opal")
	one := nodeApproval("one")
	if err := opal.Create(ctx, one.DeepCopy()); err != nil {
		t.Fatalf("k4all's operator: %v", err)
	}
	const boot = "system:serviceaccount:" + policytest.Namespace + ":cloister-boot"
	for _, user := range []string{"vic", "olga", "ada", policytest.Controller, boot} {
		as := e.As(t, user)
		if err := as.Create(ctx, nodeApproval("two")); !apierrors.IsForbidden(err) {
			t.Errorf("%s makes an approval: %v", user, err)
		}
		now := &k4allv1.NodeApproval{}
		if err := as.Get(ctx, client.ObjectKeyFromObject(one), now); err != nil {
			t.Errorf("%s cannot read why a machine waits: %v", user, err)
			continue
		}
		now.Spec.HostName = "host-2"
		if err := as.Update(ctx, now); !apierrors.IsForbidden(err) {
			t.Errorf("%s changes an approval: %v", user, err)
		}
		if err := as.Delete(ctx, one.DeepCopy()); !apierrors.IsForbidden(err) {
			t.Errorf("%s takes an approval back: %v", user, err)
		}
		err := as.Status().Update(ctx, now)
		if own := user == policytest.Controller || user == boot; own != (err == nil) {
			t.Errorf("%s writes the status of an approval: %v", user, err)
		}
		if user != policytest.Controller {
			if err := as.Get(ctx, client.ObjectKey{Namespace: policytest.Namespace, Name: "one"}, &corev1.Secret{}); !apierrors.IsForbidden(err) {
				t.Errorf("%s reads the kickstart: %v", user, err)
			}
		}
	}

	// Before the machine has its data the approval changes and goes; after it neither, until the installation ended.
	get := func() *k4allv1.NodeApproval {
		a := &k4allv1.NodeApproval{}
		if err := opal.Get(ctx, client.ObjectKeyFromObject(one), a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	a := get()
	a.Spec.KernelArguments = []string{"ip=192.0.2.9::192.0.2.1:255.255.255.0::eno1:none"}
	if err := opal.Update(ctx, a); err != nil {
		t.Errorf("a change before the data went out: %v", err)
	}
	a.Spec.KernelArguments = []string{"init=/bin/sh"}
	if err := opal.Update(ctx, a); !apierrors.IsInvalid(err) {
		t.Errorf("any argument for the kernel: %v", err)
	}
	fetched := metav1.Now()
	a = get()
	a.Status.FetchedAt, a.Status.Phase = &fetched, k4allv1.ApprovalInstalling
	if err := e.As(t, boot).Status().Update(ctx, a); err != nil {
		t.Fatal(err)
	}
	a = get()
	a.Spec.HostName = "host-2"
	if err := opal.Update(ctx, a); !apierrors.IsInvalid(err) || !strings.Contains(err.Error(), "join data already") {
		t.Errorf("a change after the data went out: %v", err)
	}
	e.WaitActive(t, "cloister-nodeapproval-fetched", func(ctx context.Context) error {
		return opal.Delete(ctx, one.DeepCopy(), client.DryRunAll)
	})
	if err := opal.Delete(ctx, one.DeepCopy()); !apierrors.IsForbidden(err) || !strings.Contains(err.Error(), "cannot be taken back") {
		t.Errorf("taken back after the data went out: %v", err)
	}
	a = get()
	a.Status.Phase = k4allv1.ApprovalFailed
	if err := e.As(t, policytest.Controller).Status().Update(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := opal.Delete(ctx, one.DeepCopy()); err != nil {
		t.Errorf("after the end it goes: %v", err)
	}
}

// A machine has one destination. The API server itself decides it, whichever writer comes second.
func TestAHostHasOneDestination(t *testing.T) {
	e := policytest.StartWith(t, "hostedClusters.enabled=false")
	ctx := t.Context()
	e.Grant(t, "ada", "cloister-admin")
	ada, controller := e.As(t, "ada"), e.As(t, policytest.Controller)
	take := &v1.K4allClaim{Approval: "one", ApprovalUID: "u", Release: "v2.8.6", Step: v1.K4allAccepted, Since: metav1.Now()}
	host := func(name string) *v1.Host {
		h := &v1.Host{ObjectMeta: policytest.Meta(policytest.Namespace, name)}
		if err := e.Admin.Get(ctx, client.ObjectKeyFromObject(h), h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	refused := func(what string, err error) {
		t.Helper()
		if !apierrors.IsInvalid(err) || !strings.Contains(err.Error(), "cluster that Cloister runs on") {
			t.Errorf("%s: %v", what, err)
		}
	}
	e.Create(t, &v1.Host{ObjectMeta: policytest.Meta(policytest.Namespace, "host-1")}, &v1.Host{ObjectMeta: policytest.Meta(policytest.Namespace, "host-2")})

	h := host("host-1")
	h.Status.K4all = take
	if err := controller.Status().Update(ctx, h); err != nil {
		t.Fatal(err)
	}
	refused("approve a machine of this cluster", ada.Patch(ctx, host("host-1"), client.RawPatch("application/merge-patch+json", []byte(`{"spec":{"approved":true}}`))))
	h = host("host-1")
	h.Status.ClaimedBy = &v1.HostClaim{Cluster: "demo", Pool: "metal", Namespace: "cloister-demo", Machine: "m1"}
	refused("claim a machine of this cluster", controller.Status().Update(ctx, h))

	if err := ada.Patch(ctx, host("host-2"), client.RawPatch("application/merge-patch+json", []byte(`{"spec":{"approved":true}}`))); err != nil {
		t.Fatalf("an approval for hosted clusters is as before: %v", err)
	}
	h = host("host-2")
	h.Status.K4all = take
	refused("take an approved machine for this cluster", controller.Status().Update(ctx, h))
}
