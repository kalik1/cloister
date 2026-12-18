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
| Checking | A snapshot that runs is waited for, since it may remove old files. Then etcd's own tool reads the file. A missing or damaged file ends the restore here | runs |
| Stopping | The API server stops, then etcd | stopped |
| Writing | Every etcd member gets the file and checks it. etcd starts, and the members are compared | stopped |
| Starting | The API server starts | comes back |

Programs on the nodes go on while the API server is away.

**The members get the same.** Each member fetches the one file from a pod that runs Cloister's own image, over a
connection that both sides prove with a certificate of this cluster's etcd, and compares its SHA-256 checksum before
it touches the old data. When etcd runs again, Cloister asks every member for the hash of what it holds. Only if all
give the same hash at the same revision does the API server start. If not, the restore ends as failed and the cluster
stays stopped: an etcd whose members differ would answer differently from one request to the next.

**Revisions only grow.** Programs that watch the cluster remember the last revision they saw. So the restored state
starts above every revision the cluster has given out: above the one after the last restore, which is kept in
`status.etcd.restoredRevision`, and by a thousand for every second since 1970 above that or above the snapshot's own.
That holds whichever file is restored, and in whatever order.

**Nodes.** A node that was there when the snapshot was taken connects again. A node that joined later is unknown to the
old state, so Cloister replaces it: what is on its disk is lost. Nodes removed since then disappear from the list.

**Undo.** Restore the `before-restore-….db` file. The last three are kept; the schedule does not remove them.

## When it does not work

- *It ended while Saving or Checking.* Nothing was stopped. `status.etcd.restore.message` says why.
- *It ended while Stopping or Writing.* The cluster stays stopped, because a member may be half written or the members
  may differ. Only another restore starts it again. `status.etcd.restore.message` says why it ended and names the file
  that holds the state from before: the newest `before-restore-….db`. Ask for that file, or for the first one again,
  with the same annotation. The present state is not saved a second time. `status.etcd.restore.step` keeps the step
  the restore ended in, and the logs of the Jobs `<cluster>-restore-…` in the namespace `cloister-<cluster>` say more.
  A restore of a cluster that is stopped this way can end early too, when its file is damaged for example. It is then
  recorded as ended in Stopping, because the cluster is as stopped as before. The Jobs of the restore that failed are
  removed before the next one offers its file, so that none of them writes to a member a second time.
- *etcd does not answer.* Then its present state cannot be saved, and Cloister refuses. If you want to give that state
  up, say so after the name:

  ```sh
  kubectl annotate hostedcluster demo "cloister.magesgate.com/restore-snapshot=etcd-20261217T154402Z.db without-saving"
  ```
- *The cluster is paused.* Cloister refuses. Resume it first.
- *"The controller does not know Cloister's own image".* The controller was started by hand without `--image`. The
  chart sets it.

Cloister removes the annotation as soon as it has read it. Events on the HostedCluster tell whether the request was
taken (`RestoreStarted`), refused (`RestoreRefused`), done (`RestoreCompleted`) or has failed (`RestoreFailed`).
