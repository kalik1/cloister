# Access to hosted clusters

Nobody has to read a Secret to use a hosted cluster. Cloister's **gateway** is a part of this cluster's own API. It
takes your normal sign-in, checks your rights here, and lets you into the hosted cluster with your own name.

You get in by one of three ways:

| Way | Good for | Ends |
|---|---|---|
| The console, or `kubectl` through the gateway | daily work | when your rights here end |
| A kubeconfig | tools and pipelines outside this cluster | on the date you choose, 10 minutes to 30 days |
| A join token | adding a machine you prepare by hand | on the date you choose, 10 minutes to 24 hours |

## Roles

The chart installs three ClusterRoles. Nobody has one until you bind it. They are not part of Kubernetes' own `view`,
`edit` and `admin`.

| | `cloister-viewer` | `cloister-operator` | `cloister-admin` |
|---|---|---|---|
| See clusters, pools, machines, hosts and boot media | yes | yes | yes |
| Look inside a hosted cluster, without Secrets | yes | yes | yes |
| Make, change, scale and delete node pools; take snapshots | | yes | yes |
| Get a read-only kubeconfig | | yes | yes |
| Work inside a hosted cluster as its administrator; restore a snapshot | | | yes |
| Get an administrator kubeconfig or a join token | | | yes |
| Make, change and delete clusters; hosts and boot media | | | yes |

None of them can read Secrets of this cluster.

An operator decides what runs on the nodes of a pool (`preJoinCommands` runs as root on each of them). Give this role
only to people you trust with the machines of every hosted cluster.

Give a role for every hosted cluster:

```sh
kubectl create clusterrolebinding ann-cloister --clusterrole=cloister-operator --user=ann@example.com
```

Give rights on one hosted cluster only, in the cluster itself:

```yaml
apiVersion: cloister.magesgate.com/v1alpha1
kind: HostedCluster
metadata:
  name: demo
spec:
  access:
    admins:
      - {apiGroup: rbac.authorization.k8s.io, kind: Group, name: team-a}
    viewers:
      - {apiGroup: rbac.authorization.k8s.io, kind: User, name: ann@example.com}
```

### Who can change a HostedCluster

RBAC cannot protect one field of an object, so the chart adds two admission policies.

`cloister-hostedcluster-spec`:

- only an administrator of the cluster can change its `spec`. An operator can ask for a snapshot, and no more;
- only an administrator of the cluster can [restore a snapshot](restore.md);
- only somebody who can make clusters can change `spec.isolation`, `spec.controlPlane` and `spec.endpoint`. The first
  two protect this cluster. The endpoint is a name or an address of this cluster: with it, one hosted cluster could
  take the name of another, or of the console.

`cloister-object-lifetime`, for HostedClusters and NodePools:

- only somebody who can delete the object can change its `metadata.ownerReferences`. Kubernetes deletes an object
  whose owner does not exist, so this field is worth a delete;
- only somebody with `update` on `hostedclusters/finalizers` or `nodepools/finalizers` can change
  `metadata.finalizers`. That is Cloister itself and `cloister-admin`. Without its finalizer a cluster would go before
  its machines and namespaces are removed.

If you write a role of your own with `patch` or `update` on these objects, it gets no more than this.

## Who you are inside

Your name inside is `cloister:` and your name here, as `cloister:ann@example.com`. You are in one of two groups:

- `cloister:admins` has `cluster-admin`;
- `cloister:viewers` has Kubernetes' `view`, plus nodes, volumes, events, metrics, storage classes and custom resource
  definitions.

With read-only access you cannot read Secrets, open a shell or a port, or reach pods, Services and nodes through the
API server. Cloister checks this twice: in the gateway, and with RBAC in the hosted cluster. A kubeconfig goes straight
to the hosted cluster, so there only its RBAC counts: if you give the group `cloister:viewers` more rights there, a
kubeconfig has them too.

## kubectl through the gateway

Take your kubeconfig of this cluster, and add a cluster whose address is the gateway's:

```sh
SERVER=$(kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}')
kubectl --server "$SERVER/apis/gateway.cloister.magesgate.com/v1alpha1/hostedclusters/demo/proxy" get nodes
```

Watches, logs, `exec`, `attach` and `port-forward` work too. With read-only access `kubectl auth can-i` does not: it
asks with a POST, which the gateway lets only administrators send.

## Kubeconfigs

In the console, open the cluster and press **Get kubeconfig**. Or:

```sh
echo '{"role":"viewer","ttlSeconds":3600}' |
  kubectl create --raw /apis/gateway.cloister.magesgate.com/v1alpha1/hostedclusters/demo/kubeconfig -f - |
  jq -r .kubeconfig > demo.kubeconfig
```

`role` is `viewer` (the default) or `admin`. `ttlSeconds` goes from 600 to 2592000; without it, an hour.

Each kubeconfig has a new key and a certificate with your name. Cloister does not keep a copy.

**A kubeconfig cannot be taken back.** Kubernetes has no list of refused certificates. It works until its date, also
when you lose your rights here. So ask for short ones, and use the gateway for daily work: it checks your rights at
every call. The log (below) says who got a kubeconfig and when it ends. Only a new CA for the cluster stops one earlier,
and then every kubeconfig and every node needs a new certificate.

## Add a machine by hand

In the console, open the cluster's nodes and press **Add a machine by hand**. Or:

```sh
echo '{"ttlSeconds":3600}' |
  kubectl create --raw /apis/gateway.cloister.magesgate.com/v1alpha1/hostedclusters/demo/jointoken -f - |
  jq -r .script > join.sh
```

Copy `join.sh` to the machine and run `sudo bash join.sh`. It works on Ubuntu, Debian, Fedora and the RHEL family, on
x86_64 and aarch64. It turns swap off, installs containerd, the kubelet and kubeadm of the cluster's version, and joins.
The machine must reach the cluster's address and the internet.

The script holds the token. Anybody who has it can add a machine to the cluster until it ends, so do not leave it
around. If the machine already has containerd, the kubelet and kubeadm, the field `command` is enough.

Cloister does not manage such a machine: it does not upgrade it, replace it or delete it.

## Boot media

**Download** in the console asks the gateway for two signed links:

- the ISO, for 10 minutes;
- the iPXE script, for your network's DHCP or iPXE settings. It works until the media ends.

You need `create bootmedia/download`, which only `cloister-admin` has: a machine that boots the media gets into your
list of hosts. Everybody with a Cloister role can see the media, but the address in their status is not signed, and the
boot server refuses it.

## The log

The gateway writes one line of JSON for each call, on its standard output:

```sh
kubectl -n cloister-system logs deploy/cloister-gateway | grep '"gateway request"'
```

```json
{"time":"...","level":"INFO","msg":"gateway request","decision":"allowed","user":"ann@example.com",
 "resource":"hostedclusters/proxy","cluster":"demo","verb":"get","method":"GET","path":"/api/v1/pods",
 "hostedVerb":"list","as":"viewer","auditID":"...","status":200,"ms":12}
```

- `decision` is `allowed`, `denied` or `unauthenticated`.
- `as` is the role inside the hosted cluster.
- `issued` is the serial number of a kubeconfig's certificate, or the public half of a join token.
- `auditID` is the same in the audit log of the hosted cluster.
- `streaming` marks a watch, a log or a session. Its line is written when it starts.

Queries, headers and bodies are never written: a password can be in them. What follows the proxy path of a hosted pod
or Service is left out too.

This cluster's API server writes these calls in its own audit log, with the query. Keep that log as safe as a password.

## Your own role

This cluster's API server checks the method of a call first, and the gateway checks the rest. A role for somebody who
works inside a cluster needs every verb:

```yaml
rules:
  - apiGroups: [gateway.cloister.magesgate.com]
    resources: [hostedclusters/proxy]
    resourceNames: [demo]
    verbs: [get, create, update, patch, delete]
```

| To do | You need on `gateway.cloister.magesgate.com` |
|---|---|
| read, without Secrets | `get hostedclusters/proxy` |
| everything, also reading Secrets and `exec` | `get`, `create`, `update`, `patch` and `delete hostedclusters/proxy` |
| get a read-only kubeconfig | `create hostedclusters/kubeconfig` and `create hostedclusters/viewerkubeconfig` |
| get an administrator kubeconfig | `create hostedclusters/kubeconfig` and `create hostedclusters/adminkubeconfig` |
| get a join token | `create hostedclusters/jointoken` |
| download boot media | `create bootmedia/download` |

It is `update` that makes you the administrator inside. With `create` or `delete` and no `update`, you can change
nothing.

## If it does not work

| You see | Do this |
|---|---|
| `the server is currently unable to handle the request` | The gateway does not run. See `kubectl get apiservice v1alpha1.gateway.cloister.magesgate.com` and the pods of `cloister-system`. |
| `the control plane of demo is not ready yet` | Wait, and look at the cluster's conditions. |
| `the Role cloister-gateway of that namespace is missing` | The controller gives the gateway its rights in each cluster. Check that `cloister-controller` runs. |
| `the API server of demo does not answer` | See the pods of the namespace `cloister-demo`. |
| `demo answered that the call is not signed in (401)` | Try again in a moment: the cluster's keys may have just changed. If it goes on, a node or an added API of that cluster refuses its API server: see their logs. |
| `demo answered with a redirect to another server` | The gateway follows no redirect that leaves the hosted cluster. Open that address yourself, if you trust it. |
| `you have 300 watches and sessions open` | Close some console windows. |

While the gateway's APIService exists and no gateway runs, Kubernetes cannot finish deleting any namespace. `helm
uninstall` removes both. If you remove the gateway by hand, delete the APIService first.
