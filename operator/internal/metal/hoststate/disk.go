package hoststate

import (
	"fmt"
	"strings"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// MinDiskBytes is the smallest disk a node is installed on.
const MinDiskBytes = 20_000_000_000

// ChooseDisk picks the one disk an installation may erase. wanted are the choices people made (the host's and the
// pool's), each "" when they made none: two that name different disks are an error, not a guess.
func ChooseDisk(inventory *v1alpha1.HostInventory, wanted ...string) (v1alpha1.HostDisk, error) {
	if inventory == nil || len(inventory.Disks) == 0 {
		return v1alpha1.HostDisk{}, fmt.Errorf("the machine reported no disk")
	}
	var chosen *v1alpha1.HostDisk
	for _, w := range wanted {
		if w == "" {
			continue
		}
		d, err := findDisk(inventory.Disks, w)
		if err != nil {
			return v1alpha1.HostDisk{}, err
		}
		if chosen != nil && chosen.Name != d.Name {
			return v1alpha1.HostDisk{}, fmt.Errorf("the host and the pool name different disks to install on (%s and %s): clear one of them", chosen.Name, d.Name)
		}
		chosen = d
	}
	if chosen != nil {
		if chosen.Size.Value() < MinDiskBytes {
			return v1alpha1.HostDisk{}, fmt.Errorf("the disk %s is smaller than 20 GB", chosen.Name)
		}
		return *chosen, nil
	}
	for i, d := range inventory.Disks {
		if d.Removable || d.Size.Value() < MinDiskBytes {
			continue
		}
		if chosen == nil || d.Size.Cmp(chosen.Size) < 0 {
			chosen = &inventory.Disks[i]
		}
	}
	if chosen == nil {
		return v1alpha1.HostDisk{}, fmt.Errorf("the machine has no fixed disk of 20 GB or more")
	}
	return *chosen, nil
}

func findDisk(disks []v1alpha1.HostDisk, wanted string) (*v1alpha1.HostDisk, error) {
	for i, d := range disks {
		if wanted == d.Name || wanted == "/dev/"+d.Name || (d.ByID != "" && strings.TrimPrefix(wanted, "/dev/disk/by-id/") == strings.TrimPrefix(d.ByID, "/dev/disk/by-id/")) {
			return &disks[i], nil
		}
	}
	return nil, fmt.Errorf("the machine has no disk %s", wanted)
}
