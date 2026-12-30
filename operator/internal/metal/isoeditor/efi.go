package isoeditor

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

// efiImage is the FAT image in the ISO that UEFI firmware starts from. The loaders that Fedora signed are nowhere else.
const efiImage = "images/efiboot.img"

// maxEFIFile is far more than any loader has.
const maxEFIFile = 16 << 20

var errFAT = errors.New(efiImage + ": not a FAT12 or FAT16 file system that this can read")

// EFIFile reads a file of the ISO's EFI image, such as EFI/fedora/shimx64.efi. Only names of the form 8.3 are found.
func (i *Image) EFIFile(path string) ([]byte, error) {
	e, err := i.Find(efiImage)
	if err != nil {
		return nil, err
	}
	fat, err := openFAT(i.Section(e))
	if err != nil {
		return nil, err
	}
	data, err := fat.file(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %s: %w", efiImage, path, err)
	}
	return data, nil
}

type fat struct {
	r io.ReaderAt
	// table is the first FAT; wide: its entries have 16 bits and not 12.
	table []byte
	wide  bool
	// root is where the root folder begins, data where cluster 2 does.
	root, rootSize, data, cluster int64
	clusters                      int
}

func openFAT(r io.ReaderAt) (*fat, error) {
	b := make([]byte, 512)
	if _, err := r.ReadAt(b, 0); err != nil {
		return nil, fmt.Errorf("%s: %w", efiImage, err)
	}
	u16 := func(at int) int64 { return int64(binary.LittleEndian.Uint16(b[at:])) }
	sector, perCluster, reserved, tables := u16(11), int64(b[13]), u16(14), int64(b[16])
	total, size := u16(19), u16(22)
	if total == 0 {
		total = int64(binary.LittleEndian.Uint32(b[32:]))
	}
	if sector < 512 || perCluster == 0 || reserved == 0 || tables == 0 || size == 0 {
		return nil, errFAT
	}
	f := &fat{r: r, root: (reserved + tables*size) * sector, rootSize: u16(17) * 32, cluster: perCluster * sector}
	f.data = f.root + (f.rootSize+sector-1)/sector*sector
	f.clusters = int((total*sector - f.data) / f.cluster)
	f.wide = f.clusters >= 4085
	if f.clusters <= 0 || f.clusters >= 65525 {
		return nil, errFAT
	}
	f.table = make([]byte, size*sector)
	if _, err := r.ReadAt(f.table, reserved*sector); err != nil {
		return nil, fmt.Errorf("%s: %w", efiImage, err)
	}
	return f, nil
}

func (f *fat) file(path string) ([]byte, error) {
	folder := make([]byte, f.rootSize)
	if _, err := f.r.ReadAt(folder, f.root); err != nil {
		return nil, err
	}
	parts := strings.Split(path, "/")
	for n, name := range parts {
		first, size, isFolder, ok := entry(folder, name)
		last := n == len(parts)-1
		if !ok || isFolder == last {
			return nil, errors.New("not there")
		}
		data, err := f.chain(first)
		if err != nil {
			return nil, err
		}
		if last {
			if size > int64(len(data)) {
				return nil, errors.New("it is cut off")
			}
			return data[:size], nil
		}
		folder = data
	}
	return nil, errors.New("not there")
}

// entry finds a name in a folder by its short form; long names are only a decoration beside it.
func entry(folder []byte, name string) (first int, size int64, isFolder, ok bool) {
	for ; len(folder) >= 32 && folder[0] != 0; folder = folder[32:] {
		attributes := folder[11]
		if folder[0] == 0xe5 || attributes&0x08 != 0 { // deleted; a volume's label or a piece of a long name
			continue
		}
		short := strings.TrimRight(string(folder[:8]), " ")
		if extension := strings.TrimRight(string(folder[8:11]), " "); extension != "" {
			short += "." + extension
		}
		if strings.EqualFold(short, name) {
			return int(binary.LittleEndian.Uint16(folder[26:])), int64(binary.LittleEndian.Uint32(folder[28:])), attributes&0x10 != 0, true
		}
	}
	return 0, 0, false, false
}

// chain reads the clusters of a file or a folder, one after the other.
func (f *fat) chain(at int) ([]byte, error) {
	var out []byte
	for at >= 2 && at < f.clusters+2 {
		if len(out) >= maxEFIFile {
			return nil, errors.New("it is too large, or its chain has no end")
		}
		b := make([]byte, f.cluster)
		if _, err := f.r.ReadAt(b, f.data+int64(at-2)*f.cluster); err != nil {
			return nil, err
		}
		out = append(out, b...)
		next, err := f.next(at)
		if err != nil {
			return nil, err
		}
		at = next
	}
	return out, nil
}

func (f *fat) next(at int) (int, error) {
	place := at * 2
	if !f.wide {
		place = at + at/2
	}
	if place+2 > len(f.table) {
		return 0, errFAT
	}
	v := int(binary.LittleEndian.Uint16(f.table[place:]))
	switch {
	case f.wide:
	case at%2 == 1:
		v >>= 4
	default:
		v &= 0xfff
	}
	return v, nil
}
