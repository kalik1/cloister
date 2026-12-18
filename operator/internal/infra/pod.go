package infra

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// podDriver runs nodes as pods in a user namespace of their own.
type podDriver struct {
	client client.Client
	live   client.Reader
}

// NewPodDriver is the "pod" driver. live reads without a cache (mgr.GetAPIReader()).
func NewPodDriver(c client.Client, live client.Reader) Driver {
	return &podDriver{client: c, live: live}
}

func podWorkload(m Machine) string { return "Pod/" + m.NodesNamespace + "/" + m.Name }

// Ensure makes the pod once and then only looks at it. A pod that was deleted comes back if its disk is a volume;
// with an emptyDir the node's identity is gone with it, and the machine is lost.
func (d *podDriver) Ensure(ctx context.Context, m Machine) (State, error) {
	p, err := parsePodParameters(m.Parameters)
	if err != nil {
		return State{}, err
	}
	if err := checkName(m); err != nil {
		return State{}, err
	}
	pod := &corev1.Pod{}
	err = d.live.Get(ctx, client.ObjectKey{Namespace: m.NodesNamespace, Name: m.Name}, pod)
	if err == nil {
		st := podState(pod, p.StorageClassName != "")
		st.Workload = podWorkload(m)
		if st.Reason != evicted || p.StorageClassName == "" {
			return st, nil
		}
		// The disk is still there: a new pod goes on with it.
		_, err := remove(ctx, d.client, pod)
		return st, err
	}
	if !apierrors.IsNotFound(err) {
		return State{}, fmt.Errorf("read the node pod: %w", err)
	}
	if ptr.Deref(m.Object.Status.Initialization.Provisioned, false) && p.StorageClassName == "" {
		return State{Lost: true, Reason: "WorkloadGone", Message: "The node pod was deleted, and its disk with it"}, nil
	}
	return d.create(ctx, m, p)
}

func (d *podDriver) create(ctx context.Context, m Machine, p podParameters) (State, error) {
	if p.RuntimeClassName != "" {
		refusal, err := askCluster(ctx, d.live, m, func(hc *v1.HostedCluster) error { return CheckRuntimeClass(hc, p.RuntimeClassName) })
		if err != nil {
			return State{}, err
		}
		if refusal != "" {
			return State{Reason: "RuntimeClassNotAllowed", Message: refusal, RequeueAfter: time.Minute}, nil
		}
	}
	pod, err := buildPod(m, p)
	if err != nil {
		return State{}, err
	}
	stored, err := d.nodeSecret(ctx, m)
	if err != nil {
		return State{}, err
	}
	if stored == nil {
		return State{Lost: true, Reason: "BootstrapDataGone", Message: "The node pod is gone, and nothing is left to start it again: Cluster API's bootstrap data and the node's own copy are both deleted"}, nil
	}
	// The pod is managed, and this is how Kubernetes is told: without a controller `kubectl drain` wants --force. An
	// owner must be in the pod's namespace, where the CloisterMachine is not. The Secret is made and deleted with the
	// node, and a pod without it could not start again. The volume does not get this owner: it must outlive a mistake.
	pod.OwnerReferences = controlledBy(stored)
	if p.StorageClassName != "" {
		if _, err := apply(ctx, d.client, buildClaim(m, p)); err != nil {
			return State{}, err
		}
	}
	// Ask first, without making it: an API server that does not know hostUsers drops it in silence, and the pod would
	// run as root of the host.
	answer, err := apply(ctx, d.client, pod, client.DryRunAll)
	if err != nil {
		return refused(err)
	}
	if kept, found := answer.Object["spec"].(map[string]any)["hostUsers"]; !found || kept != false {
		return State{Failed: true, Reason: "NoUserNamespaces", Message: "This cluster does not support user namespaces (hostUsers: false), and node pods do not run without them. Use virtual machines"}, nil
	}
	if _, err := apply(ctx, d.client, pod); err != nil {
		return refused(err)
	}
	return State{Workload: podWorkload(m), Reason: "Creating", Message: "The node pod was made"}, nil
}

// nodeSecret writes the node's copy of its bootstrap data and returns it as the API server stored it.
//
// A machine that ran already may come without bootstrap data, when Cluster API's Secret is gone. Its pod has to come
// back all the same after an eviction, and the copy that is there serves: the node has joined, so it only starts
// again. nil means that this copy is gone too.
func (d *podDriver) nodeSecret(ctx context.Context, m Machine) (client.Object, error) {
	if m.Bootstrap == nil {
		if !ptr.Deref(m.Object.Status.Initialization.Provisioned, false) {
			return nil, invalidf("the machine has no bootstrap data to start a node pod with")
		}
		have := &corev1.Secret{}
		err := d.live.Get(ctx, client.ObjectKey{Namespace: m.NodesNamespace, Name: secretName(m)}, have)
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read the node's bootstrap data: %w", err)
		}
		return have, nil
	}
	data, err := podBootstrap(m)
	if err != nil {
		return nil, err
	}
	secret, err := bootstrapSecret(m, roleNodePod, data)
	if err != nil {
		return nil, err
	}
	return apply(ctx, d.client, secret)
}

// refused turns an admission answer (Pod Security, a quota) into a state: the namespace may change, so it is tried
// again, but the person has to read why.
func refused(err error) (State, error) {
	if apierrors.IsForbidden(err) || apierrors.IsInvalid(err) {
		return State{Reason: "Refused", Message: "This cluster refuses the node pod: " + err.Error(), RequeueAfter: 30 * time.Second}, nil
	}
	return State{}, err
}

// Delete removes the pod, its bootstrap data and its volume.
func (d *podDriver) Delete(ctx context.Context, m Machine) (bool, error) {
	meta := metav1.ObjectMeta{Namespace: m.NodesNamespace, Name: m.Name}
	done := true
	for _, obj := range []client.Object{
		&corev1.Pod{ObjectMeta: meta},
		&corev1.PersistentVolumeClaim{ObjectMeta: meta},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: m.NodesNamespace, Name: secretName(m)}},
	} {
		gone, err := remove(ctx, d.client, obj)
		if err != nil {
			return false, err
		}
		done = done && gone
	}
	return done, nil
}

const evicted = "Ended"

// podState reads a node pod. keeps says whether the node's disk outlives the pod.
func podState(pod *corev1.Pod, keeps bool) State {
	switch pod.Status.Phase {
	case corev1.PodFailed, corev1.PodSucceeded:
		st := State{Reason: evicted, Message: "The node pod ended: " + firstOf(pod.Status.Message, pod.Status.Reason, "no reason is given")}
		if keeps {
			st.Message += ". A new one takes over its disk"
		} else {
			st.Lost = true
			st.Message += ". Its disk is gone"
		}
		return st
	case corev1.PodRunning:
		if why := containerTrouble(pod.Status.ContainerStatuses); why != "" {
			return State{Reason: "NotRunning", Message: why}
		}
		var ips []string
		for _, ip := range pod.Status.PodIPs {
			ips = append(ips, ip.IP)
		}
		st := State{Provisioned: true, Addresses: addresses(pod.Name, ips), Message: "The node pod runs on " + pod.Spec.NodeName}
		if len(st.Addresses) == 0 {
			return State{Reason: "WaitingForAddress", Message: "The node pod runs and has no address yet"}
		}
		return st
	}
	why := containerTrouble(pod.Status.InitContainerStatuses)
	if why == "" {
		why = containerTrouble(pod.Status.ContainerStatuses)
	}
	for _, c := range pod.Status.Conditions {
		if why == "" && c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse {
			why = "No host takes the node pod: " + c.Message
		}
	}
	if why == "" {
		why = "The node pod is starting"
	}
	return State{Reason: "Starting", Message: why}
}

// containerTrouble says what keeps a container from running. The init script leaves its reason as the termination
// message.
func containerTrouble(all []corev1.ContainerStatus) string {
	for _, c := range all {
		if t := c.State.Terminated; t != nil && t.ExitCode != 0 {
			return fmt.Sprintf("The container %s stopped with status %d: %s", c.Name, t.ExitCode, firstOf(strings.TrimSpace(t.Message), t.Reason, "no reason is given"))
		}
		w := c.State.Waiting
		if w == nil || w.Reason == "PodInitializing" || w.Reason == "ContainerCreating" {
			continue
		}
		text := firstOf(w.Message, w.Reason)
		if last := c.LastTerminationState.Terminated; last != nil && last.Message != "" {
			text = strings.TrimSpace(last.Message)
		}
		return fmt.Sprintf("The container %s does not start (%s): %s", c.Name, w.Reason, text)
	}
	return ""
}

func firstOf(all ...string) string {
	for _, s := range all {
		if s != "" {
			return s
		}
	}
	return ""
}
