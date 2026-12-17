package issue

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/api"
)

//go:embed join.sh
var joinScript string

var kubernetesVersion = regexp.MustCompile(`^v(1\.[0-9]{1,3})\.[0-9]{1,3}$`)

// JoinToken makes a kubeadm bootstrap token in the hosted cluster, and the command and the script that use it. The
// hosted cluster deletes the token when it ends. tokenID is the token's public half, for the audit log.
func JoinToken(ctx context.Context, hostedCluster kubernetes.Interface, hc *cloisterv1.HostedCluster, caCertPEM []byte, userName string, req api.JoinTokenRequest, now time.Time) (resp *api.JoinTokenResponse, tokenID string, err error) {
	ttl, err := lifetime(req.TTLSeconds, api.DefaultJoinTokenTTL, api.MinJoinTokenTTL, api.MaxJoinTokenTTL)
	if err != nil {
		return nil, "", err
	}
	// Everything that can be wrong is checked before the token exists.
	server, err := endpoint(hc)
	if err != nil {
		return nil, "", err
	}
	version := hc.Status.Version
	if version == "" {
		version = hc.Spec.KubernetesVersion
	}
	minor := kubernetesVersion.FindStringSubmatch(version)
	if minor == nil {
		return nil, "", apierrors.NewServiceUnavailable(fmt.Sprintf("the version of %s is not known yet: wait until it is ready", hc.Name))
	}
	caHash, err := publicKeyHash(caCertPEM)
	if err != nil {
		return nil, "", apierrors.NewServiceUnavailable(fmt.Sprintf("no join command could be made for %s: %v", hc.Name, err))
	}

	id, secret, err := newToken()
	if err != nil {
		return nil, "", apierrors.NewInternalError(err)
	}
	expires := now.Add(ttl).UTC().Truncate(time.Second)
	_, err = hostedCluster.CoreV1().Secrets(metav1.NamespaceSystem).Create(ctx, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "bootstrap-token-" + id,
			Labels: map[string]string{cloisterv1.LabelManaged: cloisterv1.ManagedBy},
		},
		Type: corev1.SecretTypeBootstrapToken,
		StringData: map[string]string{
			"token-id": id, "token-secret": secret,
			"expiration":                     expires.Format(time.RFC3339),
			"description":                    "Made by Cloister for " + userName,
			"usage-bootstrap-authentication": "true",
			// The controller manager signs cluster-info with it, which is how the machine knows the API server.
			"usage-bootstrap-signing": "true",
			"auth-extra-groups":       "system:bootstrappers:kubeadm:default-node-token",
		},
	}, metav1.CreateOptions{})
	if err != nil {
		klog.ErrorS(err, "Creating a join token", "cluster", hc.Name)
		return nil, "", apierrors.NewServiceUnavailable(fmt.Sprintf("the token could not be created in %s: check that its control plane runs, then try again", hc.Name))
	}

	token := id + "." + secret
	// Every value was checked or made above, and has no character that a shell reads.
	script := strings.NewReplacer(
		"@CLUSTER@", hc.Name, "@ENDPOINT@", server, "@TOKEN@", token, "@CA_HASH@", caHash,
		"@VERSION@", strings.TrimPrefix(version, "v"), "@MINOR@", minor[1], "@EXPIRES@", expires.Format(time.RFC3339),
	).Replace(joinScript)
	return &api.JoinTokenResponse{
		Command:   fmt.Sprintf("kubeadm join %s --token %s --discovery-token-ca-cert-hash %s", server, token, caHash),
		Script:    script,
		ExpiresAt: metav1.NewTime(expires),
	}, id, nil
}

// publicKeyHash pins the CA as "kubeadm join" wants it.
func publicKeyHash(caCertPEM []byte) (string, error) {
	block, _ := pem.Decode(caCertPEM)
	if block == nil {
		return "", fmt.Errorf("its CA Secret has no certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("its CA certificate cannot be read")
	}
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

func newToken() (id, secret string, err error) {
	if id, err = randomString(6); err != nil {
		return "", "", err
	}
	secret, err = randomString(16)
	return id, secret, err
}

const tokenAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

func randomString(n int) (string, error) {
	out := make([]byte, n)
	for i := range out {
		k, err := rand.Int(rand.Reader, big.NewInt(int64(len(tokenAlphabet))))
		if err != nil {
			return "", err
		}
		out[i] = tokenAlphabet[k.Int64()]
	}
	return string(out), nil
}
