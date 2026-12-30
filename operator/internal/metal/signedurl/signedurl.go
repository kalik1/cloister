// Package signedurl makes and checks the boot server's download links. The gateway signs a link for a person who
// may download a BootMedia; the boot server checks it without asking anybody. A link names one path and ends soon.
package signedurl

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// SecretName is the Secret of cloister-system with the signing key. The boot server makes it; the gateway reads it.
	SecretName = "cloister-boot-signing"
	// SecretKey is the key of that Secret's data that holds the 32 random bytes.
	SecretKey = "key"
	// DefaultLifetime of a link given to a person.
	DefaultLifetime = 10 * time.Minute

	minKeyLength   = 32
	paramExpires   = "expires"
	paramSignature = "signature"
)

var (
	// ErrExpired is a link whose time is over.
	ErrExpired = errors.New("this link has expired; ask for a new one")
	// ErrUnsigned is an address without a signature, such as BootMedia.status.pxeURL.
	ErrUnsigned = errors.New("this address works only as a signed link; get one from the boot media's download")
	// ErrInvalid is a link that was changed, or signed with another key.
	ErrInvalid = errors.New("this link is not valid; ask for a new one")

	mediaName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)
)

// ISOPath is where the boot server serves a BootMedia's ISO.
func ISOPath(media string) string { return "/media/" + media + ".iso" }

// IPXEPath is where the boot server serves a BootMedia's iPXE script.
func IPXEPath(media string) string { return "/pxe/" + media + "/boot.ipxe" }

// ISOURL signs the link to a BootMedia's ISO. baseURL is CloisterConfig.status.bootURL.
func ISOURL(key []byte, baseURL, media string, expires time.Time) (string, error) {
	if !mediaName.MatchString(media) {
		return "", fmt.Errorf("%q is not the name of a BootMedia", media)
	}
	return Sign(key, baseURL, ISOPath(media), expires)
}

// IPXEURL signs the link to a BootMedia's iPXE script. baseURL is the boot server's plain HTTP address, since iPXE
// does not trust Cloister's CA.
func IPXEURL(key []byte, baseURL, media string, expires time.Time) (string, error) {
	if !mediaName.MatchString(media) {
		return "", fmt.Errorf("%q is not the name of a BootMedia", media)
	}
	return Sign(key, baseURL, IPXEPath(media), expires)
}

// folderPath is the folder of a BootMedia's network start, without the pass. No file has this path.
func folderPath(media string) string { return "/pxe/" + media + "/" }

// passLength cuts the signature in a folder's address to 128 bits: the address has to fit into a DHCP answer.
const passLength = 22

func pass(key []byte, media string, end int64) string {
	return strconv.FormatInt(end, 10) + "-" + signature(key, folderPath(media), end)[:passLength]
}

// FolderURL signs the folder with the files of a BootMedia's network start. The signature is a part of the path, as
// firmware and loaders look for the next file beside the last one, and forget what stood behind a "?".
func FolderURL(key []byte, baseURL, media string, expires time.Time) (string, error) {
	if !mediaName.MatchString(media) {
		return "", fmt.Errorf("%q is not the name of a BootMedia", media)
	}
	// Sign checks the key and the address.
	u, err := Sign(key, baseURL, folderPath(media)+pass(key, media, expires.Unix())+"/", expires)
	if err != nil {
		return "", err
	}
	folder, _, _ := strings.Cut(u, "?")
	return folder, nil
}

// VerifyFolder checks the part of a folder's address that FolderURL put there.
func VerifyFolder(key []byte, media, given string, now time.Time) error {
	digits, _, _ := strings.Cut(given, "-")
	end, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || len(key) < minKeyLength || !hmac.Equal([]byte(pass(key, media, end)), []byte(given)) {
		return ErrInvalid
	}
	if now.Unix() >= end {
		return ErrExpired
	}
	return nil
}

// StartPath is where the boot server serves the ISO for one start of one host.
func StartPath(media, host, nonce string) string {
	return "/start/" + media + "/" + host + "/" + nonce + ".iso"
}

// StartURL signs the link to that ISO, for a baseboard controller.
func StartURL(key []byte, baseURL, media, host, nonce string, expires time.Time) (string, error) {
	if !mediaName.MatchString(media) || !mediaName.MatchString(host) {
		return "", fmt.Errorf("%q and %q are not the names of a BootMedia and a Host", media, host)
	}
	return Sign(key, baseURL, StartPath(media, host, nonce), expires)
}

// Sign makes a link to one path of the boot server.
func Sign(key []byte, baseURL, path string, expires time.Time) (string, error) {
	if len(key) < minKeyLength {
		return "", fmt.Errorf("the signing key has %d bytes, it needs %d: check the Secret %s", len(key), minKeyLength, SecretName)
	}
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("the boot server's address %q is not an http(s) URL", baseURL)
	}
	u.Path += path
	end := expires.Unix()
	u.RawQuery = url.Values{
		paramExpires:   {strconv.FormatInt(end, 10)},
		paramSignature: {signature(key, path, end)},
	}.Encode()
	return u.String(), nil
}

// Verify checks a requested link: path is the request's path as the boot server sees it.
func Verify(key []byte, path string, query url.Values, now time.Time) error {
	if len(key) < minKeyLength {
		return ErrInvalid
	}
	if !query.Has(paramSignature) {
		return ErrUnsigned
	}
	end, err := strconv.ParseInt(query.Get(paramExpires), 10, 64)
	if err != nil {
		return ErrInvalid
	}
	// The signature first: an unsigned "expired" would tell a stranger something about the link.
	if !hmac.Equal([]byte(signature(key, path, end)), []byte(query.Get(paramSignature))) {
		return ErrInvalid
	}
	if now.Unix() >= end {
		return ErrExpired
	}
	return nil
}

func signature(key []byte, path string, expires int64) string {
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "cloister-boot/v1\n%s\n%d", path, expires)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
