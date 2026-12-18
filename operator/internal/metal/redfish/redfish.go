// Package redfish is the little of the Redfish standard Cloister needs from a server's baseboard controller: turn
// the machine on and off, and start it once from an ISO on the network.
package redfish

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// offWithin is how long a machine may take to lose its power.
const offWithin = time.Minute

// Client talks to one machine's controller.
type Client struct {
	system         *url.URL
	user, password string
	http           *http.Client
	// lookEvery is the pause between two looks at a machine that is turning off.
	lookEvery time.Duration
}

// New makes a client. address is the machine's system resource, as https://bmc.example/redfish/v1/Systems/1.
func New(address, user, password string, insecure bool) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(address, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("BMC address %q: write it as https://bmc.example/redfish/v1/Systems/1", address)
	}
	if !strings.Contains(u.Path, "/Systems/") {
		return nil, fmt.Errorf("BMC address %q: it must end with the system, as /redfish/v1/Systems/1", address)
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	// Almost every controller has a certificate of its own making. The person decides, for each host.
	t.TLSClientConfig = &tls.Config{InsecureSkipVerify: insecure} //nolint:gosec
	return &Client{system: u, user: user, password: password, lookEvery: 2 * time.Second, http: &http.Client{
		Timeout: 30 * time.Second, Transport: t,
		// The password goes to the address that was configured and nowhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

type link struct {
	ID string `json:"@odata.id"`
}

type action struct {
	Target  string   `json:"target"`
	Allowed []string `json:"ResetType@Redfish.AllowableValues"`
}

type system struct {
	PowerState   string `json:"PowerState"`
	VirtualMedia link   `json:"VirtualMedia"`
	Links        struct {
		ManagedBy []link `json:"ManagedBy"`
	} `json:"Links"`
	Actions struct {
		Reset action `json:"#ComputerSystem.Reset"`
	} `json:"Actions"`
}

type virtualMedia struct {
	MediaTypes []string `json:"MediaTypes"`
	Inserted   bool     `json:"Inserted"`
	Actions    struct {
		Insert action `json:"#VirtualMedia.InsertMedia"`
		Eject  action `json:"#VirtualMedia.EjectMedia"`
	} `json:"Actions"`
}

// PoweredOn tells whether the machine runs.
func (c *Client) PoweredOn(ctx context.Context) (bool, error) {
	var s system
	if _, err := c.get(ctx, c.system.Path, &s); err != nil {
		return false, err
	}
	return s.PowerState == "On" || s.PowerState == "PoweringOn", nil
}

// On turns the machine on.
func (c *Client) On(ctx context.Context) error { return c.reset(ctx, "On") }

// Off asks the machine's system to shut down, or cuts the power when the controller cannot ask.
func (c *Client) Off(ctx context.Context) error { return c.reset(ctx, "GracefulShutdown", "ForceOff") }

// Reset restarts the machine at once.
func (c *Client) Reset(ctx context.Context) error { return c.reset(ctx, "ForceRestart", "PowerCycle") }

func (c *Client) reset(ctx context.Context, wanted ...string) error {
	var s system
	if _, err := c.get(ctx, c.system.Path, &s); err != nil {
		return err
	}
	if s.Actions.Reset.Target == "" {
		return errors.New("the BMC offers no way to turn this machine on and off")
	}
	how := wanted[0]
	if allowed := s.Actions.Reset.Allowed; len(allowed) > 0 {
		i := slices.IndexFunc(wanted, func(w string) bool { return slices.Contains(allowed, w) })
		if i < 0 {
			return fmt.Errorf("the BMC cannot do %s: it offers %s", strings.Join(wanted, " or "), strings.Join(allowed, ", "))
		}
		how = wanted[i]
	}
	return c.send(ctx, http.MethodPost, s.Actions.Reset.Target, "", map[string]any{"ResetType": how})
}

// BootISO puts an ISO into the machine's virtual drive and starts the machine from it, this one time. The power is
// cut before the ISO goes in: the system that ran until now must never get to read it, because the ISO proves to
// the boot server that the machine was started by Cloister.
func (c *Client) BootISO(ctx context.Context, iso string) error {
	var s system
	if _, err := c.get(ctx, c.system.Path, &s); err != nil {
		return err
	}
	// Before anything changes: a machine without a virtual drive keeps running.
	if _, _, err := c.drive(ctx, s); err != nil {
		return err
	}
	tag, err := c.cutPower(ctx)
	if err != nil {
		return err
	}
	drive, media, err := c.drive(ctx, s)
	if err != nil {
		return err
	}
	if err := c.eject(ctx, media); err != nil {
		return err
	}
	if err := c.insert(ctx, drive, media, iso); err != nil {
		return fmt.Errorf("put the boot media into the virtual drive: %w", err)
	}
	once := map[string]any{"Boot": map[string]any{"BootSourceOverrideTarget": "Cd", "BootSourceOverrideEnabled": "Once"}}
	if err := c.send(ctx, http.MethodPatch, c.system.Path, tag, once); err != nil {
		return fmt.Errorf("choose the virtual drive for the next start: %w", err)
	}
	return c.On(ctx)
}

// Eject takes the media out of the virtual drive. An empty drive is fine.
func (c *Client) Eject(ctx context.Context) error {
	var s system
	if _, err := c.get(ctx, c.system.Path, &s); err != nil {
		return err
	}
	_, media, err := c.drive(ctx, s)
	if err != nil {
		return err
	}
	return c.eject(ctx, media)
}

func (c *Client) eject(ctx context.Context, media virtualMedia) error {
	if !media.Inserted {
		return nil
	}
	if media.Actions.Eject.Target == "" {
		return errors.New("the BMC offers no way to take the media out of the virtual drive: do it in the BMC's own pages")
	}
	if err := c.send(ctx, http.MethodPost, media.Actions.Eject.Target, "", map[string]any{}); err != nil {
		return fmt.Errorf("take the media out of the virtual drive: %w", err)
	}
	return nil
}

// cutPower turns the machine off without asking its system, waits until it is off, and returns the tag of the
// system as it is then.
func (c *Client) cutPower(ctx context.Context) (tag string, err error) {
	asked := false
	for end := time.Now().Add(offWithin); ; {
		var s system
		if tag, err = c.get(ctx, c.system.Path, &s); err != nil {
			return "", err
		}
		if s.PowerState == "Off" {
			return tag, nil
		}
		if !asked {
			if err := c.reset(ctx, "ForceOff"); err != nil {
				return "", err
			}
			asked = true
		}
		if time.Now().After(end) {
			return "", errors.New("the machine did not turn off within a minute; turn it off in the BMC's own pages, then ask again")
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(c.lookEvery):
		}
	}
}

func (c *Client) insert(ctx context.Context, drive string, media virtualMedia, iso string) error {
	body := map[string]any{"Image": iso, "Inserted": true, "WriteProtected": true}
	if media.Actions.Insert.Target != "" {
		return c.send(ctx, http.MethodPost, media.Actions.Insert.Target, "", body)
	}
	// Older controllers take the same settings as a change of the drive.
	return c.send(ctx, http.MethodPatch, drive, "", body)
}

// drive finds a virtual CD or DVD drive of the machine.
func (c *Client) drive(ctx context.Context, s system) (string, virtualMedia, error) {
	var collections []string
	if s.VirtualMedia.ID != "" {
		collections = append(collections, s.VirtualMedia.ID)
	}
	for _, m := range s.Links.ManagedBy {
		var manager struct {
			VirtualMedia link `json:"VirtualMedia"`
		}
		if _, err := c.get(ctx, m.ID, &manager); err != nil {
			return "", virtualMedia{}, err
		}
		if manager.VirtualMedia.ID != "" {
			collections = append(collections, manager.VirtualMedia.ID)
		}
	}
	for _, at := range collections {
		var list struct {
			Members []link `json:"Members"`
		}
		if _, err := c.get(ctx, at, &list); err != nil {
			return "", virtualMedia{}, err
		}
		for _, d := range list.Members {
			var media virtualMedia
			if _, err := c.get(ctx, d.ID, &media); err != nil {
				return "", virtualMedia{}, err
			}
			if slices.Contains(media.MediaTypes, "CD") || slices.Contains(media.MediaTypes, "DVD") {
				return d.ID, media, nil
			}
		}
	}
	return "", virtualMedia{}, errors.New("the BMC has no virtual CD drive (some makers need a licence for it): start the machine from a USB stick or over the network")
}

func (c *Client) get(ctx context.Context, path string, out any) (tag string, err error) {
	resp, err := c.do(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
		return "", fmt.Errorf("the BMC's answer for %s is not Redfish: %w", path, err)
	}
	return resp.Header.Get("ETag"), nil
}

func (c *Client) send(ctx context.Context, method, path, tag string, body any) error {
	resp, err := c.do(ctx, method, path, tag, body)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

func (c *Client) do(ctx context.Context, method, path, tag string, body any) (*http.Response, error) {
	// The answers of a controller name the next address. Only its path counts: the password must not follow it to
	// another machine.
	ref, err := url.Parse(path)
	if err != nil || path == "" {
		return nil, fmt.Errorf("the BMC named an address that is none: %q", path)
	}
	u := url.URL{Scheme: c.system.Scheme, Host: c.system.Host, Path: ref.Path, RawQuery: ref.RawQuery}
	var content io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		content = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), content)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.user, c.password)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tag != "" {
		req.Header.Set("If-Match", tag)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the BMC does not answer: %w", err)
	}
	if resp.StatusCode < 300 {
		return resp, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, errors.New("the BMC refuses the user name or the password, or the user may not do this")
	}
	return nil, fmt.Errorf("the BMC answered %s to %s %s%s", resp.Status, method, ref.Path, explanation(resp.Body))
}

// explanation is the message Redfish puts in its errors.
func explanation(r io.Reader) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
			Info    []struct {
				Message string `json:"Message"`
			} `json:"@Message.ExtendedInfo"`
		} `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(r, 64<<10)).Decode(&e) != nil {
		return ""
	}
	text := e.Error.Message
	if len(e.Error.Info) > 0 && e.Error.Info[0].Message != "" {
		text = e.Error.Info[0].Message
	}
	if text == "" {
		return ""
	}
	return ": " + text[:min(len(text), 300)]
}
