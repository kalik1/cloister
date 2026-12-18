package infra

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// Some parameters name an object of this cluster that the controller may use and whoever makes the pool may not. The
// HostedCluster says which of them its nodes get. The pool is checked against it, and so is each node when it is made:
// the second check is the last gate, and it holds also when the pool was made before a change.

// networkRef is all that is taken of what Multus understands: no list, no interface name, no JSON.
var networkRef = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?/)?[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

// NetworkName is the full name, namespace/name, of a NetworkAttachmentDefinition as a node of the cluster means it. As
// for Multus, a name without a namespace is one of the VM's own namespace.
func NetworkName(cluster, name string) (string, error) {
	if !networkRef.MatchString(name) {
		return "", fmt.Errorf("network %q is not namespace/name of a NetworkAttachmentDefinition", name)
	}
	if !strings.Contains(name, "/") {
		name = v1.NodesNamespace(cluster) + "/" + name
	}
	return name, nil
}

// CheckNetwork returns the full name of a network that the cluster lets its nodes use, and an error for any other. A
// network can lead to the hosts or to another tenant, and no NetworkPolicy holds on it.
func CheckNetwork(hc *v1.HostedCluster, name string) (string, error) {
	full, err := NetworkName(hc.Name, name)
	if err != nil {
		return "", err
	}
	for _, a := range hc.Spec.Isolation.AllowedNetworks {
		if ok, err := NetworkName(hc.Name, a); err == nil && ok == full {
			return full, nil
		}
	}
	return "", fmt.Errorf("the cluster %s does not allow its nodes on the network %s. Who manages the cluster can add it to isolation.allowedNetworks", hc.Name, full)
}

// CheckRuntimeClass refuses a RuntimeClass that the cluster does not allow. A class can stand for a runtime that holds
// its containers in less, and can place their pods on hosts that are kept for something else.
func CheckRuntimeClass(hc *v1.HostedCluster, name string) error {
	if slices.Contains(hc.Spec.Isolation.AllowedRuntimeClasses, name) {
		return nil
	}
	return fmt.Errorf("the cluster %s does not allow the runtime class %s for its nodes. Who manages the cluster can add it to isolation.allowedRuntimeClasses", hc.Name, name)
}

// askCluster gives check the HostedCluster as it is now. refusal is for people: the cluster may allow it later.
func askCluster(ctx context.Context, live client.Reader, m Machine, check func(*v1.HostedCluster) error) (refusal string, err error) {
	hc := &v1.HostedCluster{}
	err = live.Get(ctx, client.ObjectKey{Name: m.Cluster}, hc)
	if absent(err) {
		return "There is no HostedCluster " + m.Cluster + " to ask what its nodes may use", nil
	}
	if err != nil {
		return "", fmt.Errorf("read what the cluster allows its nodes: %w", err)
	}
	if err := check(hc); err != nil {
		return err.Error(), nil
	}
	return "", nil
}
