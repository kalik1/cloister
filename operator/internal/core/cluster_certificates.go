package core

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// kamajiRenewBefore is when Kamaji makes a certificate again: its --certificate-expiration-deadline.
const kamajiRenewBefore = 24 * time.Hour

// certificateSource says where a certificate is and who renews it.
type certificateSource struct {
	Name, Secret, Key string
	RenewBefore       time.Duration
	Message           string
}

func certificateSources(cluster string) []certificateSource {
	cp := tcpName(cluster)
	return []certificateSource{
		{"cluster-ca", cp + "-ca", "ca.crt", kamajiRenewBefore, "Kamaji then makes a new CA: every node must be replaced, and every kubeconfig handed out again. Plan it before that day"},
		{"apiserver", cp + "-api-server-certificate", "apiserver.crt", kamajiRenewBefore, ""},
		{"apiserver-kubelet-client", cp + "-api-server-kubelet-client-certificate", "apiserver-kubelet-client.crt", kamajiRenewBefore, ""},
		{"front-proxy-client", cp + "-front-proxy-client-certificate", "front-proxy-client.crt", kamajiRenewBefore, ""},
		{"konnectivity", cp + "-konnectivity-certificate", corev1.TLSCertKey, kamajiRenewBefore, ""},
		{"etcd-ca", etcdCASecret(cluster), corev1.TLSCertKey, caRenewBefore, ""},
		{"etcd-server", etcdServerSecret(cluster), corev1.TLSCertKey, leafRenewBefore, ""},
		{"etcd-peer", etcdPeerSecret(cluster), corev1.TLSCertKey, leafRenewBefore, ""},
		{"etcd-client", etcdClientSecret(cluster), corev1.TLSCertKey, leafRenewBefore, ""},
	}
}

// reportCertificates puts the dates in the status, and nothing else of the Secrets.
func (r *clusterRun) reportCertificates(ctx context.Context) error {
	var out []v1.CertificateStatus
	for _, src := range certificateSources(r.hc.Name) {
		s := &corev1.Secret{}
		err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: src.Secret}, s)
		if absent(err) {
			continue
		}
		if err != nil {
			return err
		}
		end, err := notAfter(s.Data[src.Key])
		if err != nil {
			// Being written, or of a Kamaji that names its keys otherwise: no date is better than a wrong one.
			continue
		}
		renews := metav1.NewTime(end.Add(-src.RenewBefore))
		out = append(out, v1.CertificateStatus{Name: src.Name, NotAfter: metav1.NewTime(end), RenewsAt: &renews, Message: src.Message})
	}
	r.hc.Status.Certificates = out
	return nil
}

func notAfter(raw []byte) (time.Time, error) {
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return time.Time{}, errors.New("not a certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}, err
	}
	return cert.NotAfter, nil
}
