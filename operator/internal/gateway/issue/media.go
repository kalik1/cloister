package issue

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/api"
	bootmedia "github.com/kalik1/cloister/operator/internal/metal/media"
	"github.com/kalik1/cloister/operator/internal/metal/netboot"
	"github.com/kalik1/cloister/operator/internal/metal/signedurl"
)

// Media signs the links to a BootMedia's ISO and iPXE script. The right to enrol machines is given out here and
// nowhere else: the media's status shows a plain address, which the boot server refuses. The boot server checks the
// link, and the media again, at each request.
func Media(ctx context.Context, reader client.Reader, namespace, name string, now time.Time) (*api.DownloadResponse, error) {
	media := &cloisterv1.BootMedia{}
	err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: name}, media)
	switch {
	case apierrors.IsNotFound(err):
		return nil, apierrors.NewNotFound(schema.GroupResource{Group: cloisterv1.GroupVersion.Group, Resource: "bootmedia"}, name)
	case err != nil:
		klog.ErrorS(err, "Reading a BootMedia", "media", name)
		return nil, apierrors.NewServiceUnavailable(fmt.Sprintf("the boot media %s could not be read; try again", name))
	}
	end := media.Status.ExpiresAt
	if end != nil && !now.Before(end.Time) {
		return nil, conflict(name, "it has expired: make a new one")
	}
	if media.Spec.Revoked {
		return nil, conflict(name, "it was revoked: make a new one")
	}
	if media.Status.Phase != "Ready" || end == nil {
		reason := media.Status.Message
		if reason == "" {
			reason = "it is being prepared"
		}
		return nil, conflict(name, reason)
	}

	config := &cloisterv1.CloisterConfig{}
	if err := reader.Get(ctx, types.NamespacedName{Name: cloisterv1.ConfigName}, config); err != nil && !apierrors.IsNotFound(err) {
		klog.ErrorS(err, "Reading the CloisterConfig")
		return nil, apierrors.NewServiceUnavailable("Cloister's settings could not be read; try again")
	}
	secret := &corev1.Secret{}
	err = reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: signedurl.SecretName}, secret)
	if err != nil && !apierrors.IsNotFound(err) {
		klog.ErrorS(err, "Reading the boot server's signing key", "secret", signedurl.SecretName)
		return nil, apierrors.NewServiceUnavailable("the boot server's signing key could not be read; try again")
	}
	if err != nil || config.Status.BootURL == "" {
		return nil, apierrors.NewServiceUnavailable("the boot server is not running: turn on bare metal in Cloister's settings, and wait until it is ready")
	}
	expires := now.Add(signedurl.DefaultLifetime)
	if end.Time.Before(expires) {
		expires = end.Time
	}
	key := secret.Data[signedurl.SecretKey]
	iso, err := signedurl.ISOURL(key, config.Status.BootURL, name, expires)
	if err != nil {
		return nil, signingFailed(name, err)
	}
	resp := &api.DownloadResponse{ISOURL: iso, ExpiresAt: metav1.NewTime(expires.UTC().Truncate(time.Second))}
	if media.Status.PXEURL != "" {
		// The status has the whole address of this media's script; signing starts from the boot server's.
		base, ok := strings.CutSuffix(media.Status.PXEURL, signedurl.IPXEPath(name))
		if !ok {
			return nil, signingFailed(name, fmt.Errorf("status.pxeURL of the BootMedia does not end in %s", signedurl.IPXEPath(name)))
		}
		if resp.IPXEURL, err = signedurl.IPXEURL(key, base, name, end.Time); err != nil {
			return nil, signingFailed(name, err)
		}
		resp.IPXEExpiresAt = &metav1.Time{Time: end.UTC().Truncate(time.Second)}
		folder, err := signedurl.FolderURL(key, base, name, end.Time)
		if err != nil {
			return nil, signingFailed(name, err)
		}
		arch := bootmedia.Architecture(media)
		resp.Network = &api.NetworkStart{
			Folder: folder, Rules: netboot.Rules(arch, folder), FetchFiles: netboot.FetchFiles(arch, folder),
			DnsmasqTFTP: netboot.DnsmasqTFTP(arch), DnsmasqHTTP: netboot.DnsmasqHTTP(arch, folder),
		}
	}
	return resp, nil
}

func signingFailed(name string, err error) error {
	klog.ErrorS(err, "Signing a link to a boot media", "media", name)
	return apierrors.NewServiceUnavailable(fmt.Sprintf("the link could not be signed: %v", err))
}

func conflict(name, reason string) error {
	return apierrors.NewConflict(schema.GroupResource{Group: api.GroupName, Resource: "bootmedia/download"}, name, fmt.Errorf("%s", reason))
}
