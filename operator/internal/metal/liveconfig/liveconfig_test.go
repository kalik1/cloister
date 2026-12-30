package liveconfig

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	v1alpha1 "github.com/kalik1/cloister/operator/api/v1alpha1"
	"github.com/kalik1/cloister/operator/internal/metal/ignition"
)

// The script that fetches the agent runs as root on every machine. What comes from the settings stands between single
// quotes in it, where a shell reads nothing.
func TestSettingsAreQuotedInTheScript(t *testing.T) {
	raw, err := Render(Options{BootURL: "https://boot.example", CA: []byte("CA"), Token: "t", Media: &v1alpha1.BootMedia{}})
	if err != nil {
		t.Fatal(err)
	}
	c := ignition.Config{}
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	script := ""
	for _, f := range c.Storage.Files {
		if f.Path == fetchPath {
			_, data, _ := strings.Cut(f.Contents.Source, ",")
			if b, err := base64.StdEncoding.DecodeString(data); err == nil {
				script = string(b)
			} else if script, err = url.PathUnescape(data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !strings.Contains(script, "url='https://boot.example/") || strings.Count(script, "https://boot.example") != 1 || strings.Contains(script, "@") {
		t.Errorf("the script is\n%s", script)
	}
}
