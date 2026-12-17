package infra

import (
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

// escapes lists what would let a node pod reach the host or this cluster. It is the promise of docs/node-pods.md: a
// change that makes this test fail is a change of the security model, not of the test.
func escapes(pod *corev1.Pod) []string {
	var out []string
	bad := func(cond bool, what string) {
		if cond {
			out = append(out, what)
		}
	}
	s := pod.Spec
	bad(s.HostUsers == nil || *s.HostUsers, "no user namespace")
	bad(s.HostNetwork, "host network")
	bad(s.HostPID, "host processes")
	bad(s.HostIPC, "host IPC")
	bad(s.AutomountServiceAccountToken == nil || *s.AutomountServiceAccountToken, "service account token mounted")
	bad(s.ServiceAccountName != "", "a service account of its own")
	bad(s.EnableServiceLinks == nil || *s.EnableServiceLinks, "names of other Services in the environment")
	bad(s.SecurityContext == nil || s.SecurityContext.SeccompProfile == nil || s.SecurityContext.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault, "no seccomp")
	bad(s.SecurityContext == nil || s.SecurityContext.SELinuxOptions == nil || s.SecurityContext.SELinuxOptions.Type != "container_engine_t", "wrong SELinux type")
	bad(s.SecurityContext != nil && s.SecurityContext.SELinuxOptions != nil && s.SecurityContext.SELinuxOptions.Level != "", "fixed SELinux categories: nodes could share them")
	bad(s.SecurityContext != nil && len(s.SecurityContext.Sysctls) > 0, "sysctls set by the host")
	for _, v := range s.Volumes {
		ok := v.EmptyDir != nil || v.Secret != nil || v.PersistentVolumeClaim != nil
		bad(!ok, "volume "+v.Name+" is not an emptyDir, a Secret or a claim")
		bad(v.HostPath != nil, "host path")
		bad(v.Projected != nil, "projected volume (may hold a token)")
	}
	for _, c := range append(slices.Clone(s.InitContainers), s.Containers...) {
		sc := c.SecurityContext
		if sc == nil || sc.Capabilities == nil {
			out = append(out, c.Name+": default capabilities")
			continue
		}
		bad(sc.Privileged != nil && *sc.Privileged, c.Name+": privileged")
		bad(!slices.Equal(sc.Capabilities.Drop, []corev1.Capability{"ALL"}), c.Name+": does not drop all capabilities")
		for _, a := range sc.Capabilities.Add {
			bad(!slices.Contains(allowedCapabilities, a), c.Name+": capability "+string(a))
		}
		bad(sc.SeccompProfile != nil, c.Name+": its own seccomp profile")
		bad(sc.SELinuxOptions != nil, c.Name+": its own SELinux options")
		bad(len(c.VolumeDevices) > 0, c.Name+": block device")
		bad(c.Resources.Limits.Cpu().IsZero() || c.Resources.Limits.Memory().IsZero(), c.Name+": no limits")
		for _, p := range c.Ports {
			bad(p.HostPort != 0, c.Name+": host port")
		}
	}
	return out
}

// allowedCapabilities is written out again here, on purpose: adding one takes two edits.
var allowedCapabilities = []corev1.Capability{
	"SYS_ADMIN", "NET_ADMIN", "SYS_PTRACE", "AUDIT_WRITE", "CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "KILL", "MKNOD",
	"NET_BIND_SERVICE", "NET_RAW", "SETFCAP", "SETGID", "SETPCAP", "SETUID", "SYS_CHROOT",
}

func podFor(t *testing.T, parameters string) *corev1.Pod {
	t.Helper()
	p, err := parsePodParameters([]byte(parameters))
	if err != nil {
		t.Fatal(err)
	}
	pod, err := buildPod(testMachine(t, "pod", parameters), p)
	if err != nil {
		t.Fatal(err)
	}
	return pod
}

func TestNodePodIsHeldIn(t *testing.T) {
	for name, parameters := range map[string]string{
		"defaults":                      ``,
		"volume":                        `{"storageClassName":"fast","diskSize":"30Gi"}`,
		"runtime class":                 `{"runtimeClassName":"kata"}`,
		"own image":                     `{"image":"registry.example.org/node:1"}`,
		"unknown parameters do nothing": `{"privileged":true,"hostNetwork":true,"hostUsers":true,"serviceAccountName":"admin"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if got := escapes(podFor(t, parameters)); len(got) > 0 {
				t.Errorf("a node pod can get out: %s", strings.Join(got, "; "))
			}
		})
	}
}

// The check itself must see each hole.
func TestEscapesAreSeen(t *testing.T) {
	yes := true
	for name, open := range map[string]func(*corev1.Pod){
		"privileged":       func(p *corev1.Pod) { p.Spec.Containers[0].SecurityContext.Privileged = &yes },
		"host users":       func(p *corev1.Pod) { p.Spec.HostUsers = &yes },
		"host users unset": func(p *corev1.Pod) { p.Spec.HostUsers = nil },
		"host network":     func(p *corev1.Pod) { p.Spec.HostNetwork = true },
		"host processes":   func(p *corev1.Pod) { p.Spec.HostPID = true },
		"token":            func(p *corev1.Pod) { p.Spec.AutomountServiceAccountToken = nil },
		"token volume": func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "t", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{}}})
		},
		"host path": func(p *corev1.Pod) {
			p.Spec.Volumes = append(p.Spec.Volumes, corev1.Volume{Name: "h", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/dev"}}})
		},
		"capability": func(p *corev1.Pod) {
			c := p.Spec.Containers[0].SecurityContext.Capabilities
			c.Add = append(slices.Clone(c.Add), "SYS_MODULE")
		},
		"seccomp": func(p *corev1.Pod) { p.Spec.SecurityContext.SeccompProfile.Type = corev1.SeccompProfileTypeUnconfined },
		"SELinux": func(p *corev1.Pod) { p.Spec.SecurityContext.SELinuxOptions.Type = "spc_t" },
		"limits":  func(p *corev1.Pod) { p.Spec.Containers[0].Resources.Limits = nil },
	} {
		t.Run(name, func(t *testing.T) {
			pod := podFor(t, "")
			open(pod)
			if len(escapes(pod)) == 0 {
				t.Error("the isolation check did not notice")
			}
		})
	}
}
