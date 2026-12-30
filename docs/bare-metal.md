# Physical machines

Any machine can become a node of a hosted cluster. You start it once from a Cloister boot media, a USB stick or the
network. It appears in the inventory, you approve it, and a node pool takes it.

Cloister does not touch your DHCP server, and it erases nothing before you approve the machine.

## What you need

- A machine with x86_64 or aarch64, 4 GiB of memory or more, from an ISO as from the network, and a fixed disk of 20 GB
  or more.
- The machine must reach this cluster (the boot server and the hosted API server) and the internet. The node gets its
  packages from `pkgs.k8s.io` and `download.opensuse.org`.
- The right `cloister-admin` (see [Access](access.md)).

Turn the boot server on in the chart, and bare metal in the settings:

```sh
helm upgrade cloister ... --reuse-values --set boot.enabled=true
kubectl patch cloisterconfig cloister --type=merge -p '{"spec":{"metal":{"enabled":true}}}'
```

Without Helm (k4all installs Cloister from plain manifests), apply the boot server's file of the same release, and then
the same setting:

```sh
kubectl apply --server-side -f https://github.com/kalik1/cloister/releases/download/v<version>/cloister-boot.yaml
```

### Without hosted clusters

The boot server and the list of hosts can run alone, in a cluster without Cluster API and Kamaji: the machines appear,
wait, and are approved here, and other software takes them. One value does it, and the chart `cloister-engine` and
cert-manager are not needed:

```sh
helm upgrade --install cloister ... --set hostedClusters.enabled=false
```

Without Helm, `cloister-boot-alone.yaml` of a release is the whole of it. Turn hosted clusters on later with
`hostedClusters.enabled=true` and `boot.enabled=true` after you installed the engine, or apply the other three files
over it. The hosts, the boot media and the certificate that the media trust stay as they are, on the way back too.
Before you go back, delete the hosted clusters: nothing looks after them then.

### Addresses and ports

Machines find the boot server at the node's address: port 30443 (HTTPS) for every machine, and also 30080 (HTTP) for one
that starts from the network.
Behind another name or address, set `spec.metal.externalURL`: `https://`, a host name or an IP address, and a port if it is
not 443. `status.bootURL` shows the address in use.

Open these ways in your firewall:

| From | To | Port |
|---|---|---|
| The machines | this cluster | TCP 30443 |
| The machines, for network starts | this cluster | TCP 30080, and UDP 67, 69 and 4011 to your own DHCP and TFTP server |
| The nodes | the endpoint of their hosted cluster | its two TCP ports: the API server and konnectivity. With `NodePort` both are between 30000 and 32767: `kubectl -n cloister-<cluster> get svc` shows them |
| The nodes | each other | what the network plug-in needs. Calico with VXLAN: UDP 4789 |
| The nodes and the boot server | the internet | TCP 443 |
| The controller in this cluster | your BMCs | TCP 443 |
| Your BMCs, for `boot-media` | this cluster | TCP 30443 |

Physical machines need a cluster whose endpoint is `NodePort` or `LoadBalancer`. A cluster published by name
(`Passthrough`) answers people on `https://api.<cluster>.<domain>:443`, but its nodes cannot use that name alone: pods of
the hosted cluster, the network plug-in among them, reach the API server at the address behind `kubernetes.default`,
without a name Traefik could route by, and Konnectivity needs a port of its own. Such a cluster gives its nodes the
control plane's Service, an address inside this cluster that only its virtual machines and pods reach. The endpoint cannot change after the cluster is made.

## 1. Make a boot media

In the console: **Hosts**, then **New boot media**. Or:

```yaml
apiVersion: cloister.magesgate.com/v1alpha1
kind: BootMedia
metadata:
  name: rack-a
  namespace: cloister-system
spec:
  architecture: x86_64
  hostLabels: {rack: a}      # every machine that starts from it gets these
```

The first media of each architecture waits until the boot server has fetched Fedora CoreOS, about 1 GB.

One media serves as many machines as you like while it is valid: 7 days, or until `spec.expiresAt`.

Useful settings:

| Field | For |
|---|---|
| `reservedFor` | Keep its machines for one hosted cluster |
| `network` | A network without DHCP. One machine at a time: the address is in the media |
| `kernelArguments` | A serial console: `["console=tty0", "console=ttyS0,115200"]` |
| `sshAuthorizedKeys` | Looking into a live system that does not appear in the inventory (user `core`) |
| `autoApprove` | Installing without asking. Read [Security](#security) first |

## 2. Start the machine

### From a USB stick

Press **Download the ISO** on the media's page. The link works for 10 minutes. Write the ISO to the stick as it is, for
example with Fedora Media Writer, balenaEtcher or Rufus in DD mode, or on Linux:

```sh
sudo dd if=rack-a.iso of=/dev/sdX bs=4M conv=fsync status=progress   # erases the stick /dev/sdX
```

Your browser may warn about the certificate of the boot server: Cloister signs it itself. The machines do not have
this problem, the media carries the CA.

### From the network (PXE)

Press **Show the PXE address** on the media's page. It is the address of an iPXE script, and it works until the media
ends. Cloister runs no DHCP server: point yours to the script.

A machine with iPXE in its firmware can use the script at once:

```
chain http://<node>:30080/pxe/rack-a/boot.ipxe?...
```

Other machines need iPXE first. This is dnsmasq beside your DHCP server. `proxy` means that it gives out no addresses:

```
port=0
dhcp-range=192.0.2.0,proxy
enable-tftp
tftp-root=/srv/tftp                    # put undionly.kpxe, ipxe.efi and cloister.ipxe here
dhcp-userclass=set:ipxe,iPXE
pxe-service=tag:!ipxe,x86PC,"iPXE",undionly.kpxe
pxe-service=tag:!ipxe,X86-64_EFI,"iPXE",ipxe.efi
pxe-service=tag:ipxe,x86PC,"Cloister",cloister.ipxe
pxe-service=tag:ipxe,X86-64_EFI,"Cloister",cloister.ipxe
```

`cloister.ipxe` holds the address, which is too long for most DHCP servers:

```
#!ipxe
chain http://<node>:30080/pxe/rack-a/boot.ipxe?...
```

If your DHCP server has settings for PXE itself, use the same two steps: first iPXE, then for clients with the user
class `iPXE` the file `cloister.ipxe`.

A machine that starts from the network always waits for a person, also with `autoApprove`.

### Without hands (BMC)

When the host is in the inventory, you can give Cloister its baseboard controller (iDRAC, iLO, XCC or any other with
Redfish):

```yaml
spec:
  bmc:
    address: https://bmc.example/redfish/v1/Systems/1
    credentialsSecretName: rack-a-1-bmc      # in cloister-system, with the keys username and password
```

The annotation `cloister.magesgate.com/power` asks for something once: `on`, `off`, `reset`, or `boot-media` to start
from the ISO through the controller's virtual drive. The condition `BMCReady` shows the answer. Some makers sell the
virtual drive as an extra licence.

`boot-media` cuts the power first, without a shutdown: whatever runs on the machine is gone before the ISO goes into
the drive. The ISO is made for this one start of this one machine. No other machine can use it, and this one only
once. When the node is installed, Cloister takes the ISO out of the drive again.

A machine that is a [node of the k4all cluster](#a-node-of-the-k4all-cluster-itself), or becomes one, only takes `on`:
Cloister does not switch it off, reset it or start it from an ISO.

## 3. Approve it

The machine appears under **Hosts** as `Discovered`, about a minute after its start. Its screen shows the same name.
Check that it is your machine (serial number, network cards, disks), and look at the disk that will be erased.

```sh
kubectl -n cloister-system get hosts
kubectl -n cloister-system patch host host-3b877dbab6 --type=merge -p '{"spec":{"approved":true}}'
```

Set before you approve, if you need it: `hostname`, `installDisk`, a fixed address in `network`, and `reservedFor`.

- `installDisk` takes a name from the inventory (`sda`) or any name the disk has under `/dev/disk/by-id` or
  `/dev/disk/by-path`. Those names stay the same from one start to the next; `sda` may not.
- A fixed address goes to the network card in `network.interface` (a name or a MAC address). Without it, the address
  goes to the card the machine reached Cloister with: the inventory marks it as the uplink. On a machine with several
  cards, name the card if the node must use another one.

## 4. Put it in a pool

```yaml
apiVersion: cloister.magesgate.com/v1alpha1
kind: NodePool
metadata:
  name: rack-a
  namespace: cloister-demo          # the namespace of the cluster demo
spec:
  clusterName: demo
  provider: metal
  replicas: 2
  parameters:
    hostSelector: {rack: a}
    minCPUs: 8
    minMemory: 32Gi
```

The pool takes hosts that are approved, online and free: first those reserved for its cluster, then the smallest that
fits. Machines with a graphics card go last, unless you choose by label. When none is free, the pool says why:
`No free machine: 1 in use, 2 waiting for approval.`

The machine writes the system to its disk, restarts, installs Kubernetes, restarts again and joins.

**Take the stick out once the node runs.** The stick holds the media's enrolment token. Whoever becomes root on the
node can read a stick that is still in the drive, and use the token to pose as a machine that waits for a node (see
[Security](#security)). If the machine starts from the media again by mistake, nothing bad happens: Cloister knows it
and sends it on to its disk, a minute or two later. Put the disk first in the boot order all the same. A machine
that always starts from the network needs the boot server for every start.

An update of a pool needs a free host for the new node, unless you set `rollout.maxSurge: 0` and
`rollout.maxUnavailable: 1`.

## A node of the k4all cluster itself

On k4all, a waiting machine can also become a node of the cluster that Cloister runs on. An administrator of that cluster
chooses it in k4all, on the page **Add node**, with the disk, the name, the address and the login. The right
`cloister-admin` is not enough for it, and no boot media approves it by itself.

k4all's operator then makes a `NodeApproval`. The machine fetches the installer of k4all from the boot server, checks it,
gets its settings and starts the installer in its own place, without a restart. The installer writes the disk, and the
machine restarts as a node.

```sh
kubectl -n cloister-system get nodeapprovals
kubectl -n cloister-system get host host-3b877dbab6 -o jsonpath='{.status.message}{"\n"}'
```

| Phase of the approval | It means |
|---|---|
| `Refused` | The machine got nothing, and the message says why. Cloister looks again until the approval ends |
| `Accepted` | The machine is kept for this node. The boot server fetches the installer when it does not have it. It has to begin before `expiresAt` of the approval |
| `Installing` | The machine has its data. The approval cannot be changed or taken back |
| `Installed` | The disk is written. The machine restarts, and the node is awaited |
| `Failed` | It is over, and the message says why. The machine needs a new approval |

**A machine has one destination.** While it is approved for hosted clusters (`spec.approved`), reserved for one, in
maintenance, or holds a node of one, it cannot become a node of this cluster. Once it is kept for this cluster, nobody can
approve it for hosted clusters.

**What is erased:** all of the disk that the approval names, by a name that lasts, its serial number and its size. When
another disk of the machine has the same serial number and size (two namespaces of one NVMe drive, some USB cases), only
a name under `/dev/disk/by-path` counts: any other can lead to the wrong one of the two after the next start. The
machine asks the boot server again before it starts the installer, and the installer asks once more before it writes. It
stops, with its disk as it was, when the approval was taken back or ended, the boot media was revoked or deleted, the
disk is not there or is another one, or the machine has less than 4 GiB of memory.

**An approval is for one start of the machine.** After a restart from the media the machine waits again, and needs a new
approval.

**When the installation stops,** the host says `Failed`. The installer reports all the time: without its first word for 10
minutes, or without another one for 20, it counts as stopped. The time that the boot server itself was away does not count.
The old content of the disk may be gone then. Start the machine from a boot media again and approve it again. Until the
installation counts as stopped, no start of that machine gets into the inventory.

**The wrong disk or the wrong machine?** Take the approval back while it is `Accepted`. While it is `Installing` and the
message of the host says that the machine *starts* the installer, the disk is still as it was: delete the **host**
(`kubectl -n cloister-system delete host ...`). The installer asks one last time before it writes, the answer is no, and
it stops.

**Afterwards** Cloister leaves the machine alone. It never erases it, also not when the node or the approval is deleted. If
the machine starts from the media by mistake, Cloister sends it on to its disk.

**At the end of its life** as a node, the host has to go before the machine can be used for something else. An hour after
somebody deleted the Node from the cluster, k4all's operator deletes the host. For a machine that was installed and never
became a node, an administrator of the cluster deletes it. The right for both is `delete` on
`nodeapprovals.k4all.cloister.magesgate.com`: `cloister-admin` cannot delete the host of a node of this cluster, or change its
`status.k4all`. After that, a start from a boot media makes the machine a new host that waits for approval.

**Who can read the join data.** Only the live system of the approved machine gets them, once, over HTTPS with Cloister's CA.
So it matters what that live system is. Start the machine from a media that you made, downloaded and wrote yourself: whoever
had it in their hands can read the join data. Cloister refuses what it can see:

- a media with `sshAuthorizedKeys`, or with other `kernelArguments` than `console=`. Take such a media for looking into a
  machine, and another one for nodes of this cluster;
- a media that was changed since it was made, or deleted and made again under the same name. Make a new one, and start the
  machine from it;
- a machine that started over the network, or through its baseboard controller. Its first files cross the network unchecked:
  firmware and iPXE use plain HTTP, and a baseboard controller does not know Cloister's CA. `status.startedFrom` of the host
  says `Media`, `Network` or `Baseboard`. In a network you trust, the request of k4all can say that such a start is wanted
  (`allowNetworkStart` of the approval).

Nobody has reported a real machine that was installed this way yet.

### Room and downloads

The boot server keeps the installer of one k4all release for each architecture, 1.2 GB, beside Fedora CoreOS. It fetches it
for the first approved machine, checks every file, and removes the older release when no machine needs it. A volume of 5 GiB
is enough for one architecture. For two, set `boot.storage.size` to 10Gi before the first installation. If the room is not
enough, the approval says how much is missing.

Behind a proxy, or with a private CA, make this ConfigMap in `cloister-system`. Each key is optional, and it counts for the
next download, of Fedora CoreOS too:

```yaml
apiVersion: v1
kind: ConfigMap
metadata: {name: cloister-boot-downloads, namespace: cloister-system}
data:
  httpsProxy: http://proxy.example:443
  noProxy: .example.com
  ca.crt: |
    -----BEGIN CERTIFICATE-----
```

Cloister's NetworkPolicy lets the boot server out to the ports 443 and 6443 only. For a proxy on another port, add a
NetworkPolicy of your own for the pods with `app.kubernetes.io/component: boot`.

## What is erased, and when

This is about nodes of hosted clusters. For a node of the k4all cluster see [above](#a-node-of-the-k4all-cluster-itself).

Cloister writes to a disk only when a person approved the host (or its media has `autoApprove`) **and** a pool took it.
Then everything on **one** disk is erased:

1. the disk in `spec.installDisk`, or in the pool's `installDisk`. If both name a different one, nothing happens;
2. if nobody chose: the smallest **empty** disk of 20 GB or more that is not removable;
3. if no disk is empty: the disk with data, but only when the machine has no other. With two or more, you must choose.

The machine finds the disk by its ID, not by a name like `sda`, which can change from one start to the next. If the
disk is not there, it stops.

### When a node leaves its pool

The host goes to `Releasing`, and **its approval ends**. The old system keeps running on the machine, and whoever was
root on that node still is. Cloister cannot see from outside what a machine runs: an old node can say that it is a
freshly started, erased machine. So after a release the host serves only the cluster whose node it ran, until
somebody outside the machine vouches for it.

**Before you make a pool smaller or delete it, power its machines off**, or do it right after. Then:

1. Start the machine from a Cloister boot media, by hand. A node that restarts itself proves nothing.
2. Its disk is erased, and the host is `Available` for its old cluster. That cluster can take it again without you.
3. For every other cluster, **approve the host again**. Do that only when you powered the machine off and started it
   from the media yourself. The host's message says so too.

With a BMC nobody has to do this: Cloister cuts the power, starts the machine from an ISO made for that one start, and
gives the approval back when the machine shows that ISO's token. It does that only for a host that was approved when
it was given back.

You must approve the host before anything is erased when it comes back from the network, when its media has ended,
or when you approved it again before the machine started from the media.

- Only the disk Cloister installed is erased. Erasing removes the signatures of all partitions, and tells the disk
  to drop its content. A hard disk cannot do that: its old data can still be found with special tools. Erase it
  yourself before you give the machine away.
- `wipeOnRelease: false` leaves the old node on the disk. The host is free for its old cluster at once, and for the
  others after your approval. The next installation erases the disk.
- The annotation `cloister.magesgate.com/approved-for` names the cluster that may still have the host. Cloister
  writes and removes it. Remove it yourself if that cluster must not get the machine back either.

## The node's system

Fedora CoreOS with SELinux on. The packages `kubelet`, `kubeadm` and `cri-o` come from the projects' own signed
repositories with `rpm-ostree`: it checks the signatures, labels the files and switches to the new system in one step.

The node does not take the signing keys from the package servers on trust. Cloister knows the fingerprints of the
keys of the Kubernetes project and of CRI-O, and a node installs nothing when a server sends another key. If a
project changes its key, new nodes stop with `The signing key from ... is not the one its project publishes` until
you update Cloister.

Automatic updates of Fedora CoreOS are off: they would restart nodes without draining them. A new node always gets the
newest system, so you update by replacing the nodes of the pool.

Nobody can sign in to a node, unless the pool has `sshAuthorizedKeys` (user `core`, or the pool's `sshUser`).

## Security

**Treat a boot media like a key.** Who has it can put a machine into your inventory. It holds an enrolment token and
Cloister's CA, and no access to any cluster.

- A new machine can do nothing but wait. It gets a node's credentials only after approval, and only the machine that
  a pool took. If the answer gets lost on the way, that machine can ask again. With its first word about the
  installation the credentials are deleted from this cluster, and nobody gets them a second time.
- With `autoApprove` this protection is gone: every machine that starts from the media is erased and gets into a
  cluster. Use it only for a short time, with `reservedFor`.
- **Revoke** a lost media (`spec.revoked: true`). At once nobody can download it, and no machine that starts from it
  gets in, not even a known one. A machine that is running from it at that moment stays in the inventory until it
  restarts: delete its host if you do not trust it. Nodes that already joined keep running.
- After its end, a media can enrol no new machines.
- A machine is known by its UUID, serial number and network card. Somebody who holds a valid media and knows these
  values of an approved machine can pretend to be that machine while it is off. Give the approval shortly before you
  use the machine, and revoke a media when you are done. A machine that is online cannot be replaced.
- A running node does not talk to the boot server, so somebody with a valid media can also enrol in its place. That
  gets them one answer, "start from your disk", and changes nothing: not the host, not its addresses, not its node.
- Another network card makes a machine a new host.

**An approval says that you trust the machine. It does not prove which system runs on it.** The boot server sees
serial numbers and a token, and both can be read by any system on that machine that has the media in its drive.
Your approval is the proof: give it for a machine you started from the media yourself. This matters most for a
machine that ran a node:

- Root on a node is root on the machine. As long as the old system runs it can do what the live system does:
  enrol, say that the disk is erased, and ask for the next node's join data. That is why a release ends the
  approval, and why the old cluster is the only one that gets the host back without you: its secrets were on that
  machine already.
- Take the stick out when the node runs, and revoke a media you do not need any more. Without a token the old system
  cannot enrol at all.
- A firewall on the node does not help: root on the node can change it. A rule outside the node does: if your nodes
  run in another network than the one machines start in, let only the start network reach the boot server (TCP 30443
  and 30080).
- With a BMC the proof does not depend on you: the power is cut before the ISO goes into the drive, and the ISO's
  token counts once. It holds as long as the machine obeys its BMC. Protect the firmware settings with a password,
  so that a node cannot change what the machine starts from.
- With `autoApprove` nobody vouches for anything: use it only for new machines, never while machines that ran nodes
  can still reach the media. A host that ran a node does not get its approval back from its media.

**Network starts are weaker.** Firmware and iPXE cannot check Cloister's certificate, so the first steps go over plain
HTTP: somebody in the same network can change what the machine starts. Use it in a network you trust, such as one for
management only. The token in a network start is good for one machine and 30 minutes. After the start, the agent uses
HTTPS with Cloister's CA. For a node of the k4all cluster such a start is refused, unless the approval wants it.

The boot server is the only part that strangers can reach. It cannot read other Secrets than its own, also not the
passwords of your BMCs.

Cloister's CA is renewed every 9 years. Make new media after that: the old ones do not know the new CA.

## When something does not work

| You see | Do this |
|---|---|
| The machine does not appear | Look at its screen. It must get an address and reach the address in `status.bootURL` |
| `this machine answered a moment ago from an earlier start` | Wait. After a quick restart it can come back after 3 minutes |
| `Offline` | The machine is off or runs something else. Start it from the media |
| `Failed` | Read the message of the host. It can be taken again after 10 minutes |
| `Releasing` does not end | Power the machine off and start it from a media. If the message asks for an approval, give it after that start |
| `Available`, but only for one cluster | The host ran a node of that cluster. Power it off, start it from a media, then approve it again |
| `this boot media was made for one start of one machine, and that start is over` | The machine started a second time from the ISO in its BMC's virtual drive. Ask for `boot-media` again, or take the ISO out |
| `BMCReady` is false after `boot-media` | Read its message. The BMC must be able to cut the power (`ForceOff`) and have a virtual CD drive |
| `k4all was not installed` | Read the rest of the message. Start the machine from a boot media, and approve it again in k4all |
| `installed`, and the node does not come | Look at the machine's screen: k4all's first start says there why it cannot join |
| Deleting a host does not end | It still runs a node. Make its pool smaller first |
