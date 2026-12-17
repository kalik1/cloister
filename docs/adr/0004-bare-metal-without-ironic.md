# Physical machines from an ISO, without Ironic

Date: 2026-12-17. Status: accepted.

Metal3 is the usual way to bare metal in Cluster API. It needs Ironic, a DHCP server on a provisioning network and, in practice,
a BMC in each machine. A homelab or a branch office has none of them.

Cloister instead makes a boot image (Fedora CoreOS live, as ISO or PXE) that holds an enrolment token and Cloister's CA. The machine
calls home, appears in the inventory, and waits. A person approves it and the disk to erase. The agent installs Fedora
CoreOS and the machine joins its pool. A BMC, where there is one, adds power control and booting the ISO remotely.

Metal3 remains possible as an external NodeProvider.
