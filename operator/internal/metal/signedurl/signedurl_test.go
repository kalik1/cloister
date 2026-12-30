package signedurl

import (
	"bytes"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

var (
	key = bytes.Repeat([]byte{7}, 32)
	now = time.Unix(1_800_000_000, 0)
)

func TestVerify(t *testing.T) {
	link, err := ISOURL(key, "https://192.0.2.1:30443/", "rack-a", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/media/rack-a.iso" || u.Host != "192.0.2.1:30443" {
		t.Fatalf("unexpected link %s", link)
	}
	later := u.Query()
	later.Set("expires", "1900000000")

	for name, c := range map[string]struct {
		key   []byte
		path  string
		query url.Values
		now   time.Time
		want  error
	}{
		"good":              {key, u.Path, u.Query(), now, nil},
		"too late":          {key, u.Path, u.Query(), now.Add(time.Minute), ErrExpired},
		"another media":     {key, "/media/rack-b.iso", u.Query(), now, ErrInvalid},
		"lifetime extended": {key, u.Path, later, now, ErrInvalid},
		"another key":       {bytes.Repeat([]byte{8}, 32), u.Path, u.Query(), now, ErrInvalid},
		"no key loaded":     {nil, u.Path, u.Query(), now, ErrInvalid},
		"unsigned":          {key, u.Path, url.Values{}, now, ErrUnsigned},
	} {
		t.Run(name, func(t *testing.T) {
			if err := Verify(c.key, c.path, c.query, c.now); !errors.Is(err, c.want) {
				t.Errorf("got %v, want %v", err, c.want)
			}
		})
	}
}

// The link for one start is good for that host and that start only.
func TestStartURL(t *testing.T) {
	link, err := StartURL(key, "https://192.0.2.1:30443", "rack-a", "host-1", "n0nce", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil || u.Path != "/start/rack-a/host-1/n0nce.iso" {
		t.Fatalf("link %s, %v", link, err)
	}
	for name, c := range map[string]struct {
		path string
		want error
	}{
		"good":          {u.Path, nil},
		"another host":  {StartPath("rack-a", "host-2", "n0nce"), ErrInvalid},
		"another start": {StartPath("rack-a", "host-1", "other"), ErrInvalid},
		"the media":     {ISOPath("rack-a"), ErrInvalid},
	} {
		t.Run(name, func(t *testing.T) {
			if err := Verify(key, c.path, u.Query(), now); !errors.Is(err, c.want) {
				t.Errorf("got %v, want %v", err, c.want)
			}
		})
	}
	if _, err := StartURL(key, "https://x", "rack-a", "../host", "n", now); err == nil {
		t.Error("a path is not a host name")
	}
}

func TestSignRefuses(t *testing.T) {
	if _, err := ISOURL(key, "https://x", "../secret", now); err == nil {
		t.Error("a path is not a media name")
	}
	if _, err := ISOURL([]byte("short"), "https://x", "a", now); err == nil {
		t.Error("a short key must be refused")
	}
	if _, err := ISOURL(key, "", "a", now); err == nil {
		t.Error("an empty address must be refused")
	}
}

func TestFolder(t *testing.T) {
	folder, err := FolderURL(key, "http://192.0.2.1:30080", "rack-a", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(folder)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(u.Path, "/")
	if len(parts) != 5 || parts[1] != "pxe" || parts[2] != "rack-a" || parts[4] != "" || u.RawQuery != "" {
		t.Fatalf("unexpected folder %s", folder)
	}
	// Many DHCP servers and firmwares keep 128 characters for the name of the boot file.
	if len(folder+"ipxe-shim.efi") > 100 {
		t.Errorf("the address has %d characters", len(folder+"ipxe-shim.efi"))
	}
	pass := parts[3]
	link, _ := Sign(key, "http://x", folderPath("rack-a"), now.Add(time.Minute))
	whole, _ := url.Parse(link)
	for name, c := range map[string]struct {
		key         []byte
		media, pass string
		now         time.Time
		want        error
	}{
		"good":                 {key, "rack-a", pass, now, nil},
		"too late":             {key, "rack-a", pass, now.Add(time.Minute), ErrExpired},
		"another media":        {key, "rack-b", pass, now, ErrInvalid},
		"a later end":          {key, "rack-a", strings.Replace(pass, "1800000060", "1900000000", 1), now, ErrInvalid},
		"no signature":         {key, "rack-a", "1800000060-", now, ErrInvalid},
		"a piece of it":        {key, "rack-a", pass[:len(pass)-1], now, ErrInvalid},
		"another form":         {key, "rack-a", "+" + pass, now, ErrInvalid},
		"a signature of links": {key, "rack-a", "1800000060-" + whole.Query().Get("signature"), now, ErrInvalid},
		"another key":          {bytes.Repeat([]byte{8}, 32), "rack-a", pass, now, ErrInvalid},
		"no key":               {nil, "rack-a", pass, now, ErrInvalid},
	} {
		if err := VerifyFolder(c.key, c.media, c.pass, c.now); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", name, err, c.want)
		}
	}
	// The pass opens the folder, and no signed link.
	if err := Verify(key, "/pxe/rack-a/boot.ipxe", url.Values{"expires": {"1800000060"}, "signature": {strings.TrimPrefix(pass, "1800000060-")}}, now); !errors.Is(err, ErrInvalid) {
		t.Errorf("the pass as a link: %v", err)
	}
	if _, err := FolderURL(key, "http://192.0.2.1:30080", "../rack", now); err == nil {
		t.Error("a name with a path was signed")
	}
}
