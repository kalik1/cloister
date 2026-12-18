package infra

import (
	"context"
	"fmt"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/policytest"
)

// The chart's admission policy for what the controller runs (cloister-controller-workloads) must let the nodes
// through as the drivers make them: here the drivers work on a real API server with the controller's own rights.
func TestDriversWorkWithinTheControllersPolicies(t *testing.T) {
	e := policytest.Start(t)
	e.InstallOpenCRD(t, kindVM.Group, kindVM.Version, kindVM.Kind, "virtualmachines")
	e.InstallOpenCRD(t, kindVMI.Group, kindVMI.Version, kindVMI.Kind, "virtualmachineinstances")
	ctx := t.Context()
	// What the HostedCluster controller makes for a cluster with a pool of node pods.
	for ns, level := range map[string]string{"cloister-demo": "restricted", "cloister-demo-nodes": "privileged"} {
		e.Create(t,
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: map[string]string{v1.LabelCluster: "demo", "pod-security.kubernetes.io/enforce": level}}},
			&rbacv1.RoleBinding{
				ObjectMeta: policytest.Meta(ns, "cloister-infra"),
				RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "cloister-infra-namespace"},
				Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: policytest.ControllerAccount, Namespace: policytest.Namespace}},
			})
	}
	as := e.As(t, policytest.Controller)
	// The policy is in force once it refuses a pod that shares the host's users.
	e.WaitActive(t, "cloister-controller-workloads", func(ctx context.Context) error {
		pod := &corev1.Pod{ObjectMeta: policytest.Meta("cloister-demo-nodes", "probe"), Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "probe"}}}}
		return as.Create(ctx, pod, client.DryRunAll)
	})
	for i, tc := range []struct {
		name    string
		driver  Driver
		machine Machine
		made    client.Object
	}{
		{"a node pod", NewPodDriver(as, as), testMachine(t, "pod", `{}`), &corev1.Pod{}},
		{"a node pod with a volume", NewPodDriver(as, as), testMachine(t, "pod", `{"storageClassName":"fast"}`), &corev1.Pod{}},
		{"a virtual machine", NewVMDriver(as, as), testMachine(t, "vm", `{}`), newObject(kindVM, "", "")},
		{"a virtual machine with a volume", NewVMDriver(as, as), testMachine(t, "vm", `{"storageClassName":"fast"}`), newObject(kindVM, "", "")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.machine
			// A name of its own: nothing here finishes the deletion of the one before.
			m.Name = fmt.Sprintf("workers-abc12-n%d", i)
			m.Object.Name = m.Name
			st, err := tc.driver.Ensure(ctx, m)
			if err != nil || st.Failed || st.Reason == "Refused" {
				t.Fatalf("the driver could not make it: %+v, %v", st, err)
			}
			if err := e.Admin.Get(ctx, client.ObjectKey{Namespace: m.NodesNamespace, Name: m.Name}, tc.made); err != nil {
				t.Fatalf("it is not in the cluster: %v", err)
			}
			if _, err := tc.driver.Delete(ctx, m); err != nil {
				t.Fatalf("the driver could not remove it: %v", err)
			}
		})
	}
}
