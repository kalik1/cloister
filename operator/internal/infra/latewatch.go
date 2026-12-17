package infra

import (
	"context"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

// lateInterval is how often a kind that is not served yet is looked for again.
const lateInterval = 30 * time.Second

// lateWatch watches a kind of another project from the moment the cluster serves it. An ordinary watch on a kind that
// is not there stops the whole process after two minutes: Cluster API may come after Cloister, and KubeVirt never.
type lateWatch struct {
	mgr        ctrl.Manager
	controller controller.Controller
	object     client.Object
	wake       handler.MapFunc
}

// watchLate adds watches that wait for their kind.
func watchLate(mgr ctrl.Manager, c controller.Controller, watches map[client.Object]handler.MapFunc) error {
	for obj, wake := range watches {
		if err := mgr.Add(&lateWatch{mgr: mgr, controller: c, object: obj, wake: wake}); err != nil {
			return err
		}
	}
	return nil
}

// NeedLeaderElection: only the process that runs the controllers has a use for the watch.
func (l *lateWatch) NeedLeaderElection() bool { return true }

// Start returns once the kind is watched.
func (l *lateWatch) Start(ctx context.Context) error {
	gvk := l.object.GetObjectKind().GroupVersionKind()
	for {
		_, err := l.mgr.GetRESTMapper().RESTMapping(gvk.GroupKind(), gvk.Version)
		if err == nil {
			err = l.controller.Watch(source.Kind(l.mgr.GetCache(), l.object, handler.EnqueueRequestsFromMapFunc(l.wake)))
		}
		if err == nil {
			return nil
		}
		if !isNoMatch(err) {
			log.FromContext(ctx).Error(err, "cannot watch a kind yet, trying again", "kind", gvk.String())
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(lateInterval):
		}
	}
}
