# Snapshots and restore

A snapshot is a copy of a hosted cluster's etcd: every object of the cluster, at one moment. It does not hold what is
on the disks of the nodes or in persistent volumes. For those, use a backup tool inside the cluster.

## Take snapshots

Turn them on in the cluster's settings, or in its spec:

```yaml
spec:
  etcd:
    snapshots: {enabled: true, schedule: "0 */6 * * *", keep: 8, size: 5Gi}
```

Take one at any moment, also with the schedule off. The value is any new text:

```sh
kubectl annotate hostedcluster demo cloister.magesgate.com/snapshot-now="$(date +%s)" --overwrite
```

The files are on a volume in the namespace of the control plane. They go when the cluster is deleted, and they are lost
with the disk of that volume: they help against mistakes inside the cluster, not against the loss of this cluster's
storage. `status.etcd.snapshots` lists them, the newest first:

```sh
kubectl get hostedcluster demo -o jsonpath='{range .status.etcd.snapshots[*]}{.name}{"\n"}{end}'
```

## Restore one

This takes the whole cluster back. Everything that was made or changed after the snapshot is lost, and the API server
is away for a minute or more. You must be an administrator of the cluster (see [access](access.md)).

```sh
kubectl annotate hostedcluster demo cloister.magesgate.com/restore-snapshot=etcd-20261217T154402Z.db
```

Cloister then works through these steps. `status.phase` is `Restoring`, and `status.etcd.restore` shows the step:

| Step | What happens | The cluster |
|---|---|---|
| Saving | The present state becomes a snapshot of its own, `before-restore-….db` | runs |
| Checking | A temporary etcd loads the snapshot. A damaged file ends the restore here | runs |
| Stopping | The API server stops, then etcd | stopped |
| Writing | Every etcd member gets the state of the snapshot | stopped |
| Starting | etcd and the API server start | comes back |

Programs on the nodes go on while the API server is away.

**Nodes.** A node that was there when the snapshot was taken connects again. A node that joined later is unknown to the
old state, so Cloister replaces it: what is on its disk is lost. Nodes removed since then disappear from the list.

**Undo.** Restore the `before-restore-….db` file. The last three are kept; the schedule does not remove them.

## When it does not work

- *It ended while Saving or Checking.* Nothing was stopped. `status.etcd.restore.message` says why.
- *It ended while Writing.* The cluster stays stopped, because a member may be half written. The logs of the Jobs
  `<cluster>-restore-…` in the namespace `cloister-<cluster>` say why. Then ask for this snapshot again, or for another.
- *etcd does not answer.* Then its present state cannot be saved, and Cloister refuses. If you want to give that state
  up, say so after the name:

  ```sh
  kubectl annotate hostedcluster demo "cloister.magesgate.com/restore-snapshot=etcd-20261217T154402Z.db without-saving"
  ```
- *The cluster is paused.* Cloister refuses. Resume it first.

Cloister removes the annotation as soon as it has read it. Events on the HostedCluster tell whether the request was
taken (`RestoreStarted`), refused (`RestoreRefused`), done (`RestoreCompleted`) or has failed (`RestoreFailed`).
