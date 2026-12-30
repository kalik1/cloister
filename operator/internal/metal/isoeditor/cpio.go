package isoeditor

import (
	"bytes"
	"compress/gzip"
	"fmt"
)

// ignitionArchive packs an Ignition config the way the live system's initrd expects it: a compressed cpio (newc)
// with one file, config.ign, that the kernel unpacks next to the initrd's own files.
func ignitionArchive(config []byte) ([]byte, error) {
	return Archive(ArchiveFile{Name: "config.ign", Mode: 0o600, Content: config})
}

// ArchiveFile is a file to add to an initrd. Its name has no slash at the beginning.
type ArchiveFile struct {
	Name    string
	Mode    int
	Content []byte
}

// Archive packs files so that they can be put behind an initrd: the kernel unpacks them over the initrd's own. It has
// no entries for folders, which would replace a link of the same name: the folders must be there.
func Archive(files ...ArchiveFile) ([]byte, error) {
	var raw bytes.Buffer
	for _, f := range files {
		writeEntry(&raw, f.Name, 0o100000|f.Mode, f.Content)
	}
	writeEntry(&raw, "TRAILER!!!", 0, nil)

	var packed bytes.Buffer
	z, err := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := z.Write(raw.Bytes()); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return packed.Bytes(), nil
}

func writeEntry(b *bytes.Buffer, name string, mode int, data []byte) {
	// magic, inode, mode, uid, gid, links, mtime, size, device (2), special device (2), name's length, checksum
	fmt.Fprintf(b, "070701%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X",
		0, mode, 0, 0, 1, 0, len(data), 0, 0, 0, 0, len(name)+1, 0)
	b.WriteString(name)
	b.WriteByte(0)
	pad4(b)
	b.Write(data)
	pad4(b)
}

func pad4(b *bytes.Buffer) {
	for b.Len()%4 != 0 {
		b.WriteByte(0)
	}
}
