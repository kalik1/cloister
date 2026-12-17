package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"text/template"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/gateway/grants"
)

//go:embed manifests/*.yaml
var manifestFiles embed.FS

const (
	// vxlanPort of the hosted pod networks. Not 4789 or 8472: the network plugin of this cluster uses one of them,
	// and Calico drops such packets when they come from a pod.
	vxlanPort = 14789
	// inventoryName is the ConfigMap in the hosted kube-system that remembers what Cloister installed.
	inventoryName = "cloister-addons"
	// reapplyAfter repairs what somebody changed by hand.
	reapplyAfter = 15 * time.Minute
)

// Names of the add-ons, in the order they are installed.
const (
	addonAccess       = "access"
	addonKubeProxy    = "kube-proxy"
	addonCalico       = "calico"
	addonFlannel      = "flannel"
	addonMetrics      = "metrics-server"
	addonLocalStorage = "local-storage"
	addonManifests    = "manifests"
	addonAutoscaler   = "autoscaler"
)

var addonVersions = map[string]string{addonCalico: "v3.32.4", addonFlannel: "v0.28.11", addonMetrics: "v0.9.1", addonLocalStorage: "v0.0.39"}

// addonData fills the manifests.
type addonData struct {
	Version, Server, PodCIDR string
	VXLANPort                int
}

// addon is a set of objects kept applied in the hosted cluster.
type addon struct {
	Name, Version string
	Objects       []*unstructured.Unstructured
}

// objectRef is enough to find an object again, to delete it.
type objectRef struct {
	Group     string `json:"group,omitempty"`
	Version   string `json:"version"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}

// inventoryEntry is what the hosted cluster has of an add-on.
type inventoryEntry struct {
	Hash    string      `json:"hash"`
	Objects []objectRef `json:"objects"`
}

// addonMemory remembers when each cluster's add-ons were last applied by this process.
type addonMemory struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (m *addonMemory) due(key string, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return now.Sub(m.last[key]) > reapplyAfter
}

func (m *addonMemory) done(key string, now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.last == nil {
		m.last = map[string]time.Time{}
	}
	m.last[key] = now
}

func (m *addonMemory) forget(cluster string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.last {
		if strings.HasPrefix(k, cluster+"/") {
			delete(m.last, k)
		}
	}
}

// wantedAddons are the add-ons of the spec, rendered.
func (r *clusterRun) wantedAddons(ctx context.Context) ([]addon, error) {
	data := addonData{
		Version: r.version(), Server: fmt.Sprintf("https://%s:%d", r.endpoint.Address, r.endpoint.Port),
		PodCIDR: r.hc.Spec.Networking.PodCIDR, VXLANPort: vxlanPort,
	}
	var out []addon
	access := addon{Name: addonAccess}
	for _, o := range grants.Hosted() {
		u, err := toUnstructured(r.Scheme(), o)
		if err != nil {
			return nil, err
		}
		access.Objects = append(access.Objects, u)
	}
	out = append(out, access)

	names := []string{addonKubeProxy}
	switch r.hc.Spec.Networking.CNI {
	case v1.CNICalico:
		names = append(names, addonCalico)
	case v1.CNIFlannel:
		names = append(names, addonFlannel)
	}
	if on := r.hc.Spec.Addons.MetricsServer; on == nil || *on {
		names = append(names, addonMetrics)
	}
	if r.hc.Spec.Addons.LocalStorage {
		names = append(names, addonLocalStorage)
	}
	if r.wantsAutoscaler() {
		names = append(names, addonAutoscaler)
	}
	for _, name := range names {
		objs, err := renderManifest(name, data)
		if err != nil {
			return nil, err
		}
		out = append(out, addon{Name: name, Version: firstOf(addonVersions[name], r.version()), Objects: objs})
	}
	users, err := r.userManifests(ctx)
	if err != nil {
		return out, err
	}
	return append(out, users), nil
}

func renderManifest(name string, data addonData) ([]*unstructured.Unstructured, error) {
	raw, err := manifestFiles.ReadFile("manifests/" + name + ".yaml")
	if err != nil {
		return nil, err
	}
	// Other delimiters: CRDs and scripts contain {{ }} of their own.
	t, err := template.New(name).Delims("<<", ">>").Option("missingkey=error").Parse(string(raw))
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := t.Execute(&b, data); err != nil {
		return nil, err
	}
	return decodeYAML(b.Bytes())
}

// decodeYAML reads the objects of a YAML text with any number of documents.
func decodeYAML(raw []byte) ([]*unstructured.Unstructured, error) {
	var out []*unstructured.Unstructured
	d := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(raw), 4096)
	for {
		u := &unstructured.Unstructured{}
		err := d.Decode(u)
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if len(u.Object) == 0 {
			continue
		}
		if u.GetKind() == "" || u.GetAPIVersion() == "" || u.GetName() == "" {
			return nil, fmt.Errorf("a document has no apiVersion, kind or metadata.name")
		}
		out = append(out, u)
	}
}

// userManifests collects the ConfigMaps the user names.
func (r *clusterRun) userManifests(ctx context.Context) (addon, error) {
	a := addon{Name: addonManifests}
	for _, ref := range r.hc.Spec.Addons.Manifests {
		cm := &corev1.ConfigMap{}
		err := r.Get(ctx, client.ObjectKey{Namespace: r.cpNS(), Name: ref.ConfigMapName}, cm)
		if absent(err) {
			return a, &specError{Field: "addons.manifests", Text: fmt.Sprintf("there is no ConfigMap %s in namespace %s", ref.ConfigMapName, r.cpNS())}
		}
		if err != nil {
			return a, err
		}
		keys := make([]string, 0, len(cm.Data))
		for k := range cm.Data {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			objs, err := decodeYAML([]byte(cm.Data[k]))
			if err != nil {
				return a, &specError{Field: "addons.manifests", Text: fmt.Sprintf("ConfigMap %s, key %s: %s", ref.ConfigMapName, k, err)}
			}
			a.Objects = append(a.Objects, objs...)
		}
	}
	return a, nil
}

func (a addon) hash() string {
	raw, _ := json.Marshal(a.Objects) // maps of plain values always marshal
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func (a addon) refs() []objectRef {
	var out []objectRef
	for _, o := range a.Objects {
		g := o.GroupVersionKind()
		out = append(out, objectRef{Group: g.Group, Version: g.Version, Kind: g.Kind, Namespace: o.GetNamespace(), Name: o.GetName()})
	}
	return out
}

// applyAddons installs, repairs and removes add-ons, and reports each.
func (r *clusterRun) applyAddons(ctx context.Context, hc client.Client) error {
	wanted, wantErr := r.wantedAddons(ctx)
	if wantErr != nil && !isSpecError(wantErr) {
		return wantErr
	}
	inv, err := readInventory(ctx, hc)
	if err != nil {
		return fmt.Errorf("read the list of add-ons: %w", err)
	}
	if err := r.refuseNetworkChange(inv); err != nil {
		wantErr = errors.Join(wantErr, err)
		wanted = slices.DeleteFunc(wanted, func(a addon) bool { return a.Name == addonCalico || a.Name == addonFlannel })
	}
	before, _ := json.Marshal(inv)
	statuses := []v1.AddonStatus{}
	keep := map[string]bool{}
	now := time.Now()
	for _, a := range wanted {
		keep[a.Name] = true
		st := v1.AddonStatus{Name: a.Name, Version: a.Version}
		key := r.hc.Name + "/" + a.Name
		if inv[a.Name].Hash != a.hash() || r.addons.due(key, now) {
			if err := applyAddon(ctx, hc, a, inv); err != nil {
				st.Message = err.Error()
				statuses = append(statuses, st)
				r.waiting = true
				continue
			}
			r.addons.done(key, now)
		}
		st.Ready, st.Message = addonState(ctx, hc, a)
		if len(a.Objects) > 0 {
			statuses = append(statuses, st)
		}
	}
	if wantErr == nil {
		// Only with a full list is it known what is no longer wanted.
		for name, entry := range inv {
			if !keep[name] {
				if err := deleteRefs(ctx, hc, entry.Objects); err != nil {
					return fmt.Errorf("remove the add-on %s: %w", name, err)
				}
				delete(inv, name)
			}
		}
	}
	if after, _ := json.Marshal(inv); string(after) != string(before) {
		if err := writeInventory(ctx, hc, inv); err != nil {
			return err
		}
	}
	r.hc.Status.Addons = statuses
	r.addonsCondition(wantErr)
	return nil
}

func applyAddon(ctx context.Context, c client.Client, a addon, inv map[string]inventoryEntry) error {
	for _, o := range a.Objects {
		if err := apply(ctx, c, o); err != nil {
			return err
		}
	}
	refs := a.refs()
	var gone []objectRef
	for _, old := range inv[a.Name].Objects {
		if !slices.Contains(refs, old) {
			gone = append(gone, old)
		}
	}
	if err := deleteRefs(ctx, c, gone); err != nil {
		return err
	}
	inv[a.Name] = inventoryEntry{Hash: a.hash(), Objects: refs}
	return nil
}

func deleteRefs(ctx context.Context, c client.Client, refs []objectRef) error {
	// Backwards: a namespace comes before what is in it.
	for _, ref := range slices.Backward(refs) {
		u := newObject(schema.GroupVersionKind{Group: ref.Group, Version: ref.Version, Kind: ref.Kind}, ref.Namespace, ref.Name)
		if err := c.Delete(ctx, u, client.PropagationPolicy("Background")); err != nil && !absent(err) {
			return err
		}
	}
	return nil
}

// refuseNetworkChange: two network plugins on a node break its pods, and nothing cleans the first one's rules.
func (r *clusterRun) refuseNetworkChange(inv map[string]inventoryEntry) error {
	for name, cni := range map[string]v1.CNIType{addonCalico: v1.CNICalico, addonFlannel: v1.CNIFlannel} {
		if _, installed := inv[name]; installed && r.hc.Spec.Networking.CNI != cni {
			return &specError{Field: "networking.cni", Text: fmt.Sprintf("the cluster runs %s and cannot change its pod network: set it back", cni)}
		}
	}
	return nil
}

// addonState looks at the add-on's workloads.
func addonState(ctx context.Context, c client.Client, a addon) (bool, string) {
	for _, o := range a.Objects {
		key := client.ObjectKeyFromObject(o)
		switch o.GetKind() {
		case "DaemonSet":
			d := &appsv1.DaemonSet{}
			if err := c.Get(ctx, key, d); err != nil {
				return false, err.Error()
			}
			if d.Status.ObservedGeneration < d.Generation || d.Status.NumberAvailable < d.Status.DesiredNumberScheduled {
				return false, fmt.Sprintf("%s runs on %d of %d nodes", d.Name, d.Status.NumberAvailable, d.Status.DesiredNumberScheduled)
			}
		case "Deployment":
			d := &appsv1.Deployment{}
			if err := c.Get(ctx, key, d); err != nil {
				return false, err.Error()
			}
			if d.Status.AvailableReplicas < 1 {
				return false, d.Name + " waits for a node to run on"
			}
		}
	}
	return true, ""
}

// addonsCondition: without nodes no add-on can run, and that is no fault.
func (r *clusterRun) addonsCondition(wantErr error) {
	if wantErr != nil {
		r.condition(v1.ConditionAddonsReady, false, "CannotApply", "%s", wantErr)
		r.remark = firstOf(r.remark, wantErr.Error())
		return
	}
	var bad []string
	for _, a := range r.hc.Status.Addons {
		if !a.Ready {
			bad = append(bad, a.Name+" ("+a.Message+")")
		}
	}
	switch {
	case len(bad) == 0:
		r.condition(v1.ConditionAddonsReady, true, "Ready", "Every add-on runs")
	case r.hc.Status.Nodes.Ready == 0:
		r.condition(v1.ConditionAddonsReady, false, "NoNodes", "The add-ons are installed and wait for a node")
	default:
		r.waiting = true
		r.condition(v1.ConditionAddonsReady, false, "NotReady", "Not ready: %s", strings.Join(bad, ", "))
	}
}

func readInventory(ctx context.Context, c client.Client) (map[string]inventoryEntry, error) {
	cm := &corev1.ConfigMap{}
	out := map[string]inventoryEntry{}
	err := c.Get(ctx, client.ObjectKey{Namespace: "kube-system", Name: inventoryName}, cm)
	if absent(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for name, raw := range cm.Data {
		var e inventoryEntry
		if json.Unmarshal([]byte(raw), &e) == nil { // an unreadable entry is applied again
			out[name] = e
		}
	}
	return out, nil
}

func writeInventory(ctx context.Context, c client.Client, inv map[string]inventoryEntry) error {
	data := map[string]string{}
	for name, e := range inv {
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		data[name] = string(raw)
	}
	return apply(ctx, c, &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: inventoryName, Namespace: "kube-system", Labels: map[string]string{v1.LabelManaged: v1.ManagedBy}},
		Data:       data,
	})
}
