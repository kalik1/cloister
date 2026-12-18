package infra

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utiljson "k8s.io/apimachinery/pkg/util/json"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/yaml"

	infrav1 "github.com/kalik1/cloister/operator/api/infrastructure/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/cloudconfig"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// golden compares an object with testdata/<name>.yaml. "go test ./internal/infra -update" rewrites the files: read
// the difference before you commit it.
func golden(t *testing.T, name string, obj any) {
	t.Helper()
	got, err := yaml.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", name+".yaml")
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("%s changed. If that is wanted, run the test with -update. Got:\n%s", path, got)
	}
}

func vmFor(t *testing.T, parameters string, persistent bool) *unstructured.Unstructured {
	t.Helper()
	p, err := parseVMParameters([]byte(parameters))
	if err != nil {
		t.Fatal(err)
	}
	return buildVM(testMachine(t, "vm", parameters), p, persistent)
}

func TestVMObjects(t *testing.T) {
	golden(t, "vm-volume", vmFor(t, `{"cores":4,"memory":"8Gi","diskSize":"40Gi","storageClassName":"fast","volumeMode":"Block"}`, true))
	golden(t, "vm-no-storage", vmFor(t, ``, false))
	golden(t, "vm-network", vmFor(t, `{"network":"lan/br0","cpuModel":"host-passthrough","dedicatedCPU":true,"evictionStrategy":"LiveMigrate"}`, true))
}

// A node VM must get nothing of this cluster: no token, no host device, no file system of the host.
func TestNodeVMIsHeldIn(t *testing.T) {
	for _, persistent := range []bool{true, false} {
		vm := vmFor(t, `{"network":"lan/br0"}`, persistent)
		raw, err := json.Marshal(vm.Object)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"serviceAccount", "hostDisk", "hostDevices", "gpus", "filesystems", "configMap", "downwardAPI", "hostNetwork", "BEGIN", "kubeadm"} {
			if strings.Contains(string(raw), `"`+bad) || (bad == "kubeadm" || bad == "BEGIN") && strings.Contains(string(raw), bad) {
				t.Errorf("the VM object has %s", bad)
			}
		}
	}
}

func TestVMUserData(t *testing.T) {
	m := testMachine(t, "vm", "")
	for _, persistent := range []bool{true, false} {
		raw, err := vmUserData(m, persistent)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := cloudconfig.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		join := string(cfg.Files[0].Content)
		if !strings.Contains(join, "name: "+m.Name) || !strings.Contains(join, "value: cloister://vm/demo/"+m.Name) {
			t.Errorf("placeholders: %s", join)
		}
		if got := len(cfg.BootCommands) > 0; got == persistent {
			t.Errorf("persistent=%v, data disk commands=%v", persistent, got)
		}
		if n := len(cfg.RunCommands); n != 3 || !strings.Contains(cfg.RunCommands[2].Shell, "qemu-guest-agent") {
			t.Errorf("the guest agent must come after the join: %v", cfg.RunCommands)
		}
	}
}

func TestVMParameters(t *testing.T) {
	for in, want := range map[string]string{
		``:                                   "",
		`{"cores":0}`:                        "cores is 0",
		`{"memory":"512Mi"}`:                 "at least 1Gi",
		`{"memory":"lots"}`:                  "not a quantity",
		`{"diskSize":"2Gi"}`:                 "at least 8Gi",
		`{"volumeMode":"File"}`:              "neither Filesystem nor Block",
		`{"network":"br0"}`:                  "",
		`{"network":"a/b,c/d"}`:              "namespace/name",
		`{"network":"a/b@eth1"}`:             "namespace/name",
		`{"network":"a/b"}`:                  "",
		`{"evictionStrategy":"Evict"}`:       "neither None nor LiveMigrate",
		`{"evictionStrategy":"LiveMigrate"}`: "needs a network",
		`{"cores":"two"}`:                    "cannot be read",
	} {
		_, err := parseVMParameters([]byte(in))
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", in, err, want)
		}
	}
}

func object(gvkObj *unstructured.Unstructured, content string) *unstructured.Unstructured {
	extra := map[string]any{}
	if err := utiljson.Unmarshal([]byte(content), &extra); err != nil {
		panic(err)
	}
	for k, v := range extra {
		gvkObj.Object[k] = v
	}
	return gvkObj
}

func TestVMState(t *testing.T) {
	running := `{"status":{"phase":"Running","nodeName":"host1","interfaces":[
		{"name":"default","ipAddress":"10.1.1.7","ipAddresses":["10.1.1.7","fe80::1","fd00::7"]},
		{"interfaceName":"vxlan.calico","ipAddress":"10.244.1.0"}]}}`
	for name, tc := range map[string]struct {
		vm, vmi     string
		provisioned bool
		lost        bool
		reason      string
		message     string
	}{
		"running":      {`{"status":{"printableStatus":"Running"}}`, running, true, false, "", "runs on host1"},
		"no address":   {`{"status":{"printableStatus":"Running"}}`, `{"status":{"phase":"Running"}}`, false, false, "WaitingForAddress", "no address"},
		"new":          {`{}`, ``, false, false, "Creating", "not looked"},
		"importing":    {`{"status":{"printableStatus":"Provisioning"}}`, ``, false, false, "Provisioning", "disk is being made"},
		"no room":      {`{"status":{"printableStatus":"ErrorUnschedulable","conditions":[{"type":"Ready","status":"False","message":"Insufficient memory"}]}}`, ``, false, false, "ErrorUnschedulable", "No host has room for the VM: Insufficient memory"},
		"ended":        {`{"spec":{"runStrategy":"Once"},"status":{"printableStatus":"Stopped"}}`, `{"status":{"phase":"Failed"}}`, false, true, "Ended", "its disk with it"},
		"stopped":      {`{"spec":{"runStrategy":"Always"},"status":{"printableStatus":"Stopped"}}`, `{"status":{"phase":"Failed"}}`, false, false, "Stopped", "is stopped"},
		"unknown word": {`{"status":{"printableStatus":"Dancing"}}`, ``, false, false, "Dancing", "The VM is Dancing"},
	} {
		t.Run(name, func(t *testing.T) {
			var vmi *unstructured.Unstructured
			if tc.vmi != "" {
				vmi = object(newObject(kindVMI, "ns", "n1"), tc.vmi)
			}
			st := vmState(object(newObject(kindVM, "ns", "n1"), tc.vm), vmi)
			if st.Provisioned != tc.provisioned || st.Lost != tc.lost || st.Failed || st.Reason != tc.reason || !strings.Contains(st.Message, tc.message) {
				t.Errorf("got %+v", st)
			}
			if tc.provisioned {
				want := []infrav1.MachineAddress{{Type: "InternalIP", Address: "10.1.1.7"}, {Type: "InternalIP", Address: "fd00::7"}, {Type: "Hostname", Address: "n1"}}
				if !reflect.DeepEqual(st.Addresses, want) {
					t.Errorf("addresses %v", st.Addresses)
				}
			}
		})
	}
}

func TestVMDriverLifecycle(t *testing.T) {
	ctx := context.Background()
	class := &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: "fast", Annotations: map[string]string{defaultClass[0]: "true"}}}
	c := testClient(t, interceptor.Funcs{}, class)
	d := NewVMDriver(c, c)
	m := testMachine(t, "vm", `{"cores":2}`)
	key := client.ObjectKey{Namespace: m.NodesNamespace, Name: m.Name}

	st, err := d.Ensure(ctx, m)
	if err != nil || st.Provisioned || st.Workload != "VirtualMachine/cloister-demo-nodes/"+m.Name {
		t.Fatalf("%+v %v", st, err)
	}
	vm := newObject(kindVM, "", "")
	if err := c.Get(ctx, key, vm); err != nil {
		t.Fatal(err)
	}
	if str(vm, "spec", "runStrategy") != runAlways {
		t.Error("with a default storage class the VM must have a volume")
	}
	secret := &corev1.Secret{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: m.NodesNamespace, Name: secretName(m)}, secret); err != nil || len(secret.Data["userdata"]) == 0 {
		t.Fatalf("bootstrap data: %v", err)
	}

	// A person's change stays.
	if err := unstructured.SetNestedField(vm.Object, "Halted", "spec", "runStrategy"); err != nil {
		t.Fatal(err)
	}
	if err := c.Update(ctx, vm); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Ensure(ctx, m); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, key, vm); err != nil || str(vm, "spec", "runStrategy") != "Halted" {
		t.Errorf("the driver changed the VM back: %v", err)
	}

	if done, err := d.Delete(ctx, m); err != nil || done {
		t.Fatalf("first delete: %v %v", done, err)
	}
	if done, err := d.Delete(ctx, m); err != nil || !done {
		t.Fatalf("second delete: %v %v", done, err)
	}
	m.Object.Status.Initialization.Provisioned = ptr.To(true)
	if st, err := d.Ensure(ctx, m); err != nil || !st.Lost {
		t.Errorf("a lost VM must not come back empty: %+v %v", st, err)
	}
}

func TestVMWithoutStorageClass(t *testing.T) {
	ctx := context.Background()
	c := testClient(t, interceptor.Funcs{})
	m := testMachine(t, "vm", "")
	if _, err := NewVMDriver(c, c).Ensure(ctx, m); err != nil {
		t.Fatal(err)
	}
	vm := newObject(kindVM, "", "")
	if err := c.Get(ctx, client.ObjectKey{Namespace: m.NodesNamespace, Name: m.Name}, vm); err != nil {
		t.Fatal(err)
	}
	if _, found := vm.Object["spec"].(map[string]any)["dataVolumeTemplates"]; found || str(vm, "spec", "runStrategy") != runOnce {
		t.Error("without a storage class the VM must run once, without a volume")
	}
}
