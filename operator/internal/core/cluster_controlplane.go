package core

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// getControlPlane reads Kamaji's object. nil: there is none yet.
func (r *clusterRun) getControlPlane(ctx context.Context) (*unstructured.Unstructured, error) {
	u := newObject(gvkTenantControlPlane, r.cpNS(), tcpName(r.hc.Name))
	err := r.Get(ctx, client.ObjectKeyFromObject(u), u)
	if absent(err) {
		return nil, nil
	}
	return u, err
}

// controlPlaneState is what Kamaji reports.
type controlPlaneState struct {
	// Phase is Kamaji's: Provisioning, Upgrading, Ready, NotReady, ...
	Phase    string
	Version  string
	Ready    bool
	Replicas int32
}

func readControlPlane(tcp *unstructured.Unstructured) controlPlaneState {
	if tcp == nil {
		return controlPlaneState{Phase: "Provisioning"}
	}
	s := controlPlaneState{}
	s.Phase, _, _ = unstructured.NestedString(tcp.Object, "status", "kubernetesResources", "version", "status")
	s.Version, _, _ = unstructured.NestedString(tcp.Object, "status", "kubernetesResources", "version", "version")
	s.Replicas = int32(nestedInt(tcp.Object, "status", "kubernetesResources", "deployment", "readyReplicas"))
	s.Ready = (s.Phase == "Ready" || s.Phase == "WriteLimited") && s.Replicas > 0
	return s
}

// controlPlane is Kamaji's object for the cluster, at the given version.
func controlPlane(hc *v1.HostedCluster, e *endpoint, ver string, managementCIDRs []string) (client.Object, error) {
	rel, err := releaseFor(ver)
	if err != nil {
		return nil, err
	}
	dns, err := nthAddress(hc.Spec.Networking.ServiceCIDR, 10)
	if err != nil {
		return nil, err
	}
	deployment, err := controlPlaneDeployment(hc)
	if err != nil {
		return nil, err
	}
	konnectivity := map[string]any{"port": int64(e.KonnectivityPort), "version": rel.Konnectivity}
	if err := setTyped(konnectivity, "securityContext", restrictedContainer()); err != nil {
		return nil, err
	}
	if err := setTyped(konnectivity, "resources", withDefaults(corev1.ResourceRequirements{}, "50m", "64Mi")); err != nil {
		return nil, err
	}
	service, network := controlPlaneService(hc, e, managementCIDRs)
	network["dnsServiceIPs"] = []any{dns}

	u := newObject(gvkTenantControlPlane, v1.ControlPlaneNamespace(hc.Name), tcpName(hc.Name))
	u.SetLabels(clusterLabels(hc.Name, roleControlPlane))
	u.SetAnnotations(map[string]string{annotationEndpointType: string(e.Type)})
	u.Object["spec"] = map[string]any{
		"dataStore":      dataStoreName(hc.Name),
		"controlPlane":   map[string]any{"deployment": deployment, "service": service},
		"networkProfile": network,
		"kubernetes": map[string]any{
			"version": ver,
			// The other usual ones are on by default. NodeRestriction keeps a node from changing other nodes.
			"admissionControllers": []any{"NodeRestriction"},
			"kubelet": map[string]any{
				"preferredAddressTypes": []any{"InternalIP", "ExternalIP", "Hostname"},
				"configurationJSONPatches": []any{
					// "add" also replaces; "replace" fails when Kamaji leaves the field out.
					map[string]any{"op": "add", "path": "/cgroupDriver", "value": "systemd"},
					// Kubelets ask for a certificate the cluster trusts instead of signing their own: see csr.go.
					map[string]any{"op": "add", "path": "/serverTLSBootstrap", "value": true},
				},
			},
		},
		"addons": map[string]any{
			"coreDNS": map[string]any{},
			"konnectivity": map[string]any{
				"server": konnectivity,
				// On the node's own network it works before the pod network does, and also without one.
				"agent": map[string]any{
					"version": rel.Konnectivity, "mode": "DaemonSet", "hostNetwork": true,
					"tolerations": []any{map[string]any{"operator": "Exists"}},
					"resources":   map[string]any{"requests": map[string]any{"cpu": "10m", "memory": "32Mi"}},
				},
			},
		},
	}
	return u, nil
}

// controlPlaneProbes are the probes of the API server, the controller manager and the scheduler, with the values
// kubeadm uses. Kamaji's own give an answer one second and restart the container after three failures: on a machine
// whose disk stops for a second or two, every replica fails them at the same moment and all are restarted together,
// which takes the API away for most of a minute.
func controlPlaneProbes() map[string]any {
	probe := func(period, failures int64) map[string]any {
		return map[string]any{"timeoutSeconds": int64(15), "periodSeconds": period, "failureThreshold": failures}
	}
	return map[string]any{"startup": probe(10, 24), "liveness": probe(10, 8), "readiness": probe(5, 3)}
}

func controlPlaneDeployment(hc *v1.HostedCluster) (map[string]any, error) {
	cp := hc.Spec.ControlPlane
	d := map[string]any{
		"replicas":     int64(cp.Replicas),
		"strategy":     map[string]any{"type": "RollingUpdate", "rollingUpdate": map[string]any{"maxUnavailable": int64(0), "maxSurge": "100%"}},
		"nodeSelector": anyMap(cp.NodeSelector),
		// Otherwise the token of the namespace's default account would be mounted.
		"automountServiceAccountToken": false,
		"podAdditionalMetadata":        map[string]any{"labels": anyMap(clusterLabels(hc.Name, roleControlPlane))},
		"probes":                       controlPlaneProbes(),
		"extraArgs": map[string]any{
			"apiServer":         anySlice(apiServerArgs(cp)),
			"controllerManager": anySlice(append([]string{"--profiling=false"}, cp.ControllerManager.ExtraArgs...)),
			"scheduler":         anySlice(append([]string{"--profiling=false"}, cp.Scheduler.ExtraArgs...)),
		},
	}
	server := restrictedContainer()
	// The kube-apiserver program carries this capability as a file attribute: without it in the bounding set the
	// kernel refuses to start it.
	server.Capabilities.Add = []corev1.Capability{"NET_BIND_SERVICE"}
	for path, v := range map[string]any{
		"tolerations":                                 cp.Tolerations,
		"topologySpreadConstraints":                   spread(controlPlaneSelector(hc.Name)),
		"podSecurityContext":                          restrictedPod(),
		"resources.apiServer":                         withDefaults(cp.APIServer.Resources, "250m", "512Mi"),
		"resources.controllerManager":                 withDefaults(cp.ControllerManager.Resources, "100m", "128Mi"),
		"resources.scheduler":                         withDefaults(cp.Scheduler.Resources, "50m", "64Mi"),
		"containerSecurityContexts.apiServer":         server,
		"containerSecurityContexts.controllerManager": restrictedContainer(),
		"containerSecurityContexts.scheduler":         restrictedContainer(),
	} {
		if err := setTyped(d, path, v); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// controlPlaneService is how Kamaji publishes the API server, and the network it announces.
func controlPlaneService(hc *v1.HostedCluster, e *endpoint, managementCIDRs []string) (service, network map[string]any) {
	want := hc.Spec.Endpoint
	metadata := map[string]any{"labels": anyMap(clusterLabels(hc.Name, roleControlPlane))}
	service = map[string]any{"serviceType": "ClusterIP", "additionalMetadata": metadata}
	network = map[string]any{
		"port": int64(e.Port), "podCidr": hc.Spec.Networking.PodCIDR, "serviceCidr": hc.Spec.Networking.ServiceCIDR,
		"clusterDomain": hc.Spec.Networking.DNSDomain, "certSANs": anySlice(certSANs(hc, e)),
	}
	switch e.Type {
	case v1.EndpointNodePort:
		service["serviceType"] = "NodePort"
		network["address"] = e.Address
	case v1.EndpointLoadBalancer:
		service["serviceType"] = "LoadBalancer"
		if want.Address != "" {
			network["address"] = want.Address
			metadata["annotations"] = map[string]any{"metallb.io/loadBalancerIPs": want.Address}
		}
		if want.LoadBalancerClass != "" {
			network["loadBalancerClass"] = want.LoadBalancerClass
		}
		if len(want.AllowedCIDRs) > 0 {
			// The cluster's own nodes come from this cluster's networks: they must stay allowed.
			ranges, _ := normalizeCIDRs(append(append([]string{}, want.AllowedCIDRs...), managementCIDRs...))
			network["loadBalancerSourceRanges"] = anySlice(ranges)
		}
	}
	return service, network
}

func certSANs(hc *v1.HostedCluster, e *endpoint) []string {
	var out []string
	seen := map[string]bool{"": true}
	for _, s := range append([]string{e.Hostname, hc.Spec.Endpoint.Address}, hc.Spec.ControlPlane.ExtraCertSANs...) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// apiServerArgs are the flags that do not come from Kamaji: sign-in, then the user's own.
func apiServerArgs(cp v1.ControlPlaneSpec) []string {
	args := []string{"--profiling=false"}
	if o := cp.OIDC; o != nil {
		for _, f := range []struct{ flag, value string }{
			{"--oidc-issuer-url", o.IssuerURL}, {"--oidc-client-id", o.ClientID}, {"--oidc-username-claim", o.UsernameClaim},
			{"--oidc-username-prefix", o.UsernamePrefix}, {"--oidc-groups-claim", o.GroupsClaim}, {"--oidc-groups-prefix", o.GroupsPrefix},
		} {
			if f.value != "" {
				args = append(args, f.flag+"="+f.value)
			}
		}
	}
	return append(args, cp.APIServer.ExtraArgs...)
}

// applyControlPlane makes or updates Kamaji's object and what surrounds it.
func (r *clusterRun) applyControlPlane(ctx context.Context) error {
	tcp, err := controlPlane(r.hc, r.endpoint, r.version(), r.platform().ManagementCIDRs)
	if err != nil {
		return err
	}
	objs := []client.Object{tcp}
	if r.hc.Spec.ControlPlane.Replicas > 1 {
		objs = append(objs, disruptionBudget(r.hc.Name, r.cpNS(), tcpName(r.hc.Name), controlPlaneSelector(r.hc.Name)))
	}
	if r.endpoint.Type == v1.EndpointPassthrough {
		objs = append(objs, ingressRoute(r.hc.Name, r.endpoint))
	}
	return apply(ctx, r.Client, objs...)
}
