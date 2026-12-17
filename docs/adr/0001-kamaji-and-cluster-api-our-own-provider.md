# Kamaji and Cluster API, with an infrastructure provider of our own

Date: 2026-12-17. Status: accepted.

## Context

A hosted cluster needs a control plane as pods, and nodes that are created, joined, replaced and drained. Public projects do
much of it: Kamaji, k0smotron and HyperShift for the control plane; Cluster API for machines; the KubeVirt provider (CAPK) for VMs.

## Decision

- **Kamaji** makes the control planes. It runs upstream's images with kubeadm's phases, so nodes join with plain kubeadm.
  k0smotron would tie every node to k0s; HyperShift needs OpenShift. Kamaji publishes only edge builds for free: we pin one
  by tag, test it with each Cloister release, and keep it behind HostedCluster so that it could be replaced.
- **Cluster API core and its kubeadm bootstrap provider** make machines, rollouts, drains and health checks.
- **The infrastructure provider is ours.** A Cluster API cluster has one infrastructure kind, and we want VM, pod and
  physical nodes in the same cluster. We also want node workloads in a namespace without the control plane's keys; CAPK
  puts them together.
- **A control-plane provider of ours** (CloisterControlPlane) only reports Kamaji's state. Kamaji's own provider accepts a
  fixed list of infrastructure kinds.

## Consequences

Clouds still work through their Cluster API providers (NodeProvider of type ClusterAPI), one per hosted cluster. Cloister
must follow Cluster API's contract (v1beta2) and Kamaji's API; both are used as unstructured objects, and the engine chart
pins the versions they were tested with.
