// Package isotest makes the small images that tests of the ISO and of the boot server read.
package isotest

import (
	"encoding/binary"
	"strings"
)

const sectorSize = 2048

// ISO makes a small ISO with Rock Ridge names out of files such as images/ignition.img: one folder deep.
func ISO(files map[string]string) []byte {
	dirs := map[string]map[string]string{}
	for path, data := range files {
		d, f, _ := strings.Cut(path, "/")
		if dirs[d] == nil {
			dirs[d] = map[string]string{}
		}
		dirs[d][f] = data
	}
	img := make([]byte, 40*sectorSize)
	next := 20
	place := func(data []byte) uint32 {
		at := next
		next = at + len(data)/sectorSize + 1
		for len(img) < next*sectorSize {
			img = append(img, make([]byte, sectorSize)...)
		}
		copy(img[at*sectorSize:], data)
		return uint32(at)
	}
	// The names are cut as mkisofs does; the real ones are in a Rock Ridge NM entry.
	record := func(real string, at, size uint32, dir bool) []byte {
		name, ext, _ := strings.Cut(strings.ToUpper(real), ".")
		if ext != "" {
			name += "." + ext[:min(3, len(ext))] + ";1"
		}
		b := make([]byte, 33+len(name)+(len(name)+1)%2)
		if real != "\x00" {
			b = append(append(b, 'N', 'M', byte(5+len(real)), 1, 0), real...)
		}
		b = append(b, make([]byte, len(b)%2)...)
		b[0] = byte(len(b))
		binary.LittleEndian.PutUint32(b[2:], at)
		binary.LittleEndian.PutUint32(b[10:], size)
		if dir {
			b[25] = 2
		}
		b[32] = byte(len(name))
		copy(b[33:], name)
		return b
	}
	var root []byte
	for d, entries := range dirs {
		var dir []byte
		for f, data := range entries {
			dir = append(dir, record(f, place([]byte(data)), uint32(len(data)), false)...)
		}
		full := make([]byte, sectorSize)
		copy(full, dir)
		root = append(root, record(d, place(full), sectorSize, true)...)
	}
	full := make([]byte, sectorSize)
	copy(full, root)
	rootAt := place(full)
	desc := img[16*sectorSize:]
	desc[0] = 1
	copy(desc[1:], "CD001")
	copy(desc[156:190], record("\x00", rootAt, sectorSize, true))
	return img
}

// FAT makes a file system as in the ISO's EFI image, with one file at EFI/BOOT/<name>. wide: FAT16, else FAT12. The
// file's clusters lie backwards, so that a reader has to follow the chain.
func FAT(name string, data []byte, wide bool) []byte {
	const sector, reserved, rootEntries = 512, 1, 16
	clusters, fatSectors := 3000, 9
	if wide {
		clusters, fatSectors = 5000, 20
	}
	rootAt := (reserved + 2*fatSectors) * sector
	dataAt := rootAt + rootEntries*32
	img := make([]byte, dataAt+clusters*sector)
	put16 := func(at, v int) { binary.LittleEndian.PutUint16(img[at:], uint16(v)) }
	put16(11, sector)
	img[13], img[16] = 1, 2
	put16(14, reserved)
	put16(17, rootEntries)
	put16(19, len(img)/sector)
	put16(22, fatSectors)

	link := func(cluster, next int) {
		if wide {
			put16(reserved*sector+cluster*2, next&0xffff)
			return
		}
		at := reserved*sector + cluster + cluster/2
		old := int(binary.LittleEndian.Uint16(img[at:]))
		if cluster%2 == 1 {
			put16(at, old&0x000f|(next&0xfff)<<4)
		} else {
			put16(at, old&0xf000|next&0xfff)
		}
	}
	entry := func(at int, name string, attributes byte, first, size int) {
		stem, extension, _ := strings.Cut(strings.ToUpper(name), ".")
		copy(img[at:], "           ")
		copy(img[at:], stem)
		copy(img[at+8:], extension)
		img[at+11] = attributes
		put16(at+26, first)
		binary.LittleEndian.PutUint32(img[at+28:], uint32(size))
	}
	const end, folder = 0xffff, 0x10
	cluster := func(n int) int { return dataAt + (n-2)*sector }
	entry(rootAt, "a volume", 0x08, 0, 0)
	entry(rootAt+32, "EFI", folder, 2, 0)
	entry(cluster(2), "BOOT", folder, 3, 0)
	img[cluster(3)] = 0xe5 // a file that was deleted
	last := 4 + (len(data)+sector-1)/sector - 1
	entry(cluster(3)+32, name, 0x20, last, len(data))
	link(2, end)
	link(3, end)
	for n := last; n >= 4; n-- {
		copy(img[cluster(n):cluster(n)+sector], data[(last-n)*sector:])
		link(n, n-1)
	}
	link(4, end)
	return img
}
