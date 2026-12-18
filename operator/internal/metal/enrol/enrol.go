// Package enrol makes and checks the two secrets of the enrolment: the token in a boot media and the credential of
// a host.
//
// A media's token is derived from the installation's enrolment key and the BootMedia's identity, so Cloister stores
// it nowhere and can still build the same ISO again for every download. It ends with the BootMedia object: one
// made again under the same name has another UID and so another token. A host's credential is random and only its
// hash is kept.
package enrol

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Kind is how much a token proves.
type Kind string

const (
	// KindMedia is the token inside an ISO, which only a person allowed to download it has.
	KindMedia Kind = "media"
	// KindTicket is made for each start over the network and travels in plain HTTP. It lets a machine ask, no more:
	// a person always approves it.
	KindTicket Kind = "ticket"
	// KindStart is in the ISO for one start of one host that Cloister makes through the baseboard controller. Only
	// its first use proves something, and the host's record knows whether this is it.
	KindStart Kind = "start"
)

// TicketLifetime is long enough for a slow network to load the live system.
const TicketLifetime = 30 * time.Minute

// ErrToken is a token this installation did not make.
var ErrToken = errors.New("this boot media's token is not valid here; make a new boot media")

// Token is a parsed token. Until Verify has accepted it, nothing in it is true.
type Token struct {
	Kind  Kind
	Media string
	Nonce string
	// Host a KindStart was made for.
	Host    string
	expires int64
	mac     string
}

// MediaToken is the token of a BootMedia.
func MediaToken(key []byte, media, uid string) string {
	return "cloister.media." + encode(media) + "." + sign(key, "media", media, uid)
}

// NewTicket makes a token for one start over the network.
func NewTicket(key []byte, media, uid string, now time.Time) string {
	end := strconv.FormatInt(now.Add(TicketLifetime).Unix(), 10)
	nonce := random(12)
	return strings.Join([]string{"cloister.ticket", encode(media), end, nonce, sign(key, "ticket", media, uid, end, nonce)}, ".")
}

// NewNonce names one start.
func NewNonce() string { return random(18) }

// StartToken is the token for one start of one host.
func StartToken(key []byte, media, uid, host, nonce string) string {
	return strings.Join([]string{"cloister.start", encode(media), encode(host), nonce, sign(key, "start", media, uid, host, nonce)}, ".")
}

// Parse reads a token, to learn which BootMedia it claims to come from.
func Parse(s string) (Token, error) {
	parts := strings.Split(s, ".")
	if len(parts) < 4 || parts[0] != "cloister" {
		return Token{}, ErrToken
	}
	media, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Token{}, ErrToken
	}
	t := Token{Kind: Kind(parts[1]), Media: string(media), mac: parts[len(parts)-1]}
	switch {
	case t.Kind == KindMedia && len(parts) == 4:
		return t, nil
	case t.Kind == KindTicket && len(parts) == 6:
		t.Nonce = parts[4]
		if t.expires, err = strconv.ParseInt(parts[3], 10, 64); err == nil {
			return t, nil
		}
	case t.Kind == KindStart && len(parts) == 6:
		t.Nonce = parts[4]
		if host, err := base64.RawURLEncoding.DecodeString(parts[3]); err == nil {
			t.Host = string(host)
			return t, nil
		}
	}
	return Token{}, ErrToken
}

// Verify checks the token against the BootMedia it names.
func (t Token) Verify(key []byte, uid string, now time.Time) error {
	want := sign(key, "media", t.Media, uid)
	switch t.Kind {
	case KindTicket:
		want = sign(key, "ticket", t.Media, uid, strconv.FormatInt(t.expires, 10), t.Nonce)
	case KindStart:
		want = sign(key, "start", t.Media, uid, t.Host, t.Nonce)
	}
	if len(key) < 32 || uid == "" || !hmac.Equal([]byte(want), []byte(t.mac)) {
		return ErrToken
	}
	if t.Kind == KindTicket && now.Unix() >= t.expires {
		return errors.New("this machine started over the network too long ago; restart it")
	}
	return nil
}

// NewCredential makes a host's credential and the hash to keep of it.
func NewCredential() (secret, hash string) {
	secret = random(32)
	return secret, hashOf(secret)
}

// CheckCredential compares a credential with the kept hash.
func CheckCredential(secret, hash string) bool {
	return hash != "" && subtle.ConstantTimeCompare([]byte(hashOf(secret)), []byte(hash)) == 1
}

// Bearer is the Authorization value of a host's requests.
func Bearer(host, secret string) string { return fmt.Sprintf("Bearer %s:%s", host, secret) }

// ParseBearer splits an Authorization value.
func ParseBearer(header string) (host, secret string, ok bool) {
	v, found := strings.CutPrefix(header, "Bearer ")
	if !found {
		return "", "", false
	}
	host, secret, ok = strings.Cut(v, ":")
	return host, secret, ok && host != "" && secret != ""
}

func sign(key []byte, parts ...string) string {
	mac := hmac.New(sha256.New, key)
	// The length before each part: no two lists of parts give the same bytes.
	for _, p := range parts {
		fmt.Fprintf(mac, "%d:%s", len(p), p)
	}
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func encode(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b) // never fails: the runtime stops the program instead
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashOf(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}
