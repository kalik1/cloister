package signedurl

import (
	"bytes"
	"errors"
	"net/url"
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
