# Nodes from another Cluster API provider

Cloister makes three kinds of nodes itself: pods, virtual machines and physical machines. A fourth kind comes from
outside: machines that another Cluster API provider makes, in a cloud for example. The control plane stays in this
cluster, as for every hosted cluster. Only the nodes are elsewhere.

A `NodeProvider` of type `ClusterAPI` tells Cloister how to ask that provider for machines. Two examples are in
[`examples/providers`](../examples/providers): `aws.yaml` for Amazon EC2 and `gcp.yaml` for Google Compute Engine.

**The examples were never run.** There was no cloud account to run them against. What was checked: Cloister takes
them, fills in their templates, and the objects that come out are valid for the CRDs of cluster-api-provider-aws
v2.13.1 and cluster-api-provider-gcp v1.13.1. Take them as a start, not as something that is known to work.

## The contract

| Field | What Cloister does with it |
|---|---|
| `requirements` | The provider is offered only while this cluster serves these kinds. The reason is shown when it does not. |
| `clusterTemplate` | One object per hosted cluster that names the provider in `spec.infrastructureProvider`: an `AWSCluster`, a `GCPCluster`. Cloister gives it the cluster's name, in the namespace `cloister-<cluster>`, and makes Cluster API's `Cluster` point at it. |
| `machineTemplate` | One object per node pool, and a new one each time the pool's parameters change: that is how Cluster API knows to replace the nodes. |
| `parametersSchema` | What a pool may ask for in `spec.parameters`. Cloister checks the values and fills in the defaults; the console draws its form from it. |
| `preJoinCommands` | Commands every node of the provider runs before it joins. |

Every string in the two templates is a Go template. It can use:

| Name | Value |
|---|---|
| `.Cluster.name`, `.Cluster.version` | The hosted cluster and its Kubernetes version |
| `.Cluster.endpointHost`, `.Cluster.endpointPort` | Where the hosted API server is published |
| `.Cluster.podCIDR`, `.Cluster.serviceCIDR` | Its networks |
| `.Namespace` | The namespace of the objects |
| `.Pool.name`, `.Pool.version` | The node pool and its Kubernetes version (machine template only) |
| `.Parameters.<name>` | The pool's parameters, defaults filled in (machine template only) |

A string that is one whole `{{ json ... }}` action becomes the value itself and not its text: write
`"{{ json .Parameters.diskGiB }}"` where the provider wants a number or a boolean. A name that does not exist stops
the pool with a message: nothing is ever filled in with an empty text.

The cluster template gets no parameters. So one `NodeProvider` is one place: one region, one network, one account.
Make another `NodeProvider` for another place.

## What you have to bring

- **The provider itself**, installed in this cluster with its credentials, as its own documentation says.
- **Rights for Cloister on the provider's kinds.** The controller may only touch the kinds it was told about. Each
  example ends with a `ClusterRole` that carries the label `cloister.magesgate.com/aggregate-to-controller: "true"`:
  Kubernetes adds its rules to the role the controller is given in the namespace of each hosted cluster. It needs
  `create` and `patch` on the cluster kind, and `get`, `list`, `create`, `patch` and `delete` on the machine template
  kind. Without it the pool stays without nodes, and its status says that the request was forbidden.
- **A network the nodes can use.** The examples name an existing one, so the provider makes none. From it the nodes
  must reach the published address of the hosted API server, on its port and on the port of konnectivity. The
  endpoint type `LoadBalancer` or `NodePort` with an address that is reachable from the cloud is what fits. `Passthrough`
  does not: people reach its name on port 443, but the nodes get an address inside this cluster.
- **A machine image** with kubeadm and the kubelet of the pool's Kubernetes version, such as one made with
  [image-builder](https://image-builder.sigs.k8s.io/). Cloister does not install Kubernetes on these machines.
- **The cloud's controller manager, in the hosted cluster.** Nodes of an external provider start their kubelet with
  `--cloud-provider=external`. Until the cloud's controller manager has named them, they carry a taint and Cluster
  API does not see them as joined. Add its manifests with `spec.addons.manifests`.

## What is not known

- **AWS.** The example turns the provider's own load balancer off (`loadBalancerType: disabled`) and gives it the
  address of the hosted API server. The schema takes that. How the provider's security groups behave without a
  control plane of its own was not tried.
- **Google Cloud.** The provider has no setting to leave out the load balancer it makes for a control plane. Expect
  it to make one that nothing uses, and check that it leaves `controlPlaneEndpoint` as the example gives it. If it
  does not, the nodes are sent to the wrong address.
- **Isolation.** Cloister's network policies hold what runs in this cluster. They do nothing for machines in a
  cloud: what those machines reach is decided by the cloud's own firewall rules.

## Also never run: Flannel

Cloister installs Calico or Flannel as the pod network of a hosted cluster. Flannel is refused for nodes that are
pods, because it needs a kernel module that a pod cannot load. It is allowed for virtual and physical machines, and
that combination was never run either: the cluster this was built on could not hold virtual machines at the time.
Use Calico unless you have a reason, and try Flannel on one small cluster first.
