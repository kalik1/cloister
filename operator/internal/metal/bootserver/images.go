package bootserver

import (
	"context"
	"fmt"
	"time"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/imagecache"
	"github.com/kalik1/cloister/operator/internal/metal/isoeditor"
	"github.com/kalik1/cloister/operator/internal/metal/liveconfig"
	"github.com/kalik1/cloister/operator/internal/metal/media"
	"github.com/kalik1/cloister/operator/internal/metal/signedurl"
)

// statusOwner is the field owner of what the boot server writes in BootMedia.status. The controller owns the rest.
const statusOwner = "cloister-boot"

// keepImages downloads the base image for the architectures somebody has a media for, and tells each BootMedia
// whether it can be used.
func (s *server) keepImages(ctx context.Context) {
	for {
		if live := s.live.Load(); live != nil {
			if err := s.syncImages(ctx, live); err != nil && ctx.Err() == nil {
				s.Log.Error("boot media", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}

func (s *server) syncImages(ctx context.Context, live *settings) error {
	list := &v1alpha1.BootMediaList{}
	if err := s.Client.List(ctx, list, client.InNamespace(s.Namespace)); err != nil {
		return err
	}
	byArch := map[string][]*v1alpha1.BootMedia{}
	for i := range list.Items {
		m := &list.Items[i]
		if !media.Revoked(m) && s.now().Before(media.ExpiresAt(m, live.lifetimeHours)) {
			byArch[media.Architecture(m)] = append(byArch[media.Architecture(m)], m)
		}
	}
	for arch, all := range byArch {
		failed := s.cache.Ensure(ctx, live.stream, arch, func(percent int32) {
			// One write for each 5%: the console reads it, nobody needs more.
			if percent%5 != 0 {
				return
			}
			for _, m := range all {
				if _, has := s.cache.Current(arch); has {
					return // a newer image replaces one that works: nothing to wait for
				}
				s.tell(ctx, live, m, nil, percent, metav1.Condition{Status: metav1.ConditionFalse, Reason: media.ReasonDownloading,
					Message: fmt.Sprintf("Downloading Fedora CoreOS: %d%%.", percent)})
			}
		})
		base, has := s.cache.Current(arch)
		for _, m := range all {
			switch {
			case has:
				s.tell(ctx, live, m, &base, 100, s.check(live, m, base))
			case failed != nil:
				s.tell(ctx, live, m, nil, m.Status.DownloadProgress, metav1.Condition{
					Status: metav1.ConditionFalse, Reason: media.ReasonDownloadFailed, Message: failed.Error() + ". Cloister tries again."})
			}
		}
		if failed != nil {
			s.Log.Error("Fedora CoreOS image", "architecture", arch, "error", failed)
		}
	}
	return nil
}

// check makes the media once, so that a wrong setting shows here and not at the download.
func (s *server) check(live *settings, m *v1alpha1.BootMedia, base imagecache.Base) metav1.Condition {
	no := func(reason string, err error) metav1.Condition {
		return metav1.Condition{Status: metav1.ConditionFalse, Reason: reason, Message: err.Error()}
	}
	if _, err := s.agents.sum(media.GoArchitecture(media.Architecture(m))); err != nil {
		return no(media.ReasonNoAgent, err)
	}
	config, err := liveconfig.Render(liveconfig.Options{BootURL: live.urls.HTTPS, CA: live.ca, Token: "check", Media: m})
	if err != nil {
		return no(media.ReasonInvalid, err)
	}
	f, image, _, err := s.openBase(m)
	if err != nil {
		return no(media.ReasonInvalid, err)
	}
	defer f.Close()
	if err := isoeditor.CheckKernelArguments(m.Spec.KernelArguments); err != nil {
		return no(media.ReasonInvalid, err)
	}
	if _, err := image.Customize(config, m.Spec.KernelArguments); err != nil {
		return no(media.ReasonInvalid, err)
	}
	return metav1.Condition{Status: metav1.ConditionTrue, Reason: media.ReasonReady, Message: "Fedora CoreOS " + base.Version + " is ready."}
}

// tell writes the boot server's part of the status when it changed.
func (s *server) tell(ctx context.Context, live *settings, m *v1alpha1.BootMedia, base *imagecache.Base, percent int32, ready metav1.Condition) {
	next := m.Status.DeepCopy()
	ready.Type, ready.ObservedGeneration = media.ConditionImageReady, m.Generation
	changed := meta.SetStatusCondition(&next.Conditions, ready)
	next.DownloadProgress = percent
	if base != nil {
		next.OSVersion, next.Size = base.Version, base.Size
	}
	next.NetworkStart = s.asked.last(m)
	next.PXEURL = ""
	if live.urls.HTTP != "" {
		// Without a signature: a status is no place for a credential. The gateway signs it for who may download.
		next.PXEURL = live.urls.HTTP + signedurl.IPXEPath(m.Name)
	}
	if !changed && next.DownloadProgress == m.Status.DownloadProgress && next.OSVersion == m.Status.OSVersion &&
		next.Size == m.Status.Size && next.PXEURL == m.Status.PXEURL && equality.Semantic.DeepEqual(next.NetworkStart, m.Status.NetworkStart) {
		return
	}
	condition, err := runtime.DefaultUnstructuredConverter.ToUnstructured(meta.FindStatusCondition(next.Conditions, media.ConditionImageReady))
	if err != nil {
		s.Log.Error("boot media status", "media", m.Name, "error", err)
		return
	}
	status := map[string]any{
		"osVersion": next.OSVersion, "size": next.Size, "downloadProgress": int64(next.DownloadProgress),
		"pxeURL": next.PXEURL, "conditions": []any{condition},
	}
	if n := next.NetworkStart; n != nil {
		status["networkStart"] = map[string]any{"file": n.File, "at": n.At.UTC().Format(time.RFC3339)}
	}
	u := &unstructured.Unstructured{Object: map[string]any{
		"metadata": map[string]any{"name": m.Name, "namespace": m.Namespace}, "status": status,
	}}
	u.SetGroupVersionKind(v1alpha1.GroupVersion.WithKind("BootMedia"))
	if err := s.Client.Status().Patch(ctx, u, client.Apply, client.FieldOwner(statusOwner), client.ForceOwnership); err != nil && ctx.Err() == nil {
		s.Log.Error("boot media status", "media", m.Name, "error", err)
		return
	}
	m.Status = *next
}
