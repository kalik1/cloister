package core

import (
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strings"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
)

// installScript puts containerd, kubeadm and the kubelet on Ubuntu and Debian.
//
//go:embed node/install.sh
var installScript string

const installPath = "/usr/local/lib/cloister/install.sh"

// Placeholders the infrastructure driver fills in: a template is the same for every machine.
const (
	placeholderName     = "CLOISTER_NODE_NAME"
	placeholderProvider = "CLOISTER_PROVIDER_ID"
	// cloudName is cloud-init's: an external provider knows the name only when the machine runs.
	cloudName = "{{ ds.meta_data.local_hostname }}"
)

// bootstrapSpec is the spec of the pool's KubeadmConfigTemplate.
func bootstrapSpec(p *v1.NodePool, provider *v1.NodeProvider, version string) map[string]any {
	args := map[string]string{}
	if len(p.Spec.Labels) > 0 {
		var pairs []string
		for _, k := range slices.Sorted(maps.Keys(p.Spec.Labels)) {
			pairs = append(pairs, k+"="+p.Spec.Labels[k])
		}
		args["node-labels"] = strings.Join(pairs, ",")
	}
	registration := map[string]any{"name": placeholderName}
	external := provider.Spec.Type == v1.ProviderClusterAPI
	if external {
		registration["name"] = cloudName
		args["cloud-provider"] = "external"
	} else {
		args["provider-id"] = placeholderProvider
	}
	if provider.Spec.Driver == v1.ProviderPod {
		// kubeadm looks for the kernel's configuration, which a container does not see.
		registration["ignorePreflightErrors"] = []any{"SystemVerification"}
	}
	var extra []any
	for _, k := range slices.Sorted(maps.Keys(args)) {
		extra = append(extra, map[string]any{"name": k, "value": args[k]})
	}
	registration["kubeletExtraArgs"] = extra
	if len(p.Spec.Taints) > 0 {
		var taints []any
		for _, t := range p.Spec.Taints {
			taint := map[string]any{"key": t.Key, "effect": string(t.Effect)}
			if t.Value != "" {
				taint["value"] = t.Value
			}
			taints = append(taints, taint)
		}
		registration["taints"] = taints
	}

	spec := map[string]any{"format": "cloud-config", "joinConfiguration": map[string]any{"nodeRegistration": registration}}
	var before []any
	if provider.Spec.Type == v1.ProviderBuiltIn && provider.Spec.Driver == v1.ProviderVM {
		spec["files"] = []any{map[string]any{"path": installPath, "owner": "root:root", "permissions": "0755", "content": installScript}}
		before = append(before, fmt.Sprintf("%s %s", installPath, version))
	}
	before = append(before, anySlice(provider.Spec.PreJoinCommands)...)
	if before = append(before, anySlice(p.Spec.PreJoinCommands)...); len(before) > 0 {
		spec["preKubeadmCommands"] = before
	}
	if len(p.Spec.PostJoinCommands) > 0 {
		spec["postKubeadmCommands"] = anySlice(p.Spec.PostJoinCommands)
	}
	if len(p.Spec.SSHAuthorizedKeys) > 0 {
		spec["users"] = []any{map[string]any{
			"name": "cloister", "shell": "/bin/bash", "sudo": "ALL=(ALL) NOPASSWD:ALL", "sshAuthorizedKeys": anySlice(p.Spec.SSHAuthorizedKeys),
		}}
	}
	return map[string]any{"template": map[string]any{"spec": spec}}
}
