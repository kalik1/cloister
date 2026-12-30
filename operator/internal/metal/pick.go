package metal

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/hoststate"
	"github.com/kalik1/cloister/operator/internal/metal/ignition"
)

// pick orders the hosts a machine of a cluster may take, the best first, and says why the others are not among
// them.
func pick(hosts []v1alpha1.Host, claim v1alpha1.HostClaim, p parameters, now time.Time) ([]*v1alpha1.Host, string) {
	var fit []*v1alpha1.Host
	reasons := map[string]int{}
	for i := range hosts {
		if why := unfit(&hosts[i], claim, p, now); why != "" {
			reasons[why]++
		} else {
			fit = append(fit, &hosts[i])
		}
	}
	slices.SortFunc(fit, func(a, b *v1alpha1.Host) int { return better(a, b, p) })
	if len(fit) > 0 {
		return fit, ""
	}
	if len(hosts) == 0 {
		return nil, "No free machine: the inventory is empty. Make a boot media and start a machine from it."
	}
	var why []string
	for reason, n := range reasons {
		why = append(why, fmt.Sprintf("%d %s", n, reason))
	}
	slices.Sort(why)
	return nil, "No free machine: " + strings.Join(why, ", ") + "."
}

// unfit is why a host cannot be taken, to be read after a number; empty when it can.
func unfit(h *v1alpha1.Host, claim v1alpha1.HostClaim, p parameters, now time.Time) string {
	i := h.Status.Inventory
	switch {
	case !h.DeletionTimestamp.IsZero():
		return "being deleted"
	case h.Status.ClaimedBy != nil || h.Status.K4all != nil:
		return "in use"
	case h.Spec.ReservedFor != "" && h.Spec.ReservedFor != claim.Cluster:
		return "reserved for another cluster"
	case !labels.SelectorFromSet(p.HostSelector).Matches(labels.Set(h.Labels)):
		return "without the labels the pool asks for"
	case h.Spec.Maintenance:
		return "in maintenance"
	case hoststate.MustWipe(h):
		return "still with an old node on the disk"
	case i == nil || hoststate.Silent(h, now):
		return "off or not started from a Cloister boot media"
	case !hoststate.MayErase(h):
		return "waiting for approval"
	case !hoststate.MayServe(h, hoststate.ClusterKey(claim)):
		return "kept for the cluster whose node they ran, until somebody approves them again"
	case i.CPUs < p.MinCPUs:
		return fmt.Sprintf("with fewer than %d processors", p.MinCPUs)
	case i.Memory.Cmp(p.minMemory) < 0:
		return "with less memory than " + p.MinMemory
	}
	if _, yes := hoststate.FailedLately(h, now); yes {
		return "that failed an installation in the last 10 minutes"
	}
	if _, err := hoststate.ChooseDisk(i, h.Spec.InstallDisk, p.InstallDisk); err != nil {
		return "without a disk to install on (" + err.Error() + ")"
	}
	if len(validation.IsDNS1123Subdomain(nodeName(h))) > 0 {
		return "with a hostname that is not valid"
	}
	if err := ignition.New().AddNetwork(nodeNetwork(h)); err != nil {
		return "with network settings that are not valid (" + err.Error() + ")"
	}
	return ""
}

// better puts a host reserved for the cluster first, then the one that wastes the least.
func better(a, b *v1alpha1.Host, p parameters) int {
	first := func(x, y bool) int {
		switch {
		case x == y:
			return 0
		case x:
			return -1
		}
		return 1
	}
	if c := first(a.Spec.ReservedFor != "", b.Spec.ReservedFor != ""); c != 0 {
		return c
	}
	ia, ib := a.Status.Inventory, b.Status.Inventory
	// A machine with a graphics card goes last, unless the pool chose its machines by label.
	if len(p.HostSelector) == 0 {
		if c := first(len(ia.GPUs) == 0, len(ib.GPUs) == 0); c != 0 {
			return c
		}
	}
	return cmp.Or(ia.Memory.Cmp(ib.Memory), cmp.Compare(ia.CPUs, ib.CPUs), cmp.Compare(a.Name, b.Name))
}

func nodeName(h *v1alpha1.Host) string {
	if h.Spec.Hostname != "" {
		return h.Spec.Hostname
	}
	return h.Name
}
