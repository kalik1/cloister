package nodeapproval

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"

	k4allv1 "github.com/kalik1/cloister/operator/api/k4all/v1alpha1"
	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// Two namespaces of one NVMe drive: udev gives both the same name of model and serial number, and lets it lead to one of
// them. Only the place on the bus tells them apart.
func TestDiskWithATwin(t *testing.T) {
	const shared, own, first, second = "/dev/disk/by-id/nvme-MODEL_SER", "/dev/disk/by-id/nvme-MODEL_SER_1",
		"/dev/disk/by-path/pci-0000:01:00.0-nvme-1", "/dev/disk/by-path/pci-0000:01:00.0-nvme-2"
	size := resource.MustParse("500G")
	machine := func(serial, otherSize string) []v1alpha1.HostDisk {
		return []v1alpha1.HostDisk{
			{Name: "nvme0n1", ByID: shared, Aliases: []string{own, first}, Serial: serial, Size: size},
			{Name: "nvme0n2", Aliases: []string{second}, Serial: serial, Size: resource.MustParse(otherSize), HasData: true},
		}
	}
	for name, c := range map[string]struct {
		disks  []v1alpha1.HostDisk
		serial string
		path   string
		want   string // the disk, or empty for a refusal
	}{
		"the shared name":           {machine("SER", "500G"), "SER", shared, ""},
		"the same size in bytes":    {machine("SER", "500000M"), "SER", shared, ""},
		"another name by serial":    {machine("SER", "500G"), "SER", own, ""},
		"both without a serial":     {machine("", "500G"), "", shared, ""},
		"the place on the bus":      {machine("SER", "500G"), "SER", first, "nvme0n1"},
		"the other place":           {machine("SER", "500G"), "SER", second, "nvme0n2"},
		"the size tells them apart": {machine("SER", "501G"), "SER", shared, "nvme0n1"},
		"alone":                     {machine("SER", "500G")[:1], "SER", shared, "nvme0n1"},
	} {
		t.Run(name, func(t *testing.T) {
			d, err := FindDisk(c.disks, k4allv1.ApprovedDisk{Path: c.path, Serial: c.serial, Bytes: size.Value()})
			if d.Name != c.want || (err == nil) != (c.want != "") {
				t.Fatalf("got %q, %v", d.Name, err)
			}
			if err != nil && !strings.Contains(err.Error(), "/dev/disk/by-path") {
				t.Errorf("the person does not read which name to take: %v", err)
			}
		})
	}
}
