package hoststate

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// MinDiskBytes is the smallest disk a node is installed on.
const MinDiskBytes = 20_000_000_000

// ChooseDisk picks the one disk an installation may erase. wanted are the choices people made (the host's and the
// pool's), each "" when they made none: two that name different disks are an error, not a guess. Without a choice it
// is the smallest empty disk. A disk with data is only taken when the machine has no other: then whoever approved
// the host can have meant no other one.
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
	var empty, used []v1alpha1.HostDisk
	for _, d := range inventory.Disks {
		switch {
		case d.Removable || d.Size.Value() < MinDiskBytes:
		case d.HasData:
			used = append(used, d)
		default:
			empty = append(empty, d)
		}
	}
	switch {
	case len(empty) > 0:
		return slices.MinFunc(empty, func(a, b v1alpha1.HostDisk) int {
			// The names sda and sdb can change places at any start: of two equal disks the ID decides.
			return cmp.Or(a.Size.Cmp(b.Size), strings.Compare(a.ByID, b.ByID), strings.Compare(a.Name, b.Name))
		}), nil
	case len(used) == 1:
		return used[0], nil
	case len(used) > 1:
		return v1alpha1.HostDisk{}, fmt.Errorf("all its %d disks hold data: choose the one to erase", len(used))
	}
	return v1alpha1.HostDisk{}, fmt.Errorf("the machine has no fixed disk of 20 GB or more")
}

// findDisk finds the disk people named: by its name of this start, or by any of its lasting names, which
// "ls -l /dev/disk/by-id" shows several of for one disk.
func findDisk(disks []v1alpha1.HostDisk, wanted string) (*v1alpha1.HostDisk, error) {
	for i, d := range disks {
		if wanted == d.Name || wanted == "/dev/"+d.Name {
			return &disks[i], nil
		}
		for _, link := range append([]string{d.ByID}, d.Aliases...) {
			if link != "" && (wanted == link || "/dev/disk/by-id/"+wanted == link) {
				return &disks[i], nil
			}
		}
	}
	return nil, fmt.Errorf("the machine has no disk %s", wanted)
}
