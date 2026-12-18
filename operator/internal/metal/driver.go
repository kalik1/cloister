package metal

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net/netip"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/infra"
	"github.com/kalik1/cloister/operator/internal/metal/hostrecord"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/nodeconfig"
)

const (
	lookAgain = 30 * time.Second
	// giveUpAfter is how long a machine may be silent in the middle of its installation before its node counts as
	// failed. Then Cluster API's health check makes another one.
	giveUpAfter = 10 * time.Minute
)

// driver makes nodes of the machines in the inventory.
type driver struct {
	client client.Client
	// live reads without the cache. A claim that is not in the cache yet would make a machine take a second host.
	live      client.Reader
	namespace string
	now       func() time.Time
}

// NewDriver makes the metal driver. live reads straight from the API server (the manager's GetAPIReader).
func NewDriver(c client.Client, live client.Reader, o Options) infra.Driver {
	o.complete()
	return &driver{client: c, live: live, namespace: o.Namespace, now: time.Now}
}

func claimOf(m infra.Machine) v1alpha1.HostClaim {
	return v1alpha1.HostClaim{Cluster: m.Cluster, Pool: m.Pool, Namespace: m.Object.Namespace, Machine: m.Name}
}

func uses(h *v1alpha1.Host, m infra.Machine) bool {
	c := h.Status.ClaimedBy
	return c != nil && c.Namespace == m.Object.Namespace && c.Machine == m.Name
}

// Ensure claims a host for the machine, leaves the node's configuration for it, and reports how far it is.
func (d *driver) Ensure(ctx context.Context, m infra.Machine) (infra.State, error) {
	p, err := parseParameters(m.Parameters)
	if err != nil {
		return infra.State{Failed: true, Reason: "Invalid", Message: err.Error()}, nil
	}
	hosts := &v1alpha1.HostList{}
	if err := d.live.List(ctx, hosts, client.InNamespace(d.namespace)); err != nil {
		return infra.State{}, fmt.Errorf("list the hosts: %w", err)
	}
	var mine *v1alpha1.Host
	for i := range hosts.Items {
		if uses(&hosts.Items[i], m) {
			mine = &hosts.Items[i]
		}
	}
	if mine == nil {
		if ptr.Deref(m.Object.Status.Initialization.Provisioned, false) {
			return infra.State{Failed: true, Reason: "HostGone", Message: "The machine this node ran on is not in the inventory any more"}, nil
		}
		var state infra.State
		if mine, state, err = d.claim(ctx, m, p, hosts.Items); mine == nil {
			return state, err
		}
	}
	if hoststate.InstallReason(mine) == hoststate.ReasonClaimed {
		if err := d.prepare(ctx, m, p, mine); err != nil {
			return infra.State{}, err
		}
	}
	return d.state(mine), nil
}

// claim takes the best free host. The write carries the version that was read, so two machines never get the same.
func (d *driver) claim(ctx context.Context, m infra.Machine, p parameters, hosts []v1alpha1.Host) (*v1alpha1.Host, infra.State, error) {
	fit, why := pick(hosts, claimOf(m), p, d.now())
	if len(fit) == 0 {
		return nil, infra.State{Reason: "NoFreeHost", Message: why, RequeueAfter: lookAgain}, nil
	}
	h := fit[0]
	// Try the configuration first: a host must not be taken for a node that cannot be made.
	if _, err := render(m, p, h); err != nil {
		return nil, infra.State{Failed: true, Reason: "Invalid", Message: err.Error()}, nil
	}
	hoststate.Claim(h, claimOf(m))
	hoststate.SetPhase(h, d.now())
	err := d.client.Status().Update(ctx, h)
	if apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
		return nil, infra.State{Reason: "Claiming", Message: "The host " + h.Name + " changed a moment ago", RequeueAfter: time.Second}, nil
	}
	if err != nil {
		return nil, infra.State{}, fmt.Errorf("claim the host %s: %w", h.Name, err)
	}
	return h, infra.State{}, nil
}

// prepare leaves the node's configuration for the machine, and replaces it when the bootstrap data or the host's
// settings changed before the machine took it.
func (d *driver) prepare(ctx context.Context, m infra.Machine, p parameters, h *v1alpha1.Host) error {
	config, err := render(m, p, h)
	if err != nil {
		return err
	}
	claim := *h.Status.ClaimedBy
	have, err := hostrecord.LoadInstall(ctx, d.live, h)
	if err != nil {
		return err
	}
	if have != nil && have.Claim == claim && have.Disk == p.InstallDisk && bytes.Equal(have.Ignition, config) {
		return nil
	}
	err = hostrecord.SaveInstall(ctx, d.client, h, hostrecord.Install{Task: rand.Text(), Claim: claim, Disk: p.InstallDisk, Ignition: config})
	if err != nil {
		return fmt.Errorf("leave the node's configuration for the host %s: %w", h.Name, err)
	}
	return nil
}

func render(m infra.Machine, p parameters, h *v1alpha1.Host) ([]byte, error) {
	if m.Bootstrap == nil {
		return nil, fmt.Errorf("the machine %s has no bootstrap data", m.Name)
	}
	name := nodeName(h)
	return nodeconfig.Render(m.Bootstrap.Replace(m.ProviderID(), name), nodeconfig.Options{
		KubernetesVersion: m.KubernetesVersion, Hostname: name, Network: h.Spec.Network,
		SSHUser: p.SSHUser, SSHAuthorizedKeys: m.SSHAuthorizedKeys,
	})
}

func (d *driver) state(h *v1alpha1.Host) infra.State {
	hoststate.SetPhase(h, d.now())
	s := infra.State{
		Workload: "Host/" + h.Namespace + "/" + h.Name, Addresses: addresses(h),
		Message: h.Name + ": " + h.Status.Message,
	}
	switch reason := hoststate.InstallReason(h); {
	case reason == hoststate.ReasonWritten || h.Status.Phase == v1alpha1.HostJoined:
		s.Provisioned = true
	case reason == hoststate.ReasonFailed:
		s.Failed, s.Reason = true, "InstallFailed"
	case h.Status.LastSeen == nil || d.now().Sub(h.Status.LastSeen.Time) > giveUpAfter:
		s.Failed, s.Reason = true, "HostSilent"
	case reason == hoststate.ReasonInstalling:
		s.Reason, s.Message = "Installing", fmt.Sprintf("%s (%d%%)", s.Message, h.Status.Progress)
	default:
		s.Reason = "WaitingForHost"
	}
	return s
}

func addresses(h *v1alpha1.Host) []infrav1.MachineAddress {
	out := []infrav1.MachineAddress{{Type: "Hostname", Address: nodeName(h)}}
	if n := h.Spec.Network; n != nil {
		if a, err := netip.ParsePrefix(n.Address); err == nil {
			return append(out, infrav1.MachineAddress{Type: "InternalIP", Address: a.Addr().String()})
		}
	}
	if h.Status.Inventory == nil {
		return out
	}
	for _, n := range h.Status.Inventory.NICs {
		for _, a := range n.Addresses {
			out = append(out, infrav1.MachineAddress{Type: "InternalIP", Address: a})
		}
	}
	return out
}

// suspend writes the first half of a release: the machine still runs its node, so the host's approval ends for
// every other cluster before anybody can see it as free. A write that fails leaves a host that is still claimed.
func suspend(ctx context.Context, c client.Client, h *v1alpha1.Host) error {
	before := h.DeepCopy()
	if !hoststate.Suspend(h) {
		return nil
	}
	return c.Patch(ctx, h, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}

// Delete gives the host back. It does not wait for the old node to be erased: that needs the machine to start from
// the media, which may take a person, and must not hold up the deletion of a cluster.
func (d *driver) Delete(ctx context.Context, m infra.Machine) (bool, error) {
	hosts := &v1alpha1.HostList{}
	if err := d.live.List(ctx, hosts, client.InNamespace(d.namespace)); err != nil {
		return false, fmt.Errorf("list the hosts: %w", err)
	}
	for i := range hosts.Items {
		h := &hosts.Items[i]
		if !uses(h, m) {
			continue
		}
		if err := suspend(ctx, d.client, h); err != nil {
			if apierrors.IsConflict(err) {
				return false, nil
			}
			return false, fmt.Errorf("end the approval of the host %s: %w", h.Name, err)
		}
		hoststate.Release(h)
		hoststate.SetPhase(h, d.now())
		// First the host, then the data: after this write the data fits no claim, so nobody gets it.
		if err := d.client.Status().Update(ctx, h); err != nil {
			if apierrors.IsConflict(err) {
				return false, nil
			}
			return false, fmt.Errorf("give back the host %s: %w", h.Name, err)
		}
		if err := hostrecord.DeleteInstall(ctx, d.client, h); err != nil {
			return false, err
		}
	}
	return true, nil
}
