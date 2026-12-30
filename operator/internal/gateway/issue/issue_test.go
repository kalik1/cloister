package issue

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math"
	"math/big"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/clientcmd"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/api"
	"github.com/kalik1/cloister/operator/internal/metal/signedurl"
)

var now = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

// newCA makes a CA as kubeadm does: RSA, with a PKCS#1 key.
func newCA(t *testing.T, notAfter time.Time) (certPEM, keyPEM []byte, cert *x509.Certificate) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "kubernetes"}, NotBefore: now.Add(-time.Hour),
		NotAfter: notAfter, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ = x509.ParseCertificate(der)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), cert
}

func demo() *cloisterv1.HostedCluster {
	hc := &cloisterv1.HostedCluster{ObjectMeta: metav1.ObjectMeta{Name: "demo"}}
	hc.Spec.KubernetesVersion = "v1.36.7"
	hc.Status.Endpoint, hc.Status.Version = "https://192.0.2.10:31443", "v1.35.4"
	return hc
}

func TestKubeconfig(t *testing.T) {
	caCert, caKey, ca := newCA(t, now.Add(365*24*time.Hour))
	for _, tc := range []struct {
		req   api.KubeconfigRequest
		group string
		ttl   time.Duration
	}{
		{api.KubeconfigRequest{}, "cloister:viewers", time.Hour},
		{api.KubeconfigRequest{Role: api.RoleViewer, TTLSeconds: 600}, "cloister:viewers", 10 * time.Minute},
		{api.KubeconfigRequest{Role: api.RoleAdmin, TTLSeconds: 30 * 24 * 3600}, "cloister:admins", 30 * 24 * time.Hour},
	} {
		resp, serial, err := Kubeconfig(demo(), caCert, caKey, "system:serviceaccount:a:b", tc.req, now)
		if err != nil {
			t.Fatal(err)
		}
		config, err := clientcmd.RESTConfigFromKubeConfig([]byte(resp.Kubeconfig))
		if err != nil {
			t.Fatal(err)
		}
		if config.Host != "https://192.0.2.10:31443" || string(config.CAData) != string(caCert) {
			t.Errorf("the kubeconfig points at %s, or has another CA", config.Host)
		}
		pair, err := tls.X509KeyPair(config.CertData, config.KeyData)
		if err != nil {
			t.Fatal(err)
		}
		leaf, roots := pair.Leaf, x509.NewCertPool()
		roots.AddCert(ca)
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
			t.Error(err)
		}
		if len(leaf.ExtKeyUsage) != 1 || leaf.IsCA || len(leaf.DNSNames) != 0 || leaf.KeyUsage != x509.KeyUsageDigitalSignature {
			t.Errorf("the certificate is good for more than signing in: %+v", leaf.ExtKeyUsage)
		}
		if leaf.Subject.CommonName != "cloister:system:serviceaccount:a:b" || len(leaf.Subject.Organization) != 1 || leaf.Subject.Organization[0] != tc.group {
			t.Errorf("subject %v", leaf.Subject)
		}
		if !leaf.NotAfter.Equal(now.Add(tc.ttl)) || !resp.ExpiresAt.Time.Equal(leaf.NotAfter) || leaf.SerialNumber.Text(16) != serial {
			t.Errorf("ends %s, says %s, want %s", leaf.NotAfter, resp.ExpiresAt, now.Add(tc.ttl))
		}
		if strings.Contains(resp.Kubeconfig, string(caKey)) {
			t.Error("the kubeconfig holds the CA's key")
		}
	}
}

func TestKubeconfigRefusals(t *testing.T) {
	caCert, caKey, _ := newCA(t, now.Add(365*24*time.Hour))
	endingCert, endingKey, _ := newCA(t, now.Add(5*time.Minute))
	noEndpoint, badEndpoint := demo(), demo()
	noEndpoint.Status.Endpoint = ""
	badEndpoint.Status.Endpoint = "https://a;reboot:6443"
	for _, tc := range []struct {
		name      string
		hc        *cloisterv1.HostedCluster
		cert, key []byte
		user      string
		req       api.KubeconfigRequest
		check     func(error) bool
	}{
		{"a minute", demo(), caCert, caKey, "ann", api.KubeconfigRequest{TTLSeconds: 60}, apierrors.IsBadRequest},
		{"31 days", demo(), caCert, caKey, "ann", api.KubeconfigRequest{TTLSeconds: 31 * 24 * 3600}, apierrors.IsBadRequest},
		{"negative", demo(), caCert, caKey, "ann", api.KubeconfigRequest{TTLSeconds: -1}, apierrors.IsBadRequest},
		{"overflow", demo(), caCert, caKey, "ann", api.KubeconfigRequest{TTLSeconds: math.MaxInt64}, apierrors.IsBadRequest},
		{"unknown role", demo(), caCert, caKey, "ann", api.KubeconfigRequest{Role: "system:masters"}, apierrors.IsBadRequest},
		{"no user", demo(), caCert, caKey, "", api.KubeconfigRequest{}, apierrors.IsBadRequest},
		{"long user", demo(), caCert, caKey, strings.Repeat("a", 513), api.KubeconfigRequest{}, apierrors.IsBadRequest},
		{"no endpoint", noEndpoint, caCert, caKey, "ann", api.KubeconfigRequest{}, apierrors.IsServiceUnavailable},
		{"bad endpoint", badEndpoint, caCert, caKey, "ann", api.KubeconfigRequest{}, apierrors.IsServiceUnavailable},
		{"the CA ends", demo(), endingCert, endingKey, "ann", api.KubeconfigRequest{}, apierrors.IsServiceUnavailable},
		{"keys of two CAs", demo(), caCert, endingKey, "ann", api.KubeconfigRequest{}, apierrors.IsServiceUnavailable},
		{"no CA", demo(), nil, nil, "ann", api.KubeconfigRequest{}, apierrors.IsServiceUnavailable},
	} {
		if _, _, err := Kubeconfig(tc.hc, tc.cert, tc.key, tc.user, tc.req, now); !tc.check(err) {
			t.Errorf("%s: got %v", tc.name, err)
		}
	}
}

func TestKubeconfigNeverOutlivesTheCA(t *testing.T) {
	end := now.Add(2 * time.Hour)
	caCert, caKey, _ := newCA(t, end)
	resp, _, err := Kubeconfig(demo(), caCert, caKey, "ann", api.KubeconfigRequest{TTLSeconds: 24 * 3600}, now)
	if err != nil || !resp.ExpiresAt.Time.Equal(end) {
		t.Errorf("got %v, %v; want the CA's end %s", resp, err, end)
	}
}

func TestJoinToken(t *testing.T) {
	caCert, _, _ := newCA(t, now.Add(365*24*time.Hour))
	cs := fake.NewClientset()
	resp, id, err := JoinToken(context.Background(), cs, demo(), caCert, "ann", api.JoinTokenRequest{TTLSeconds: 7200}, now)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`^kubeadm join 192\.0\.2\.10:31443 --token (([a-z0-9]{6})\.([a-z0-9]{16})) --discovery-token-ca-cert-hash sha256:[0-9a-f]{64}$`).FindStringSubmatch(resp.Command)
	if m == nil || m[2] != id {
		t.Fatalf("the command is not the expected one (token id %s)", id)
	}
	secret, err := cs.CoreV1().Secrets("kube-system").Get(context.Background(), "bootstrap-token-"+id, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := now.Add(2 * time.Hour).Format(time.RFC3339)
	if secret.Type != corev1.SecretTypeBootstrapToken || secret.StringData["token-secret"] != m[3] || secret.StringData["expiration"] != want ||
		secret.StringData["auth-extra-groups"] != "system:bootstrappers:kubeadm:default-node-token" {
		t.Error("the token's Secret is not what kubeadm makes")
	}
	if strings.Contains(id, m[3]) || !resp.ExpiresAt.Time.Equal(now.Add(2*time.Hour)) {
		t.Error("wrong id or end")
	}

	// The running version counts, not the wanted one.
	for _, line := range []string{"KUBERNETES_VERSION='1.35.4'", "KUBERNETES_MINOR='1.35'", "TOKEN='" + m[1] + "'", "ENDPOINT='192.0.2.10:31443'"} {
		if !strings.Contains(resp.Script, line+"\n") {
			t.Errorf("the script misses its line for %s", strings.SplitN(line, "=", 2)[0])
		}
	}
	if left := regexp.MustCompile(`@[A-Z_]+@`).FindString(resp.Script); left != "" {
		t.Errorf("the script still has %s", left)
	}
	checkBash(t, resp.Script)
}

func checkBash(t *testing.T, script string) {
	t.Helper()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash here")
	}
	file := filepath.Join(t.TempDir(), "join.sh")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(bash, "-n", file).CombinedOutput(); err != nil {
		t.Errorf("the script is not valid: %s", out)
	}
}

func TestJoinTokenRefusals(t *testing.T) {
	caCert, _, _ := newCA(t, now.Add(365*24*time.Hour))
	noVersion := demo()
	noVersion.Status.Version, noVersion.Spec.KubernetesVersion = "", "v1.36.7'; reboot"
	for _, tc := range []struct {
		name string
		hc   *cloisterv1.HostedCluster
		ca   []byte
		ttl  int64
	}{
		{"two days", demo(), caCert, 48 * 3600},
		{"a second", demo(), caCert, 1},
		{"bad version", noVersion, caCert, 0},
		{"no CA", demo(), nil, 0},
	} {
		cs := fake.NewClientset()
		if _, _, err := JoinToken(context.Background(), cs, tc.hc, tc.ca, "ann", api.JoinTokenRequest{TTLSeconds: tc.ttl}, now); err == nil {
			t.Errorf("%s: passed", tc.name)
		}
		if len(cs.Actions()) != 0 {
			t.Errorf("%s: a token was left behind", tc.name)
		}
	}
}

func TestMedia(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	end := func(d time.Duration) *metav1.Time { return &metav1.Time{Time: now.Add(d)} }
	for _, tc := range []struct {
		name    string
		change  func(*cloisterv1.BootMedia, *cloisterv1.CloisterConfig, *corev1.Secret)
		expires time.Time
		check   func(error) bool
	}{
		{"ready", func(*cloisterv1.BootMedia, *cloisterv1.CloisterConfig, *corev1.Secret) {}, now.Add(10 * time.Minute), nil},
		{"ends before the link would", func(m *cloisterv1.BootMedia, _ *cloisterv1.CloisterConfig, _ *corev1.Secret) {
			m.Status.ExpiresAt = end(time.Minute)
		}, now.Add(time.Minute), nil},
		{"expired", func(m *cloisterv1.BootMedia, _ *cloisterv1.CloisterConfig, _ *corev1.Secret) {
			m.Status.ExpiresAt = end(0)
		}, time.Time{}, apierrors.IsConflict},
		{"revoked", func(m *cloisterv1.BootMedia, _ *cloisterv1.CloisterConfig, _ *corev1.Secret) { m.Spec.Revoked = true }, time.Time{}, apierrors.IsConflict},
		{"preparing", func(m *cloisterv1.BootMedia, _ *cloisterv1.CloisterConfig, _ *corev1.Secret) {
			m.Status.Phase = "Preparing"
		}, time.Time{}, apierrors.IsConflict},
		{"no boot server", func(_ *cloisterv1.BootMedia, c *cloisterv1.CloisterConfig, _ *corev1.Secret) { c.Status.BootURL = "" }, time.Time{}, apierrors.IsServiceUnavailable},
		{"no end yet", func(m *cloisterv1.BootMedia, _ *cloisterv1.CloisterConfig, _ *corev1.Secret) {
			m.Status.ExpiresAt = nil
		}, time.Time{}, apierrors.IsConflict},
		{"no plain HTTP port", func(m *cloisterv1.BootMedia, _ *cloisterv1.CloisterConfig, _ *corev1.Secret) { m.Status.PXEURL = "" }, now.Add(10 * time.Minute), nil},
		{"another media's iPXE address", func(m *cloisterv1.BootMedia, _ *cloisterv1.CloisterConfig, _ *corev1.Secret) {
			m.Status.PXEURL = "http://192.0.2.1:30080" + signedurl.IPXEPath("other")
		}, time.Time{}, apierrors.IsServiceUnavailable},
		{"no signing key", func(_ *cloisterv1.BootMedia, _ *cloisterv1.CloisterConfig, s *corev1.Secret) { s.Name = "other" }, time.Time{}, apierrors.IsServiceUnavailable},
		{"short signing key", func(_ *cloisterv1.BootMedia, _ *cloisterv1.CloisterConfig, s *corev1.Secret) { s.Data = nil }, time.Time{}, apierrors.IsServiceUnavailable},
		{"no such media", func(m *cloisterv1.BootMedia, _ *cloisterv1.CloisterConfig, _ *corev1.Secret) { m.Name = "other" }, time.Time{}, apierrors.IsNotFound},
	} {
		media := &cloisterv1.BootMedia{ObjectMeta: metav1.ObjectMeta{Name: "rack", Namespace: "cloister-system"}}
		media.Status.Phase, media.Status.PXEURL, media.Status.ExpiresAt = "Ready", "http://192.0.2.1:30080"+signedurl.IPXEPath("rack"), end(time.Hour)
		config := &cloisterv1.CloisterConfig{ObjectMeta: metav1.ObjectMeta{Name: "cloister"}}
		config.Status.BootURL = "https://192.0.2.1:30443"
		secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: signedurl.SecretName, Namespace: "cloister-system"}, Data: map[string][]byte{signedurl.SecretKey: key}}
		tc.change(media, config, secret)
		scheme := runtime.NewScheme()
		_, _ = corev1.AddToScheme(scheme), cloisterv1.AddToScheme(scheme)
		reader := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(media, config, secret).Build()

		resp, err := Media(context.Background(), reader, "cloister-system", "rack", now)
		if tc.check != nil {
			if !tc.check(err) {
				t.Errorf("%s: got %v", tc.name, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if !strings.HasPrefix(resp.ISOURL, "https://192.0.2.1:30443/media/rack.iso?") || !resp.ExpiresAt.Time.Equal(tc.expires) {
			t.Errorf("%s: wrong answer, ends %s", tc.name, resp.ExpiresAt)
		}
		if media.Status.PXEURL == "" {
			if resp.IPXEURL != "" || resp.IPXEExpiresAt != nil || resp.Network != nil {
				t.Errorf("%s: there is an iPXE link", tc.name)
			}
			continue
		}
		// The iPXE link is signed too, and ends with the media.
		ipxe, err := url.Parse(resp.IPXEURL)
		if err != nil || ipxe.Host != "192.0.2.1:30080" || !resp.IPXEExpiresAt.Time.Equal(media.Status.ExpiresAt.Time) {
			t.Errorf("%s: wrong iPXE link: %v, ends %s", tc.name, err, resp.IPXEExpiresAt)
			continue
		}
		// The values for the DHCP server carry the address of this media's folder, which ends with the media too.
		n := resp.Network
		pass, ok := strings.CutPrefix(n.Folder, "http://192.0.2.1:30080/pxe/rack/")
		if err := signedurl.VerifyFolder(key, "rack", strings.TrimSuffix(pass, "/"), media.Status.ExpiresAt.Add(-time.Second)); !ok || err != nil {
			t.Errorf("%s: the folder %s: %v", tc.name, n.Folder, err)
		}
		if err := signedurl.VerifyFolder(key, "rack", strings.TrimSuffix(pass, "/"), media.Status.ExpiresAt.Time); !errors.Is(err, signedurl.ErrExpired) {
			t.Errorf("%s: the folder outlives the media: %v", tc.name, err)
		}
		if len(n.Rules) != 4 || n.Rules[3].BootFile != n.Folder+"ipxe-shim.efi" || !strings.Contains(n.FetchFiles, n.Folder+"{") ||
			!strings.Contains(n.DnsmasqHTTP, n.Folder) || !strings.Contains(n.DnsmasqTFTP, "tag:bios") {
			t.Errorf("%s: the values for the DHCP server: %+v", tc.name, n)
		}
		for at, want := range map[time.Time]error{media.Status.ExpiresAt.Add(-time.Second): nil, media.Status.ExpiresAt.Time: signedurl.ErrExpired} {
			if err := signedurl.Verify(key, ipxe.Path, ipxe.Query(), at); !errors.Is(err, want) {
				t.Errorf("%s: the iPXE link at %s: %v", tc.name, at, err)
			}
		}
	}
}
