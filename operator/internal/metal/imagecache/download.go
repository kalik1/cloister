package imagecache

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"syscall"
	"time"
)

// download fetches a release into path, going on from what is there already. It tries again as long as every try
// brings something.
func (c *Cache) download(ctx context.Context, r Release, path string, progress func(int32)) error {
	for {
		got, err := c.fetch(ctx, r.URL, path, progress)
		if err == nil {
			return nil
		}
		if errors.Is(err, syscall.ENOSPC) {
			return fmt.Errorf("the boot server's volume is full: make it bigger (5 GiB is enough for one architecture): %w", err)
		}
		if got == 0 || ctx.Err() != nil {
			return fmt.Errorf("download the Fedora CoreOS ISO: %w", err)
		}
	}
}

func (c *Cache) fetch(ctx context.Context, url, path string, progress func(int32)) (int64, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	have, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && have > 0:
		return 0, nil // the file is complete, or wrong: the checksum tells
	case resp.StatusCode == http.StatusOK:
		// The server sends it from the beginning.
		have = 0
		if err := f.Truncate(0); err != nil {
			return 0, err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return 0, err
		}
	case resp.StatusCode != http.StatusPartialContent:
		return 0, fmt.Errorf("%s answered %s", url, resp.Status)
	}

	total := have + resp.ContentLength
	// A connection that hangs without an error would hold the download for hours.
	stall := time.AfterFunc(stallTimeout, cancel)
	defer stall.Stop()
	var got int64
	last := int32(-1)
	buf := make([]byte, 1<<20)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			stall.Reset(stallTimeout)
			if _, err := f.Write(buf[:n]); err != nil {
				return got, err
			}
			got += int64(n)
			if resp.ContentLength > 0 {
				if p := int32((have + got) * 100 / total); p != last {
					last = p
					progress(p)
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return got, f.Close()
		}
		if err != nil {
			return got, err
		}
	}
}
