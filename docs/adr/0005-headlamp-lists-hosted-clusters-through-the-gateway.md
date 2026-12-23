# Headlamp lists hosted clusters through the gateway

Date: 2026-12-23. Status: accepted.

People asked to manage a hosted cluster with Headlamp's own pages, from the Headlamp they already use. Headlamp
shows the clusters of its kubeconfig files, so somebody has to give it an entry for each hosted cluster.

An entry with the cluster's administrator kubeconfig would be the simple way, and the wrong one. Headlamp in a
cluster has no users of its own: whoever opens it would be administrator of the hosted cluster, the credential would
sit in Headlamp's namespace, and it could not be taken back (ADR 0003 says why the console reads no Secret).

So the entry holds no credential, and its address is the gateway's proxy of that cluster, at this cluster's own
API server. Headlamp sends the token the person signed in with; the API server checks it, and the gateway forwards
as that person, read only or as administrator. Rights stay plain RBAC on `gateway.cloister.magesgate.com`, they
end when they end here, and the hosted cluster's audit log names the person. The price: people sign in once more
for each listed cluster, with the same token, and Headlamp's home page says "Insufficient permissions" until they
do, because an anonymous call to an aggregated API is a 403.

What follows from it:

- The controller writes the list, a ConfigMap in Headlamp's namespace: `spec.access.listInHeadlamp` on the cluster
  is all a person sets. Headlamp's dynamic clusters (`-enable-dynamic-clusters`) would let the browser add
  clusters, but then anybody who reaches Headlamp makes its backend call an address of their choice. Headlamp's
  Cluster Inventory is alpha and wants a program that fetches a credential.
- Headlamp believes the list, and sends tokens where it says. The list is therefore the only thing the controller
  writes outside the namespaces of hosted clusters that could hand it this cluster. RBAC gives it the one ConfigMap
  by name (server-side apply, so the name is checked on a create too), and the admission policy
  `cloister-controller-headlamp` reads every line: only the gateway's address of a cluster, only the certificate
  authority of this cluster, never a credential, never the name Headlamp gives this cluster. The file is written
  one entry a line so that the policy can read it without a parser.
- Headlamp's sign-in asks the cluster one question with a POST (a SelfSubjectRulesReview). The gateway used to
  forward a POST only for administrators. It now forwards the three questions about oneself for readers too, and
  the roles of readers have `create hostedclusters/proxy` for that. `kubectl auth can-i` works for them as well.
- Headlamp reads the list again only with `-watch-plugins-changes`, and only from a ConfigMap mounted as a
  directory. k4all sets both. Tried on Headlamp 0.46: a change is seen within a minute.
