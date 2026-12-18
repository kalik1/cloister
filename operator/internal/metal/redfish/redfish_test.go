package redfish

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// bmc is a controller with one system, one manager and two virtual drives.
type bmc struct {
	power    string
	inserted bool
	allowed  string
	noDrive  bool
	// stuck: the machine does not turn off.
	stuck bool
	log   []string
}

func (b *bmc) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if user, password, _ := r.BasicAuth(); user != "admin" || password != "secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		text, _ := json.Marshal(body)
		b.log = append(b.log, r.Method+" "+r.URL.Path+" "+string(text))
		if body["ResetType"] == "ForceOff" && !b.stuck {
			b.power = "Off"
		}
		if r.Method == http.MethodPatch && r.Header.Get("If-Match") != `"7"` {
			w.WriteHeader(http.StatusPreconditionFailed)
			fmt.Fprint(w, `{"error":{"message":"general","@Message.ExtendedInfo":[{"Message":"The ETag is missing."}]}}`)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	drive := func(types string) string {
		return fmt.Sprintf(`{"MediaTypes":[%s],"Inserted":%v,"Actions":{"#VirtualMedia.InsertMedia":{"target":"/v/cd/insert"},"#VirtualMedia.EjectMedia":{"target":"/v/cd/eject"}}}`, types, b.inserted)
	}
	answers := map[string]string{
		"/redfish/v1/Systems/1": fmt.Sprintf(`{"PowerState":%q,"Links":{"ManagedBy":[{"@odata.id":"/redfish/v1/Managers/1"}]},
			"Actions":{"#ComputerSystem.Reset":{"target":"/reset","ResetType@Redfish.AllowableValues":[%s]}}}`, b.power, b.allowed),
		"/redfish/v1/Managers/1": `{"VirtualMedia":{"@odata.id":"/v"}}`,
		"/v":                     `{"Members":[{"@odata.id":"/v/usb"},{"@odata.id":"/v/cd"}]}`,
		"/v/usb":                 drive(`"USBStick"`),
		"/v/cd":                  drive(`"CD","DVD"`),
	}
	if b.noDrive {
		answers["/v"] = `{"Members":[{"@odata.id":"/v/usb"}]}`
	}
	a, ok := answers[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("ETag", `"7"`)
	fmt.Fprint(w, a)
}

func dial(t *testing.T, b *bmc, password string) *Client {
	t.Helper()
	srv := httptest.NewTLSServer(b)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL+"/redfish/v1/Systems/1/", "admin", password, true)
	if err != nil {
		t.Fatal(err)
	}
	c.lookEvery = time.Millisecond
	return c
}

func TestBootISO(t *testing.T) {
	const iso = "https://192.0.2.1/media/a.iso?signature=x"
	for name, c := range map[string]struct {
		bmc  bmc
		want []string
	}{
		"off": {bmc{power: "Off", allowed: `"On","ForceRestart"`}, []string{
			`POST /v/cd/insert {"Image":"` + iso + `","Inserted":true,"WriteProtected":true}`,
			`PATCH /redfish/v1/Systems/1 {"Boot":{"BootSourceOverrideEnabled":"Once","BootSourceOverrideTarget":"Cd"}}`,
			`POST /reset {"ResetType":"On"}`,
		}},
		// What runs on the machine must be gone before the ISO is there to read.
		"on, with an old media": {bmc{power: "On", inserted: true, allowed: `"On","ForceOff","PowerCycle"`}, []string{
			`POST /reset {"ResetType":"ForceOff"}`,
			`POST /v/cd/eject {}`,
			`POST /v/cd/insert {"Image":"` + iso + `","Inserted":true,"WriteProtected":true}`,
			`PATCH /redfish/v1/Systems/1 {"Boot":{"BootSourceOverrideEnabled":"Once","BootSourceOverrideTarget":"Cd"}}`,
			`POST /reset {"ResetType":"On"}`,
		}},
	} {
		t.Run(name, func(t *testing.T) {
			b := c.bmc
			if err := dial(t, &b, "secret").BootISO(t.Context(), iso); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(b.log, "\n"); got != strings.Join(c.want, "\n") {
				t.Errorf("got\n%s", got)
			}
		})
	}
	none := bmc{power: "On", noDrive: true, allowed: `"On","ForceOff"`}
	if err := dial(t, &none, "secret").BootISO(t.Context(), iso); err == nil || len(none.log) != 0 {
		t.Errorf("without a drive the machine must not restart: %v, %v", err, none.log)
	}
	for name, b := range map[string]bmc{
		"a machine that stays on":         {power: "On", stuck: true, allowed: `"On","ForceOff"`},
		"a controller that cannot cut it": {power: "On", allowed: `"On","GracefulShutdown","ForceRestart"`},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			err := dial(t, &b, "secret").BootISO(ctx, iso)
			if err == nil || strings.Contains(strings.Join(b.log, " "), "insert") {
				t.Errorf("the ISO went into the drive of a machine that still runs: %v, %v", err, b.log)
			}
		})
	}
}

func TestEject(t *testing.T) {
	for name, c := range map[string]struct {
		bmc  bmc
		want string
	}{
		"with a media": {bmc{power: "On", inserted: true}, `POST /v/cd/eject {}`},
		"empty drive":  {bmc{power: "On"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			b := c.bmc
			if err := dial(t, &b, "secret").Eject(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(b.log, "\n"); got != c.want {
				t.Errorf("got %q", got)
			}
		})
	}
}

func TestPower(t *testing.T) {
	b := &bmc{power: "On", allowed: `"On","ForceOff","ForceRestart"`}
	c := dial(t, b, "secret")
	if on, err := c.PoweredOn(t.Context()); err != nil || !on {
		t.Errorf("%v %v", on, err)
	}
	if err := c.Off(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := c.Reset(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(b.log, " "); got != `POST /reset {"ResetType":"ForceOff"} POST /reset {"ResetType":"ForceRestart"}` {
		t.Errorf("got %s", got)
	}
	b.allowed = `"Nmi"`
	if err := c.On(t.Context()); err == nil || !strings.Contains(err.Error(), "Nmi") {
		t.Errorf("error %v", err)
	}
	if _, err := dial(t, b, "wrong-password").PoweredOn(t.Context()); err == nil || strings.Contains(err.Error(), "wrong-password") {
		t.Errorf("error %v", err)
	}
}

// A controller that was taken over must not get the password sent somewhere else.
func TestPasswordStaysWithTheBMC(t *testing.T) {
	asked := 0
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked++ }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redfish/v1/Systems/2" {
			http.Redirect(w, r, other.URL, http.StatusFound)
			return
		}
		fmt.Fprintf(w, `{"PowerState":"On","Actions":{"#ComputerSystem.Reset":{"target":%q}}}`, other.URL+"/reset")
	}))
	defer srv.Close()
	for _, s := range []string{"1", "2"} {
		c, err := New(srv.URL+"/redfish/v1/Systems/"+s, "admin", "secret", false)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.Reset(t.Context())
	}
	if asked != 0 {
		t.Error("another address was asked")
	}
	for _, bad := range []string{"", "ftp://x/redfish/v1/Systems/1", "https://bmc.example"} {
		if _, err := New(bad, "", "", false); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
