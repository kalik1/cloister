# Node pods: nodes that are pods

The `pod` provider runs a node of a hosted cluster as a pod of this cluster: systemd, containerd and a kubelet in one
container. A node starts in under a minute and costs little more than its add-ons. It shares this cluster's kernel, and
that decides who it is for: **use it for tests, for CI and for people you trust. For anybody else use virtual
machines.** A cluster takes such pools only with `isolation.allowSharedKernel: true`.

## What holds a node in

The rule: nothing that is not needed, and what is needed counts only inside a user namespace of the node's own.

| Setting | Why |
|---|---|
| `hostUsers: false` | Root in the node is an ordinary user of the host, with 65536 IDs that no other pod has. Every capability below counts only for things the node owns. |
| never `privileged`, no host path, no host network, process or IPC namespace, no host port, no device | There is no door to the host. The node has the usual `/dev/null`, `/dev/zero` and so on, and no disk. |
| no service account token, no environment variables about other Services | The node knows nothing of this cluster. |
| all capabilities dropped, 17 added | `SYS_ADMIN` mounts containers, `NET_ADMIN` makes their network, `SYS_PTRACE` lets the runtime look at containers of other users. The other 14 are containerd's defaults for any container: a node cannot hand on what it does not have. |
| seccomp `RuntimeDefault` | The host's filter holds for everything in the node, also for a pod the hosted cluster calls privileged. |
| SELinux `container_engine_t`, categories chosen by the host | The type made for containers that run containers. Each node gets its own pair of categories, so one node cannot touch the files or processes of another, even with a fault in the ID mapping. |
| `procMount: Unmasked` | The kernel lets a container mount its own `/proc` only if the `/proc` it has hides nothing. The files that matter stay closed: they belong to the host's root. |
| requests = limits, disk with a limit | A node gets what it was promised and no more. The kubelet in it offers exactly that to the hosted scheduler, not the size of the host. |
| its own namespace, with NetworkPolicies and a quota | No key of any control plane is in it. What a node may reach is the HostedCluster's `isolation`. |

Two checks guard the first line. Before the pod is made, Cloister asks the API server for a dry run and refuses if
`hostUsers: false` did not survive it: an old API server drops the field in silence. And the first process in the pod
stops if it finds itself without a user namespace.

`operator/internal/infra/pod_isolation_test.go` fails when somebody adds a privilege, a host path, a host namespace, a
token or a capability.

## What was tried

On Fedora CoreOS 45 (kernel 7.3, SELinux enforcing, CRI-O 1.36 with crun, Kubernetes 1.36) with no change to the host:

- A node joins, runs kube-proxy (iptables) and Calico with VXLAN, and carries pods that reach Services, DNS and the
  internet. A virtual machine in the same hosted cluster exchanges traffic with it. A complete kubeadm control plane
  ran in such a pod too.
- After a restart of the container the node goes on as the same node, with its pods. With a volume that also holds for
  a deleted pod that comes back with another address.
- Cluster API's own controllers made and removed nodes through this provider.

Then one thing at a time was taken away:

| Without | Result |
|---|---|
| `container_engine_t`, with `container_t` or `container_init_t` | the node does not start: SELinux refuses its mounts |
| `procMount: Unmasked` | `/proc/sys` is read-only, IP forwarding stays off and kubeadm stops |
| `SYS_PTRACE` | the node joins, but no container starts in it |
| `MKNOD` and `AUDIT_WRITE` | the node joins, but runc cannot give containers their default capabilities |

`SYS_ADMIN`, `NET_ADMIN` and the other containerd defaults were not taken away one by one.

As root of the node, which is all that a pod called privileged *in the hosted cluster* can be:
`/proc/sysrq-trigger`, `/proc/kcore`, `/proc/kmsg`, and the host-wide settings under `/proc/sys/kernel` and
`/proc/sys/vm` cannot be written (the first three cannot be read either); kernel addresses read as zero; the kernel log
is closed; making a device node, and mounting bpf, debugfs or securityfs, is refused; modprobe finds
no module to load. The files were asked for their permissions, not written to. This is a check of the settings, not a proof that no hole exists.

## What is still shared

- **The kernel.** A fault in it can let root of a node out, and a node can reach more of the kernel than an ordinary
  pod: it may mount file systems, make network devices and write packet filter rules in its own namespaces. This is
  the main risk. Keep the hosts patched.
- **Network modules.** When a node makes a network device or filter of a type the host has not loaded, the kernel loads
  that module by itself. In the tests the module `dummy` was loaded this way.
- **Facts about the host.** The node sees the host's kernel version, processors, memory size, load and module list.
- **Number of processes.** Kubernetes has no such limit per pod in its API. Set `podPidsLimit` in the kubelet's
  configuration of the hosts, or a fork bomb in a node can exhaust the host's process IDs. Cloister does not change it.
- **Kernel-wide tables**: connection tracking, inotify watches, kernel keys.
- **The pod's disk.** Without a storage class the node's data is on the host's own disk. Kubernetes measures it now and
  then and ends the pod when it is over the limit; until then a node can write more.

## Who can use it

- Kubernetes with user namespaces for pods (on by default from 1.33), Linux 6.3 or newer, cgroup v2.
- **CRI-O**: nothing to set. It gives a container whose command contains `/sbin/init` a writable cgroup tree of its own;
  that is why the node's first process is `/cloister/sbin/init`. No allowed annotation is needed.
- **containerd**: it needs 2.1 or newer and `cgroup_writable = true` for the runtime, on each host. The node pod says so
  when it finds its cgroups read-only. Not tested.
- Hosts with **AppArmor** instead of SELinux: the default profile denies mounts, so the node does not start. Cloister
  does not turn AppArmor off for it. Not tested.
- `runtimeClassName` picks another runtime, and every setting above stays. A runtime that does not support user
  namespaces is refused by the kubelet; Kata Containers did not say it supports them when this was written, and was not
  tested. If the aim is a kernel of its own, the `vm` provider is the way.
- The volume's file system must support ID-mapped mounts: ext4, xfs, btrfs do. NFS does not.

## What the hosted cluster has to know

- **Calico with VXLAN** works. The port is 14789 and not 4789: Calico on this cluster drops packets of its own VXLAN
  port when they come from a pod. The `mount-bpffs` step must stay "best effort", since bpf cannot be mounted.
- **Flannel does not work** unless the host has the module `br_netfilter` loaded: flannel stops without it. Calico
  routes instead of bridging and does not need it.
- **kube-proxy** must not touch host-wide connection tracking settings: `conntrack: {maxPerCore: 0, min: 0,
  tcpEstablishedTimeout: 0s, tcpCloseWaitTimeout: 0s}`.
- **kubeadm** must ignore the check `SystemVerification`: it looks for the kernel's configuration.
- **The kubelet** runs with the feature gate `KubeletInUserNamespace` and with everything above the pod's limits declared
  as reserved. The node's first process writes both to `/etc/default/kubelet`.
- The image is `kindest/node`, which does not exist for every patch release. Cloister takes the newest one that is not
  above the pool's version.
- Things that need the real host do not work in such a node: loading kernel modules, NFS or iSCSI mounts by the
  kubelet, block devices, eBPF programs (so not Cilium), virtual machines.

## When something goes wrong

The pod's log shows the boot and the join: `kubectl logs -n cloister-<cluster>-nodes <node>`. Inside the pod,
`journalctl -u cloister-bootstrap` is the join and `journalctl -u kubelet` the kubelet.
