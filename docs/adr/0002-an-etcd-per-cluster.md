# An etcd for each hosted cluster

Date: 2026-12-17. Status: accepted.

Kamaji can keep many control planes in one etcd, apart by key prefix and etcd users. It costs less memory. But a mistake in the
prefix or the user mapping shows one tenant's Secrets to another (Kamaji had such a defect: CVE-2026-62246), one tenant can
fill the database of all, and a snapshot restores everybody at once.

So every HostedCluster gets an etcd of its own, with its own CA, in its control-plane namespace. It costs about 50 MB of memory
and one volume per cluster. Snapshots, size and restores are per cluster.
