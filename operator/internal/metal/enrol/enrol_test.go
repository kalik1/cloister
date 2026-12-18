package enrol

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

var (
	key = bytes.Repeat([]byte{1}, 32)
	now = time.Unix(1_800_000_000, 0)
)

func TestTokens(t *testing.T) {
	media, ticket := MediaToken(key, "rack.a", "uid-1"), NewTicket(key, "rack.a", "uid-1", now)
	nonce := NewNonce()
	start := StartToken(key, "rack.a", "uid-1", "host-1", nonce)
	if got, err := Parse(start); err != nil || got.Kind != KindStart || got.Host != "host-1" || got.Nonce != nonce || nonce == NewNonce() {
		t.Errorf("start token %+v, %v", got, err)
	}
	if MediaToken(key, "rack.a", "uid-1") != media {
		t.Error("the same media must get the same token: its ISO is built again for every download")
	}
	for name, c := range map[string]struct {
		token string
		key   []byte
		uid   string
		at    time.Time
		ok    bool
	}{
		"media":                       {media, key, "uid-1", now, true},
		"media, years later":          {media, key, "uid-1", now.AddDate(5, 0, 0), true}, // the BootMedia's expiry is checked by the caller
		"media made again":            {media, key, "uid-2", now, false},
		"another installation":        {media, bytes.Repeat([]byte{2}, 32), "uid-1", now, false},
		"no key":                      {MediaToken(nil, "rack.a", "uid-1"), nil, "uid-1", now, false},
		"ticket":                      {ticket, key, "uid-1", now, true},
		"old ticket":                  {ticket, key, "uid-1", now.Add(TicketLifetime), false},
		"a ticket made into a media":  {"cloister.media." + ticket[len("cloister.ticket."):], key, "uid-1", now, false},
		"one start":                   {start, key, "uid-1", now, true},
		"one start, media made again": {start, key, "uid-2", now, false},
		"a start of another host":     {strings.Replace(start, encode("host-1"), encode("host-2"), 1), key, "uid-1", now, false},
		"a start with another name":   {strings.Replace(start, nonce, NewNonce(), 1), key, "uid-1", now, false},
		"a start made into a media":   {"cloister.media." + start[len("cloister.start."):], key, "uid-1", now, false},
		"a media made into a start":   {"cloister.start." + encode("rack.a") + "." + encode("host-1") + "." + nonce + "." + media[strings.LastIndex(media, ".")+1:], key, "uid-1", now, false},
		"nothing":                     {"", key, "uid-1", now, false},
		"a media that was not signed": {"cloister.media.cmFjaw.AAAA", key, "uid-1", now, false},
	} {
		t.Run(name, func(t *testing.T) {
			tok, err := Parse(c.token)
			if err == nil {
				err = tok.Verify(c.key, c.uid, c.at)
			}
			if (err == nil) != c.ok {
				t.Errorf("error %v, want ok=%v", err, c.ok)
			}
			if c.ok && tok.Media != "rack.a" {
				t.Errorf("media %q", tok.Media)
			}
		})
	}
}

func TestCredential(t *testing.T) {
	secret, hash := NewCredential()
	other, _ := NewCredential()
	if !CheckCredential(secret, hash) || CheckCredential(other, hash) || CheckCredential(secret, "") || CheckCredential("", "") {
		t.Error("a credential must match its own hash and nothing else")
	}
	h, s, ok := ParseBearer(Bearer("host-1", secret))
	if !ok || h != "host-1" || s != secret {
		t.Error("the Authorization value does not survive")
	}
	for _, bad := range []string{"", "Bearer ", "Bearer x", "Bearer :y", "Bearer x:", "Basic x:y"} {
		if _, _, ok := ParseBearer(bad); ok {
			t.Errorf("%q was accepted", bad)
		}
	}
}
