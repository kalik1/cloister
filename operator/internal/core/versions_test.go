package core

import "testing"

func TestValidateUpgrade(t *testing.T) {
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"", "v1.35.0", true}, {"", "v1.34.9", false}, {"", "v1.38.0", false}, {"", "latest", false},
		{"v1.35.3", "v1.35.3", true}, {"v1.35.3", "v1.35.12", true}, {"v1.35.3", "v1.36.0", true},
		{"v1.35.3", "v1.37.0", false}, {"v1.36.4", "v1.36.1", false}, {"v1.36.4", "v1.35.12", false},
	} {
		if err := ValidateUpgrade(c.from, c.to); (err == nil) != c.ok {
			t.Errorf("from %q to %q: %v", c.from, c.to, err)
		}
	}
}

func TestValidateSkew(t *testing.T) {
	for _, c := range []struct {
		cp, kubelet string
		ok          bool
	}{
		{"v1.36.4", "v1.36.4", true}, {"v1.36.4", "v1.33.0", true}, {"v1.36.4", "v1.32.9", false},
		{"v1.36.4", "v1.37.0", false}, {"v1.36.4", "x", false},
	} {
		if err := ValidateSkew(c.cp, c.kubelet); (err == nil) != c.ok {
			t.Errorf("API server %s, kubelet %s: %v", c.cp, c.kubelet, err)
		}
	}
}

func TestOfferedVersionsCanBeInstalled(t *testing.T) {
	seen := map[string]bool{}
	for _, v := range offeredVersions() {
		if seen[v] {
			t.Errorf("%s is offered twice", v)
		}
		seen[v] = true
		if err := ValidateUpgrade("", v); err != nil {
			t.Error(err)
		}
	}
}
