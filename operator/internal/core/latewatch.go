package core

import (
	"context"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

// lateWatches adds watches on kinds of the engine once the cluster serves them. A plain watch on a kind that is not
// there stops the whole controller, and then nobody would say what is missing.
type lateWatches struct {
	cache      cache.Cache
	client     client.Client
	controller controller.Controller
	handler    handler.EventHandler
	kinds      map[schema.GroupVersionKind]bool
}

func lateKinds(gvks ...schema.GroupVersionKind) map[schema.GroupVersionKind]bool {
	out := map[schema.GroupVersionKind]bool{}
	for _, g := range gvks {
		out[g] = false
	}
	return out
}

// Start runs until every kind is watched.
func (l *lateWatches) Start(ctx context.Context) error {
	for {
		left := 0
		for gvk, watched := range l.kinds {
			if watched {
				continue
			}
			if !serves(l.client, gvk) {
				left++
				continue
			}
			u := &unstructured.Unstructured{}
			u.SetGroupVersionKind(gvk)
			if err := l.controller.Watch(source.Kind[client.Object](l.cache, u, l.handler)); err != nil {
				log.FromContext(ctx).Error(err, "watch a kind of the engine; trying again", "kind", gvk.Kind)
				left++
				continue
			}
			l.kinds[gvk] = true
		}
		if left == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(30 * time.Second):
		}
	}
}
