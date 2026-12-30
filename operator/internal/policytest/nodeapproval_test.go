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
	for _, sign := range []string{",", "#"} {
		a = get()
		a.Spec.Disk.Path += sign + "x"
		if err := opal.Update(ctx, a); !apierrors.IsInvalid(err) {
			t.Errorf("a disk with %q in its name: %v", sign, err)
		}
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

// A machine that is a node of the cluster that Cloister runs on, or becomes one, is not for Cloister's administrators:
// they cannot delete its host or free it. The administrators of that cluster can, and so can k4all's operator.
func TestHostOfAK4allNode(t *testing.T) {
	e := policytest.StartWith(t, "hostedClusters.enabled=false")
	ctx := t.Context()
	e.Create(t, &rbacv1.ClusterRole{ObjectMeta: policytest.Meta("", "k4all-operator"), Rules: []rbacv1.PolicyRule{
		{APIGroups: []string{k4allv1.GroupVersion.Group}, Resources: []string{"nodeapprovals"}, Verbs: []string{"*"}},
		{APIGroups: []string{v1.GroupVersion.Group}, Resources: []string{"hosts"}, Verbs: []string{"get", "list", "delete"}},
	}})
	const collector = "system:serviceaccount:kube-system:generic-garbage-collector"
	e.Grant(t, "opal", "k4all-operator")
	e.Grant(t, "ada", "cloister-admin")
	e.Grant(t, collector, "cluster-admin")
	ada, controller := e.As(t, "ada"), e.As(t, policytest.Controller)
	host := func(name string) *v1.Host {
		h := &v1.Host{ObjectMeta: policytest.Meta(policytest.Namespace, name)}
		if err := e.Admin.Get(ctx, client.ObjectKeyFromObject(h), h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	at := func(name string, step v1.K4allStep) {
		t.Helper()
		e.Create(t, &v1.Host{ObjectMeta: policytest.Meta(policytest.Namespace, name)})
		h := host(name)
		h.Status.K4all = &v1.K4allClaim{Approval: "one", ApprovalUID: "u", Release: "v2.8.6", Step: step, Since: metav1.Now(), NodeName: "worker-7"}
		if err := controller.Status().Update(ctx, h); err != nil {
			t.Fatalf("Cloister's controller writes %s: %v", step, err)
		}
	}
	forbidden := func(what string, err error) {
		t.Helper()
		if !apierrors.IsForbidden(err) || !strings.Contains(err.Error(), "the cluster that") {
			t.Errorf("%s: %v", what, err)
		}
	}
	at("node", v1.K4allJoined)
	e.WaitActive(t, "cloister-k4all-host", func(ctx context.Context) error {
		return ada.Delete(ctx, host("node"), client.DryRunAll)
	})
	for name, step := range map[string]v1.K4allStep{"accepted": v1.K4allAccepted, "installing": v1.K4allInstalling, "installed": v1.K4allInstalled, "joined": v1.K4allJoined} {
		at(name, step)
		forbidden("cloister-admin deletes a host at "+name, ada.Delete(ctx, host(name)))
		forbidden("an owner that is gone deletes a host at "+name, e.As(t, collector).Delete(ctx, host(name)))
		h := host(name)
		h.Status.K4all = nil
		forbidden("cloister-admin frees a host at "+name, ada.Status().Update(ctx, h))
		h = host(name)
		h.Status.K4all.Step = v1.K4allFailed
		forbidden("cloister-admin fails a host at "+name, ada.Status().Update(ctx, h))
	}
	at("failed", v1.K4allFailed)
	if err := ada.Delete(ctx, host("failed")); err != nil {
		t.Errorf("a host whose installation failed is free: %v", err)
	}

	// Everything else of the hosts stays as it was.
	e.Create(t, &v1.Host{ObjectMeta: policytest.Meta(policytest.Namespace, "free")})
	h := host("free")
	h.Status.K4all = host("node").Status.K4all
	forbidden("cloister-admin makes a node of this cluster up", ada.Status().Update(ctx, h))
	h = host("free")
	h.Status.Message = "x"
	if err := ada.Status().Update(ctx, h); err != nil {
		t.Errorf("another field of the status: %v", err)
	}
	h = host("node")
	h.Labels = map[string]string{"rack": "a"}
	if err := ada.Update(ctx, h); err != nil {
		t.Errorf("a label on the host of a node: %v", err)
	}
	if err := ada.Delete(ctx, host("free")); err != nil {
		t.Errorf("a free host: %v", err)
	}
	if err := e.As(t, "opal").Delete(ctx, host("node")); err != nil {
		t.Errorf("k4all's operator deletes the host of a node that is gone: %v", err)
	}
	if err := e.Admin.Delete(ctx, host("installed")); err != nil {
		t.Errorf("an administrator of the cluster: %v", err)
	}
}

// The addresses in the settings stand in scripts that run as root on the machines. What people have there goes on working.
func TestAddressesInTheSettings(t *testing.T) {
	e := policytest.StartWith(t, "hostedClusters.enabled=false")
	ctx := t.Context()
	e.Grant(t, "ada", "cloister-admin")
	ada := e.As(t, "ada")
	c := &v1.CloisterConfig{ObjectMeta: metav1.ObjectMeta{Name: v1.ConfigName}}
	if err := client.IgnoreAlreadyExists(ada.Create(ctx, c)); err != nil {
		t.Fatal(err)
	}
	set := func(external, node string) error {
		if err := ada.Get(ctx, client.ObjectKeyFromObject(c), c); err != nil {
			t.Fatal(err)
		}
		c.Spec.Metal.ExternalURL, c.Spec.NodeAddress = external, node
		return ada.Update(ctx, c)
	}
	for _, good := range [][2]string{
		{"https://192.0.2.1:30443", ""}, {"https://boot.example", "192.0.2.1"}, {"https://boot-1.lab.example:8443/", "node-1.lab.example"},
		{"https://[2001:db8::1]:30443", "2001:db8::1"}, {"", ""},
	} {
		if err := set(good[0], good[1]); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
	if err := ada.Patch(ctx, c, client.RawPatch("application/merge-patch+json", []byte(`{"spec":{"nodeAddress":"","metal":{"externalURL":""}}}`))); err != nil {
		t.Errorf("empty settings: %v", err)
	}
	for _, bad := range [][2]string{
		{"https://192.0.2.1$(id):30443", ""}, {"https://a;id", ""}, {"https://a'b", ""}, {"https://a b", ""}, {"http://boot.example", ""},
		{"https://boot.example\nx", ""}, {"", "192.0.2.1`id`"}, {"", "a b"}, {"", "node\n"},
	} {
		if err := set(bad[0], bad[1]); !apierrors.IsInvalid(err) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
