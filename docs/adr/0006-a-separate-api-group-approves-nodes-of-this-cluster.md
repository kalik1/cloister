# A separate API group approves nodes of the cluster that Cloister runs on

Date: 2026-12-30. Status: accepted.

On k4all, a machine that waits in Cloister can become a node of the management cluster itself. Whoever decides that gives
the machine the join data of that cluster, and with it a way to everything on it. Cloister's administrators look after
machines and hosted clusters, and are not administrators of the management cluster.

So the approval is not a field of the Host. It is an object of its own, `NodeApproval`, in an API group of its own,
`k4all.cloister.magesgate.com`. k4all's operator makes it, for a request that an administrator of the cluster made there.
No role of Cloister can write it, and neither can Cloister's controller or boot server: they follow it.

## Considered options

- A field of the Host with an admission policy that asks for another right. Rejected: `cloister-admin` has every verb on
  the group `cloister.magesgate.com`, and the machine's own status is there too. The rule would hold only as long as the
  policy does.
- A verb of its own on the Host. Rejected for the same reason: a new verb in that group is part of `*`.
- Cloister makes the join data itself. Rejected: it would need the right to make join tokens for the management cluster,
  and its boot server is the one part that strangers reach.

## Consequences

- RBAC alone keeps Cloister's administrators out. The Host's status, which they can write, is a lock and never a proof:
  before it gives anything out, the boot server compares the approval with its own record of the machine's start.
- An approval is for one start of one machine. A machine that starts again waits for a new one.
- The Host has two owners at different times. The rule that it has one destination is in the CRD, so the API server holds
  it for two writers at the same moment.
- The kickstart is made by k4all and given out once. Cloister fills in where the installer reports, and reads nothing else
  of it.
- Cloister never erases a machine that became such a node, and does not switch it off. To install it again, its Host is
  deleted and the machine starts from a boot media.
- The Host of such a machine is in the group that `cloister-admin` has every verb on, so an admission policy keeps it from
  him: whoever may delete a `NodeApproval` may delete that Host. k4all's operator does it when the Node is gone.
- The approval trusts what the machine runs. Cloister refuses a media that was changed or that lets people in, and a start
  over the network, unless the approval says that it is wanted. It cannot see what somebody did to a stick.
