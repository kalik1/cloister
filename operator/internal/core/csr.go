package core

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	certificatesv1 "k8s.io/api/certificates/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const nodeUserPrefix = "system:node:"

// approveKubeletCertificates answers the kubelets' requests for a serving certificate. Kubernetes leaves them to
// the installer, because only it knows which addresses a node really has: Cluster API's Machines tell.
func (r *clusterRun) approveKubeletCertificates(ctx context.Context, hosted client.Client) error {
	var machines map[string][]string
	return eachPage(ctx, hosted, &certificatesv1.CertificateSigningRequestList{}, func(page *certificatesv1.CertificateSigningRequestList) error {
		for i := range page.Items {
			csr := &page.Items[i]
			if csr.Spec.SignerName != certificatesv1.KubeletServingSignerName || len(csr.Status.Conditions) > 0 {
				continue
			}
			if machines == nil {
				var err error
				if machines, err = r.machineAddresses(ctx); err != nil {
					return err
				}
			}
			if err := checkKubeletCSR(csr, machines); err != nil {
				// Not denied: the Machine's addresses may arrive a moment later.
				r.waiting = true
				r.event(corev1.EventTypeWarning, "KubeletCertificateRefused", "Approve", "The certificate request of %s is not approved: %s", csr.Spec.Username, err)
				continue
			}
			csr.Status.Conditions = append(csr.Status.Conditions, certificatesv1.CertificateSigningRequestCondition{
				Type: certificatesv1.CertificateApproved, Status: corev1.ConditionTrue, Reason: "CloisterMachine",
				Message: "The names and addresses are those of the Machine",
			})
			if err := hosted.SubResource("approval").Update(ctx, csr); err != nil {
				return fmt.Errorf("approve %s: %w", csr.Name, err)
			}
		}
		return nil
	})
}

// machineAddresses are, for every node name, what the node may call itself.
func (r *clusterRun) machineAddresses(ctx context.Context) (map[string][]string, error) {
	l := newList(gvkMachine)
	if err := r.List(ctx, l, client.InNamespace(r.cpNS())); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, m := range l.Items {
		name, addrs := machineNode(&m)
		out[name] = append(addrs, name)
	}
	return out, nil
}

// machineNode finds the node's name and addresses. Before the node has joined, its name is the Machine's
// infrastructure object's; a physical machine gives its own name as Hostname.
func machineNode(m *unstructured.Unstructured) (string, []string) {
	name, _, _ := unstructured.NestedString(m.Object, "status", "nodeRef", "name")
	list, _, _ := unstructured.NestedSlice(m.Object, "status", "addresses")
	var addrs []string
	host := ""
	for _, a := range list {
		entry, _ := a.(map[string]any)
		kind, _ := entry["type"].(string)
		address, _ := entry["address"].(string)
		if address == "" {
			continue
		}
		addrs = append(addrs, address)
		if kind == "Hostname" && host == "" {
			host = address
		}
	}
	infra, _, _ := unstructured.NestedString(m.Object, "spec", "infrastructureRef", "name")
	return firstOf(name, host, infra), addrs
}

// checkKubeletCSR holds a request to the rules of the kubelet-serving signer, and to the Machine's addresses.
func checkKubeletCSR(csr *certificatesv1.CertificateSigningRequest, machines map[string][]string) error {
	node, ok := strings.CutPrefix(csr.Spec.Username, nodeUserPrefix)
	if !ok || !slices.Contains(csr.Spec.Groups, "system:nodes") {
		return errors.New("it does not come from a node")
	}
	allowed, ok := machines[node]
	if !ok {
		return fmt.Errorf("no Machine runs the node %s", node)
	}
	block, _ := pem.Decode(csr.Spec.Request)
	if block == nil || block.Type != "CERTIFICATE REQUEST" {
		return errors.New("it holds no certificate request")
	}
	req, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return err
	}
	if err := req.CheckSignature(); err != nil {
		return err
	}
	if req.Subject.CommonName != csr.Spec.Username || !slices.Equal(req.Subject.Organization, []string{"system:nodes"}) {
		return errors.New("its subject is not the node")
	}
	if len(req.EmailAddresses)+len(req.URIs) > 0 || len(req.DNSNames)+len(req.IPAddresses) == 0 {
		return errors.New("it must ask for host names and addresses, and nothing else")
	}
	for _, u := range csr.Spec.Usages {
		if !slices.Contains([]certificatesv1.KeyUsage{certificatesv1.UsageDigitalSignature, certificatesv1.UsageKeyEncipherment, certificatesv1.UsageServerAuth}, u) {
			return fmt.Errorf("it asks for the usage %q", u)
		}
	}
	for _, n := range req.DNSNames {
		if !slices.Contains(allowed, n) {
			return fmt.Errorf("the name %s is not the Machine's", n)
		}
	}
	for _, ip := range req.IPAddresses {
		a, ok := netip.AddrFromSlice(ip)
		if !ok || !slices.Contains(allowed, a.Unmap().String()) {
			return fmt.Errorf("the address %s is not the Machine's", ip)
		}
	}
	return nil
}
