# Cloister: architecture

Cloister runs Kubernetes clusters inside a Kubernetes cluster: each hosted cluster's control plane is pods here, its
nodes are virtual machines, pods or physical machines. Sibling of Hangar (VMs), Cairn (Ceph) and Cellar (Velero). It
works on any cluster with cert-manager; on k4all it uses what k4all brings.

## What is reused and what is ours

| Part | Choice | Why |
|---|---|---|
| Control plane pods, certificates, kubeadm phases, konnectivity | **Kamaji** (Apache-2.0), pinned by tag | the hard, security-sensitive part, proven |
| Machines, rolling replacement, drain, health checks, autoscaler contract | **Cluster API** core v1.14 + kubeadm bootstrap provider (CABPK) | the standard contract; external clouds plug in through it |
| Cluster API infrastructure + control-plane provider | **ours** (`infrastructure.cloister.magesgate.com`) | one provider for vm, pod and metal pools side by side in one cluster, with nodes in a namespace apart from the keys |
| etcd per cluster, isolation, quotas, upgrades, add-ons, snapshots | **ours** (HostedCluster, NodePool) | this is the product |
| Bare metal | **ours**: Fedora CoreOS live ISO/PXE + agent; no Ironic, no DHCP takeover | a homelab machine joins from a USB stick |
| Access to hosted clusters from the console | **ours**: aggregated API | nobody needs to read a Secret |

## Namespaces of a hosted cluster `demo`

- `cloister-demo` (Pod Security: restricted): HostedCluster's control plane, etcd, CA keys, NodePools, Cluster API objects.
- `cloister-demo-nodes` (baseline for vm; privileged label only if a pod pool exists, with pods in user namespaces): VMs
  and node pods, their bootstrap data. A ResourceQuota. Never a control-plane key.
- `cloister-system`: operator, gateway, boot server, Hosts, BootMedia, and on k4all NodeApprovals, which only k4all's operator
  makes (ADR 0006).

## Names (contract between the modules)

| Object | Namespace | Name |
|---|---|---|
| Cluster API `Cluster`, `CloisterCluster`, `CloisterControlPlane` | cp ns | `<cluster>` |
| Kamaji `TenantControlPlane` | cp ns | `<cluster>-cp` (never `<cluster>`: Kamaji's `<tcp>-ca` Secret would collide with Cluster API's `<cluster>-ca`) |
| Kamaji `DataStore` (cluster scoped) | - | `cloister-<cluster>` |
| etcd StatefulSet + headless Service | cp ns | `<cluster>-etcd` |
| Cluster API Secrets `<cluster>-kubeconfig` (key `value`), `<cluster>-ca` (key `tls.crt`), type `cluster.x-k8s.io/secret` | cp ns | made by core from Kamaji's |
| `MachineDeployment`, `MachineHealthCheck` | cp ns | `<pool>` |
| `KubeadmConfigTemplate`, `CloisterMachineTemplate` | cp ns | `<pool>-<hash of the spec>` |
| node workload (VM, pod) | nodes ns | `<CloisterMachine name>` |

Every object carries `cloister.magesgate.com/cluster`, and `/pool`, `/machine`, `/role` where they apply
(operator/api/v1alpha1/common.go). Third-party kinds are handled as `unstructured`: no Go dependency on Cluster API,
Kamaji or KubeVirt. All writes are server-side apply with field owner `cloister`.

## Modules (one Go module, one image, one binary `cloister` with subcommands)

| Subcommand | Package | Runs as |
|---|---|---|
| `cloister controller` | `internal/core` (HostedCluster, NodePool, NodeProvider, CloisterConfig) + `internal/infra` (CAPI provider, vm/pod drivers) + `internal/metal` controllers (Host, BootMedia, NodeApproval, metal driver) | Deployment `cloister-controller` |
| `cloister gateway` | `internal/gateway` | Deployment `cloister-gateway`, APIService |
| `cloister boot` | `internal/metal/bootserver` | Deployment `cloister-boot` + PVC, NodePort/LB Service, only with metal enabled. With `hostedClusters.enabled=false` it runs without the engine, and `cloister controller` looks after the settings, Hosts and BootMedia only |
| `cloister agent` | `internal/metal/agent` | on a machine booted from the media; fetched from the boot server |

Each package exports `func SetupWithManager(mgr ctrl.Manager, o Options) error` (or `Run(ctx, Options) error`);
`cmd/cloister/main.go` only wires them.

### Driver interface (`internal/infra/driver.go`)

```go
type Machine struct {
    Cluster, Pool, Name string            // Name = CloisterMachine's
    NodesNamespace      string
    KubernetesVersion   string            // vX.Y.Z
    Parameters          []byte            // JSON of the pool's parameters
    Bootstrap           *cloudconfig.Config // parsed CABPK cloud-config
    BootstrapRaw        []byte
    SSHAuthorizedKeys   []string
    Object              *infrav1.CloisterMachine
}
type State struct {
    Provisioned bool; Addresses []infrav1.MachineAddress
    Workload string // Kind/ns/name
    Reason, Message string; Failed bool; RequeueAfter time.Duration
    Lost bool // the node's disk is gone: the Machine is deleted and its MachineSet makes a new one
}
type Driver interface {
    Ensure(ctx context.Context, m Machine) (State, error)
    Delete(ctx context.Context, m Machine) (done bool, err error)
}
```
`internal/infra` owns the controller and the vm and pod drivers; `internal/metal` exports `NewDriver(...) infra.Driver`.
`internal/cloudconfig` parses CABPK's cloud-config (`write_files`, `runcmd`, users; gzip/base64 encodings) and renders a
shell script (`Script()`, pod) and Ignition v3 (`Ignition(...)`, metal).
Provider ID: `cloister://<driver>/<cluster>/<machine>`; the kubelet registers with it (`--provider-id`, set by the NodePool's
KubeadmConfigTemplate through a placeholder the driver replaces: `CLOISTER_PROVIDER_ID`, and `CLOISTER_NODE_NAME`).

### Parameters of the built-in providers

- vm: `cores` (int, 2), `memory` ("4Gi"), `diskSize` ("20Gi"), `storageClassName` ("" = default), `volumeMode`
  ("" | Filesystem | Block), `image` (containerDisk, default `quay.io/containerdisks/ubuntu:24.04`), `network`
  ("" = pod network | "ns/net-attach-def"), `cpuModel` (""), `dedicatedCPU` (bool), `evictionStrategy` ("None" | "LiveMigrate").
- pod: `cpu` ("2"), `memory` ("4Gi"), `diskSize` ("20Gi"), `storageClassName` ("" = emptyDir), `runtimeClassName` (""),
  `image` ("" = `docker.io/kindest/node:<version>`).
- metal: `hostSelector` (labels map), `minCPUs`, `minMemory`, `sshUser` ("core"), `installDisk` ("" = the Host's choice).

Node VMs and metal install kubeadm, kubelet and a container runtime of the pool's version from pkgs.k8s.io at first boot.

## Gateway API: `/apis/gateway.cloister.magesgate.com/v1alpha1`

Authentication: the API aggregator's request headers. Authorization: a SubjectAccessReview per request on
`gateway.cloister.magesgate.com`, resourceName = the cluster.

| Request | Needs | Does |
|---|---|---|
| `GET hostedclusters/{name}/proxy/{path}` (also watch) | `get hostedclusters/proxy` | forwards to the hosted API server as a read-only identity (no Secrets); with `update hostedclusters/proxy`, as administrator |
| `POST .../proxy/apis/authorization.k8s.io/v1/selfsubject{access,rules}reviews`, `.../authentication.k8s.io/v1/selfsubjectreviews` | `get` and `create hostedclusters/proxy` | forwards as the caller's identity inside: a question about oneself, which stores nothing (Headlamp's sign-in, `kubectl auth can-i`) |
| other methods on `.../proxy/{path}` | `update hostedclusters/proxy` | forwards as administrator |
| `POST hostedclusters/{name}/kubeconfig` `{"role":"viewer"\|"admin","ttlSeconds":3600}` | `create hostedclusters/viewerkubeconfig` or `create hostedclusters/adminkubeconfig` | signs a new client certificate (CN `cloister:<user>`), answers `{"kubeconfig":"...","expiresAt":"..."}` |
| `POST hostedclusters/{name}/jointoken` `{"ttlSeconds":3600}` | `create hostedclusters/jointoken` | a kubeadm token and a ready script for a machine the user prepares by hand: `{"command":"...","script":"...","expiresAt":"..."}` |
| `POST bootmedia/{name}/download` `{}` | `create bootmedia/download` | two signed links of the boot server, the ISO for 10 minutes and the iPXE script until the media ends: `{"isoURL":"...","expiresAt":"...","ipxeURL":"...","ipxeExpiresAt":"...","network":{...}}` (the last three only if the boot server has a plain HTTP port). `network` has the values for a DHCP server: `folder`, `rules`, `fetchFiles`, `dnsmasqTFTP`, `dnsmasqHTTP`. `BootMedia.status.pxeURL` is the address without a signature |

In the hosted cluster requests carry `Impersonate-User: cloister:<user>` and group `cloister:admins` (bound to
cluster-admin) or `cloister:viewers` (bound to `view` plus nodes, metrics, CRDs, storage classes, events).

## Headlamp's list of clusters

A HostedCluster with `spec.access.listInHeadlamp` is listed in Headlamp's own list of clusters (ADR 0005). The
CloisterConfig controller (`internal/core/headlamp.go`) keeps a kubeconfig in the ConfigMap `cloister-clusters`, key
`config`, of Headlamp's namespace (chart value `headlamp.namespace`, flag `--headlamp-namespace`), which Headlamp
mounts and watches. For a cluster `demo` it holds:

- server `https://kubernetes.default.svc/apis/gateway.cloister.magesgate.com/v1alpha1/hostedclusters/demo/proxy`;
- certificate authority `/var/run/secrets/kubernetes.io/serviceaccount/ca.crt`, the file every pod has;
- the user `cloister`, without a credential.

Headlamp forwards the token of whoever signed in to that address, which is this cluster's API server: the gateway
then does what it does for the console. The file is JSON with one entry a line, because the admission policy
`cloister-controller-headlamp` reads it line by line (Isolation, 7). A cluster named as Headlamp names this cluster
(`headlamp.clusterName`, `main`) is left out; so is everything after the first 200. `CloisterConfig.status.headlamp`
and the condition `HeadlampList` say what was written.

## Roles

`cloister-viewer`, `cloister-operator` (pools, scale, snapshots, viewer kubeconfigs), `cloister-admin` (everything,
administrator kubeconfigs). Per cluster, from `spec.access`: Roles in the cluster's namespaces and ClusterRoles with
resourceNames. None of them can read Secrets of the control-plane namespace.

## Isolation, and how it is checked

1. Keys apart from nodes (two namespaces). A node escape does not land next to the CA.
2. An etcd per cluster, with its own CA.
3. Nodes: own kernel (vm, metal) or user namespace (pod). `hostUsers: false`, never `privileged: true`, no host path, no host
   network, no service account token. A pod pool needs `isolation.allowSharedKernel`.
4. NetworkPolicies, default deny both ways in both namespaces. Nodes: own API server and konnectivity, DNS, each other,
   the internet minus the management cluster's pod, Service and node networks, link-local (169.254.0.0/16) and
   `blockedCIDRs`. The rest of the local network stays open unless `blockedCIDRs` names it.
   The management networks are found: pod and Service networks, the addresses of the nodes, and the address of this
   cluster's API server from kubeadm (`controlPlaneEndpoint`, the address that keepalived or kube-vip moves between
   the control-plane nodes, or a load balancer; a name is asked from DNS). `CloisterConfig.status.platform.managementCIDRs`
   shows the result. Cloister cannot see everything: put into `spec.managementCIDRs` of the CloisterConfig every
   other network of the hosts (storage, a second interface, the baseboard controllers), and the API server's address
   if it has a name that only `/etc/hosts` of the nodes knows, or if the cluster was not made with kubeadm.
   **With Cilium** an address of one of this cluster's nodes is, to a policy, the node and not an address: no
   NetworkPolicy opens it. Where the endpoint is a node port, Cloister adds a CiliumNetworkPolicy
   (`cloister-nodes-api`) to the nodes namespace: the two node ports of the cluster's own control plane, on this
   cluster's nodes, and nothing else. Without it the kubelet joins, but nothing in the node reaches the Service
   `kubernetes` of the hosted cluster, and its pod network never starts.
   **Physical nodes are not covered**: a NetworkPolicy binds pods of this cluster, and a physical machine is none. What
   it reaches is decided by your own switches and firewalls: give it a VLAN that reaches only the hosted API server, the
   boot server and the internet.
5. ResourceQuota, LimitRange; the control plane's service account tokens are not mounted.
6. Condition `Isolated` is True only if a policy engine that enforces was found; otherwise it says what is missing.
7. The controller itself is held in. Its account has Secrets only through a RoleBinding in the two namespaces of each
   cluster, and two admission policies of the chart (`cloister-controller-scope`, `cloister-controller-workloads`) see
   to it that it can bind those roles nowhere else and to nobody else, cannot take over a namespace it did not make,
   cannot lower Pod Security on a control-plane namespace, and cannot run a pod or a virtual machine with a way to the
   host. A third (`cloister-controller-headlamp`) is for the one object it writes outside those namespaces, the list
   of clusters for Headlamp: Headlamp sends people's tokens to the addresses such a list names, so the policy lets
   through only the lines the controller's code writes, the gateway of a hosted cluster at this cluster's own API
   server, and RBAC gives the controller that one ConfigMap by name. A controller that is taken over still has every
   hosted cluster; it does not have this cluster.
   `operator/internal/policytest` runs these policies on a real API server (`KUBEBUILDER_ASSETS`, `helm`).
8. One hosted cluster cannot starve the controller, which all of them share (`internal/core/hosted_limits.go`). An
   answer of a hosted API server over 32 MiB is an error; lists are read in pages of 50 and at most 5000 objects of a
   kind; of a LoadBalancer Service only what publishing needs is kept, 8 MiB in all; one round spends at most two
   minutes in a hosted cluster; a cluster that hangs or goes over a limit is left alone for 20 seconds, then twice as
   long each time, up to five minutes. The cluster's condition `AddonsReady` says `TooLarge` and what to remove.
9. People: two more policies (`cloister-hostedcluster-spec`, `cloister-object-lifetime`) keep "patch" on a
   HostedCluster or NodePool from being worth more: see docs/access.md. Another one (`cloister-k4all-host`) keeps the hosts of nodes of
   this cluster from Cloister's administrators: see docs/bare-metal.md.

## k4all

Found by the API group `k4all.magesgate.com`. Cloister then takes: the ingress domain (ClusterConfig status.ingress, as
Cairn does), Traefik for Passthrough, MetalLB for LoadBalancer, TopoLVM/Rook classes for etcd, the KubeVirt feature
(with a link to turn it on), and links node VMs to Hangar. k4all installs it like its siblings: cluster objects from
the GitHub Release and the plugin in Headlamp.

MetalLB in layer 2 does not announce from a node that carries `node.kubernetes.io/exclude-from-external-load-balancers`,
which kubeadm puts on every control-plane node. On a cluster of one node an address is then given but answers only on
that node and from its pods, not from the network: this holds for the published Services of hosted clusters and for an
endpoint of type LoadBalancer, as for any other Service. Seen on a k4all of one node (v2.7.5); NodePort and
Passthrough endpoints are not concerned.
