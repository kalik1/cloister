# Cloister

Words for hosted clusters and what they are made of.

**Management cluster**:
The cluster Cloister runs in. In the console: "this cluster".
_Avoid_: host cluster, parent, seed

**Hosted cluster**:
A Kubernetes cluster whose control plane runs as pods of the management cluster. The kind HostedCluster.
_Avoid_: tenant cluster, guest cluster, virtual cluster (its API server is a real one)

**Control plane**:
A hosted cluster's API server, controller manager, scheduler and konnectivity server. Its etcd is named apart.

**Node pool**:
A group of equal nodes of one hosted cluster. The kind NodePool.
_Avoid_: node group, machine set

**Node provider**:
A place where nodes can run: virtual machines, pods, physical machines, or a cloud. The kind NodeProvider.
_Avoid_: infrastructure, driver (a driver is the code behind a built-in provider)

**Isolation level**:
What separates a node from the management cluster: Machine, VirtualMachine, SharedKernel or External.

**Host**:
A physical machine in the inventory. It becomes a node when a pool claims it.
_Avoid_: bare metal (for the machine), server

**Boot media**:
An ISO, and the matching PXE entry, that makes a machine enrol as a Host.

**Enrol**:
What a machine does when it boots the media: it calls home and appears in the inventory. It gets no cluster credential.

**Approve**:
A person's decision that a Host may be installed, its disk erased.

**Claim**:
A pool's hold on a Host.

**Node approval**:
A decision that a Host becomes a node of the management cluster itself. Made by k4all, never by Cloister.

**Engine**:
Cluster API and Kamaji, as the chart cloister-engine installs them.

**Gateway**:
Cloister's aggregated API: the way from the console to hosted clusters, checked by RBAC.

**Headlamp's list of clusters**:
The clusters Headlamp shows on its own home page. A hosted cluster is in it when its `spec.access.listInHeadlamp`
is on: Cloister lists it there without a credential, and Headlamp reaches it through the gateway.
