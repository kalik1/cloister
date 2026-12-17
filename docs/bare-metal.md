# Physical machines

Any machine can become a node of a hosted cluster. You start it once from a Cloister boot media, a USB stick or the
network. It appears in the inventory, you approve it, and a node pool takes it.

Cloister does not touch your DHCP server, and it erases nothing before you approve the machine.

## What you need

- A machine with x86_64 or aarch64, 4 GB of memory or more, and a fixed disk of 20 GB or more. For a network start
  it needs about 6 GB: the live system is then kept in memory.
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

Machines find the boot server at the node's address, port 30443 (HTTPS) and 30080 (HTTP, for network starts only).
Behind another name or address, set `spec.metal.externalURL`. `status.bootURL` shows the address in use.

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

## 3. Approve it

The machine appears under **Hosts** as `Discovered`, about a minute after its start. Its screen shows the same name.
Check that it is your machine (serial number, network cards, disks), and look at the disk that will be erased.

```sh
kubectl -n cloister-system get hosts
kubectl -n cloister-system patch host host-3b877dbab6 --type=merge -p '{"spec":{"approved":true}}'
```

Set before you approve, if you need it: `hostname`, `installDisk`, a fixed address in `network`, and `reservedFor`.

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

**Leave the stick in or take it out, both work.** If the machine starts from the media again, Cloister knows it and
sends it on to its disk. That makes each start a minute or two longer, and up to 3 minutes more when the machine
restarted a moment ago. So put the disk first in the boot order when the node runs. A machine that always starts
from the network also needs the boot server for every start.

An update of a pool needs a free host for the new node, unless you set `rollout.maxSurge: 0` and
`rollout.maxUnavailable: 1`.

## What is erased, and when

Cloister writes to a disk only when a person approved the host (or its media has `autoApprove`) **and** a pool took it.
Then everything on **one** disk is erased:

1. the disk in `spec.installDisk`, or in the pool's `installDisk`. If both name a different one, nothing happens;
2. if nobody chose: the smallest **empty** disk of 20 GB or more that is not removable;
3. if no disk is empty: the disk with data, but only when the machine has no other. With two or more, you must choose.

The machine finds the disk by its ID, not by a name like `sda`, which can change from one start to the next. If the
disk is not there, it stops.

When a node leaves its pool, the host goes to `Releasing`. Its disk is erased at the next start from a media, then the
host is `Available` again. With a BMC, Cloister starts the machine itself. Only the disk Cloister installed is erased.
After a start from the network, or from a media that has ended, you must approve the host again first.

- Erasing removes the signatures of all partitions, and tells the disk to drop its content. A hard disk cannot do
  that: its old data can still be found with special tools. Erase it yourself before you give the machine away.
- Until that start the old system keeps running. Its node is gone from the cluster and gets no work, but
  **turn the machine off if you do not start it from a media soon**.
- `wipeOnRelease: false` leaves the old node on the disk and makes the host available at once. The next installation
  erases it.

## The node's system

Fedora CoreOS with SELinux on. The packages `kubelet`, `kubeadm` and `cri-o` come from the projects' own signed
repositories with `rpm-ostree`: it checks the signatures, labels the files and switches to the new system in one step.

Automatic updates of Fedora CoreOS are off: they would restart nodes without draining them. A new node always gets the
newest system, so you update by replacing the nodes of the pool.

Nobody can sign in to a node, unless the pool has `sshAuthorizedKeys` (user `core`, or the pool's `sshUser`).

## Security

**Treat a boot media like a key.** Who has it can put a machine into your inventory. It holds an enrolment token and
Cloister's CA, and no access to any cluster.

- A new machine can do nothing but wait. It gets a node's credentials only after approval, once, and only the machine
  that a pool took.
- With `autoApprove` this protection is gone: every machine that starts from the media is erased and gets into a
  cluster. Use it only for a short time, with `reservedFor`.
- **Revoke** a lost media (`spec.revoked: true`). At once nobody can download it, and no machine that starts from it
  gets in, not even a known one. A machine that is running from it at that moment stays in the inventory until it
  restarts: delete its host if you do not trust it. Nodes that already joined keep running.
- After its end, a media can enrol no new machines.
- A machine is known by its UUID, serial number and network card. Somebody who holds a valid media and knows these
  values of an approved machine can pretend to be that machine while it is off. Give the approval shortly before you
  use the machine, and revoke a media when you are done. A machine that is online cannot be replaced.
- Another network card makes a machine a new host.

**Network starts are weaker.** Firmware and iPXE cannot check Cloister's certificate, so the first steps go over plain
HTTP: somebody in the same network can change what the machine starts. Use it in a network you trust, such as one for
management only. The token in a network start is good for one machine and 30 minutes. After the start, the agent uses
HTTPS with Cloister's CA.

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
| `Releasing` does not end | Start the machine from a media. If the media has ended or it was a network start, approve the host again: the approval was withdrawn |
| Deleting a host does not end | It still runs a node. Make its pool smaller first |
