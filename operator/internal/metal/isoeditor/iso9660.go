// Package isoeditor reads a Fedora CoreOS live ISO and serves a customized copy of it without writing one: the
// Ignition config and the kernel arguments are laid over the places the ISO reserves for them, in the format of
// coreos-installer (coreos/igninfo.json and coreos/kargs.json in the ISO say where).
package isoeditor

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	sectorSize          = 2048
	primaryDescriptorAt = 16 * sectorSize
	// A directory of this ISO has a handful of entries: more is a damaged or a hostile file.
	maxDirectorySize = 1 << 20
)

// Extent is where a file lies in the ISO.
type Extent struct {
	Offset int64
	Size   int64
	dir    bool
}

// Image is an ISO 9660 file system, read as far as needed to find files by path.
type Image struct {
	r    io.ReaderAt
	root Extent
	size int64
}

// Open reads the ISO's volume descriptor.
func Open(r io.ReaderAt, size int64) (*Image, error) {
	d := make([]byte, sectorSize)
	if _, err := r.ReadAt(d, primaryDescriptorAt); err != nil {
		return nil, fmt.Errorf("read the ISO's volume descriptor: %w", err)
	}
	if d[0] != 1 || string(d[1:6]) != "CD001" {
		return nil, errors.New("this is not an ISO 9660 image")
	}
	root, _, err := parseRecord(d[156:190])
	if err != nil {
		return nil, fmt.Errorf("read the ISO's root directory: %w", err)
	}
	return &Image{r: r, root: root, size: size}, nil
}

// Find returns where the file at a path such as images/ignition.img lies.
func (i *Image) Find(path string) (Extent, error) {
	at := i.root
	for _, part := range strings.Split(strings.Trim(path, "/"), "/") {
		if !at.dir {
			return Extent{}, fmt.Errorf("%s: not in the ISO", path)
		}
		next, err := i.lookup(at, part)
		if err != nil {
			return Extent{}, fmt.Errorf("%s: %w", path, err)
		}
		at = next
	}
	if at.dir {
		return Extent{}, fmt.Errorf("%s: is a directory of the ISO", path)
	}
	if at.Offset < 0 || at.Size < 0 || at.Offset+at.Size > i.size {
		return Extent{}, fmt.Errorf("%s: lies outside the ISO; the image is damaged", path)
	}
	return at, nil
}

// Section reads a file of the ISO.
func (i *Image) Section(e Extent) *io.SectionReader {
	return io.NewSectionReader(i.r, e.Offset, e.Size)
}

// readSmall reads a whole small file.
func (i *Image) readSmall(path string, limit int64) ([]byte, error) {
	e, err := i.Find(path)
	if err != nil {
		return nil, err
	}
	if e.Size > limit {
		return nil, fmt.Errorf("%s: %d bytes is more than expected", path, e.Size)
	}
	b := make([]byte, e.Size)
	_, err = io.ReadFull(i.Section(e), b)
	return b, err
}

func (i *Image) lookup(dir Extent, name string) (Extent, error) {
	if dir.Size <= 0 || dir.Size > maxDirectorySize {
		return Extent{}, errors.New("the ISO's directory is damaged")
	}
	b := make([]byte, dir.Size)
	if _, err := i.r.ReadAt(b, dir.Offset); err != nil {
		return Extent{}, err
	}
	for pos := 0; pos < len(b); {
		length := int(b[pos])
		if length == 0 { // records do not cross sectors: the rest of this one is padding
			pos = (pos/sectorSize + 1) * sectorSize
			continue
		}
		if pos+length > len(b) {
			return Extent{}, errors.New("the ISO's directory is damaged")
		}
		e, id, err := parseRecord(b[pos : pos+length])
		if err != nil {
			return Extent{}, err
		}
		if id == name {
			return e, nil
		}
		pos += length
	}
	return Extent{}, errors.New("not in the ISO")
}

// parseRecord reads a directory record: where the entry lies and its name.
func parseRecord(b []byte) (Extent, string, error) {
	if len(b) < 34 || 33+int(b[32]) > len(b) {
		return Extent{}, "", errors.New("the ISO's directory is damaged")
	}
	e := Extent{
		Offset: int64(binary.LittleEndian.Uint32(b[2:])) * sectorSize,
		Size:   int64(binary.LittleEndian.Uint32(b[10:])),
		dir:    b[25]&2 != 0,
	}
	idEnd := 33 + int(b[32])
	if name := rockRidgeName(b[min(idEnd+(idEnd&1), len(b)):]); name != "" {
		return e, name, nil
	}
	id, _, _ := strings.Cut(string(b[33:idEnd]), ";")
	return e, strings.ToLower(strings.TrimSuffix(id, ".")), nil
}

// rockRidgeName finds the file's real name in the record's system use area. ISO 9660 itself cuts igninfo.json to
// IGNINFO.JSO;1.
func rockRidgeName(area []byte) string {
	var name strings.Builder
	for len(area) >= 4 {
		length := int(area[2])
		if length < 4 || length > len(area) {
			break
		}
		if string(area[:2]) == "NM" && length > 5 {
			name.Write(area[5:length])
		}
		area = area[length:]
	}
	return name.String()
}
