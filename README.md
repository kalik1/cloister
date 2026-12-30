# Cloister

Kubernetes clusters inside your Kubernetes cluster, with a console in [Headlamp](https://headlamp.dev).

Each **hosted cluster** has a control plane of its own, running as pods here, and nodes of three kinds, side by side:

| Nodes as | What separates them from this cluster | Good for |
|---|---|---|
| **Virtual machines** (KubeVirt) | a kernel of their own | teams, untrusted workloads, production |
| **Pods** | a user namespace: root in the node is nobody here. The kernel is shared | CI, demos, learning: ready in under a minute |
| **Physical machines** | hardware of their own | databases, GPUs, the machine under the desk. Boot an ISO or PXE, approve it, done |

Clouds (AWS, GCP, ...) plug in through Cluster API with one `NodeProvider` object and no code: see
[examples/providers](examples/providers).

A hosted cluster can also be in Headlamp's own list of clusters, with every page Headlamp has, and Headlamp holds
no credential for it: see [access](docs/access.md#in-headlamps-list-of-clusters).

Cloister works on any cluster. On [k4all](https://github.com/gpillon/k4all) it uses what k4all brings. Sibling of
[Hangar](https://github.com/kalik1/hangar) (virtual machines), [Cairn](https://github.com/kalik1/cairn) (Ceph) and
[Cellar](https://github.com/kalik1/cellar) (backups).

## Install

You need Kubernetes 1.33 or newer, a default StorageClass and [cert-manager](https://cert-manager.io). For virtual machine
nodes, KubeVirt (and CDI for persistent disks). For the isolation Cloister promises, a network plugin that enforces
NetworkPolicies (Calico, Cilium).

```sh
V=0.1.5
R=https://github.com/kalik1/cloister/releases/download/v$V
helm upgrade --install cloister-engine $R/cloister-engine-$V.tgz -n cloister-system --create-namespace --wait
helm upgrade --install cloister        $R/cloister-$V.tgz        -n cloister-system --wait
```

Without Helm, the same release has `cloister-engine.yaml`, `cloister-cluster.yaml` and, for physical machines,
`cloister-boot.yaml`: apply them in this order with `kubectl apply --server-side -f`. For physical machines without
hosted clusters, `cloister-boot-alone.yaml` is all it takes: see [physical machines](docs/bare-metal.md#without-hosted-clusters).

Then add the console to Headlamp: [distribution/headlamp-values.yaml](distribution/headlamp-values.yaml), or on k4all
[distribution/k4all-headlamp-overrides.yaml](distribution/k4all-headlamp-overrides.yaml).

Has the cluster Cluster API already? Turn that part of the engine off: `--set clusterAPI.enabled=false`
(`kubeadmBootstrap.enabled`, `kamaji.enabled`).

## A first cluster

In Headlamp: **Cloister → New cluster**. Or with kubectl:

```yaml
apiVersion: cloister.magesgate.com/v1alpha1
kind: HostedCluster
metadata:
  name: demo
spec:
  kubernetesVersion: v1.36.8
---
apiVersion: cloister.magesgate.com/v1alpha1
kind: NodePool
metadata:
  name: workers
  namespace: cloister-demo
spec:
  clusterName: demo
  provider: vm
  replicas: 2
  parameters: {cores: 2, memory: 4Gi, diskSize: 20Gi}
```

## Learn more

- [How it is built](docs/ARCHITECTURE.md), and what comes from Cluster API and Kamaji
- [Who can do what, kubeconfigs](docs/access.md)
- [Nodes as pods, and their limits](docs/node-pods.md)
- [Physical machines: ISO, PXE, approval](docs/bare-metal.md)
- [Snapshots and how to restore one](docs/restore.md)
- [Nodes at a cloud provider: the contract, with examples for AWS and GCP that were never run](docs/external-providers.md)

## Remove

`helm uninstall cloister` leaves the hosted clusters running and their objects in place. Delete the HostedClusters
first if you want them gone: that deletes their control planes, their etcd and their nodes.

If clusters are in Headlamp's list, take them off first, or delete the list afterwards
(`kubectl -n headlamp delete configmap cloister-clusters`): nothing else removes it, and Headlamp would go on showing
clusters it cannot reach.

## License

GPL-3.0-only. Cloister installs [Cluster API](https://cluster-api.sigs.k8s.io) and
[Kamaji](https://kamaji.clastix.io), both Apache-2.0.
