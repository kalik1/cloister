package imagecache

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
)

// StreamsURL is where Fedora publishes the current release of each stream.
const StreamsURL = "https://builds.coreos.fedoraproject.org/streams/"

// Release is the live ISO of one stream and architecture.
type Release struct {
	Version string
	URL     string
	SHA256  string
}

var (
	releaseName = regexp.MustCompile(`^[0-9]+(\.[0-9]+)+$`)
	checksum    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func fetchRelease(ctx context.Context, client *http.Client, base, stream, arch string) (Release, error) {
	address := base + stream + ".json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return Release{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return Release{}, fmt.Errorf("ask for the current Fedora CoreOS release: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Release{}, fmt.Errorf("ask for the current Fedora CoreOS release: %s answered %s", address, resp.Status)
	}
	var doc struct {
		Architectures map[string]struct {
			Artifacts struct {
				Metal struct {
					Release string `json:"release"`
					Formats struct {
						ISO struct {
							Disk struct {
								Location string `json:"location"`
								SHA256   string `json:"sha256"`
							} `json:"disk"`
						} `json:"iso"`
					} `json:"formats"`
				} `json:"metal"`
			} `json:"artifacts"`
		} `json:"architectures"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&doc); err != nil {
		return Release{}, fmt.Errorf("read %s: %w", address, err)
	}
	metal := doc.Architectures[arch].Artifacts.Metal
	r := Release{Version: metal.Release, URL: metal.Formats.ISO.Disk.Location, SHA256: metal.Formats.ISO.Disk.SHA256}
	// The version becomes a file name: it must be one.
	if !releaseName.MatchString(r.Version) || !checksum.MatchString(r.SHA256) || r.URL == "" {
		return Release{}, fmt.Errorf("%s names no usable live ISO for %s", address, arch)
	}
	return r, nil
}
