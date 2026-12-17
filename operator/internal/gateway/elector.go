package gateway

import (
	"context"
	"sync/atomic"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
	"k8s.io/klog/v2"

	cloisterv1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// elector campaigns for the Lease whose holder renews the certificate, again after each loss. Every replica serves,
// whoever holds it.
type elector struct {
	cfg     leaderelection.LeaderElectionConfig
	current atomic.Pointer[leaderelection.LeaderElector]
}

func electionConfig(kube kubernetes.Interface, namespace, podName string, started func(context.Context)) leaderelection.LeaderElectionConfig {
	return leaderelection.LeaderElectionConfig{
		Lock: &resourcelock.LeaseLock{
			LeaseMeta:  metav1.ObjectMeta{Name: LeaseName, Namespace: namespace},
			Client:     kube.CoordinationV1(),
			LockConfig: resourcelock.ResourceLockConfig{Identity: podName + "_" + string(uuid.NewUUID())},
			Labels:     map[string]string{cloisterv1.LabelManaged: cloisterv1.ManagedBy},
		},
		LeaseDuration:   30 * time.Second,
		RenewDeadline:   20 * time.Second,
		RetryPeriod:     5 * time.Second,
		ReleaseOnCancel: true,
		Name:            LeaseName,
		Callbacks: leaderelection.LeaderCallbacks{
			OnStartedLeading: started,
			OnStoppedLeading: func() { klog.InfoS("Not holding the gateway's Lease", "lease", klog.KRef(namespace, LeaseName)) },
		},
	}
}

// IsLeader reports whether this pod holds the Lease.
func (e *elector) IsLeader() bool {
	le := e.current.Load()
	return le != nil && le.IsLeader()
}

func (e *elector) run(ctx context.Context) {
	for ctx.Err() == nil {
		le, err := leaderelection.NewLeaderElector(e.cfg)
		if err != nil {
			klog.ErrorS(err, "Leader election")
			return
		}
		e.current.Store(le)
		le.Run(ctx)
	}
}
