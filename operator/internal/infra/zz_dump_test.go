package infra

import (
	"github.com/kalik1/cloister/operator/internal/cloudconfig"
	"os"
	"sigs.k8s.io/yaml"
	"testing"
)

// temporary: writes the driver's objects for the lab
func TestDump(t *testing.T) {
	dir := os.Getenv("DUMP")
	if dir == "" {
		t.Skip()
	}
	m := testMachine(t, os.Getenv("DRV"), os.Getenv("PARAMS"))
	raw, err := os.ReadFile(dir + "/bootstrap.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m.Bootstrap, err = cloudconfig.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	m.Name, m.NodesNamespace, m.Pool = os.Getenv("NAME"), "cloister-infra-test", "p"
	var objs []any
	if os.Getenv("DRV") == "pod" {
		p, err := parsePodParameters(m.Parameters)
		if err != nil {
			t.Fatal(err)
		}
		pod, err := buildPod(m, p)
		if err != nil {
			t.Fatal(err)
		}
		d, err := podBootstrap(m)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := bootstrapSecret(m, "node", d)
		s.APIVersion, s.Kind = "v1", "Secret"
		objs = []any{s, pod}
		if p.StorageClassName != "" {
			objs = append(objs, buildClaim(m, p))
		}
	} else {
		p, err := parseVMParameters(m.Parameters)
		if err != nil {
			t.Fatal(err)
		}
		per := os.Getenv("PERSIST") == "1"
		d, err := vmUserData(m, per)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := bootstrapSecret(m, "node-vm", map[string][]byte{"userdata": d})
		s.APIVersion, s.Kind = "v1", "Secret"
		objs = []any{s, buildVM(m, p, per).Object}
	}
	out := ""
	for _, o := range objs {
		b, _ := yaml.Marshal(o)
		out += "---\n" + string(b)
	}
	if err := os.WriteFile(dir+"/"+m.Name+".yaml", []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
}
