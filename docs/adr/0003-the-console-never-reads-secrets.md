# The console never reads Secrets

Date: 2026-12-17. Status: accepted.

An administrator kubeconfig is a Secret of the control-plane namespace. If the console read it, each console user would need
the right to read Secrets there, CA key included.

The gateway, an aggregated API, stands between: it checks the user's right on the one hosted cluster (a
SubjectAccessReview), then forwards the request as `cloister:<user>`, read only or administrator, or signs a kubeconfig that
expires. Rights are plain RBAC on `gateway.cloister.magesgate.com`, and the hosted cluster's audit log names the person.
