package isoeditor

import (
	"bytes"
	"strings"
	"testing"

	"github.com/kalik1/cloister/operator/internal/metal/isoeditor/isotest"
)

func TestEFIFile(t *testing.T) {
	want := []byte(strings.Repeat("signed by Fedora ", 200)) // more than one cluster, and not a whole number of them
	for name, wide := range map[string]bool{"FAT12, as for x86_64": false, "FAT16, as for aarch64": true} {
		t.Run(name, func(t *testing.T) {
			image, _ := testISO(t, map[string]string{"images/efiboot.img": string(isotest.FAT("BOOTX64.EFI", want, wide))})
			got, err := image.EFIFile("EFI/BOOT/bootx64.efi")
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("got %d bytes, %v; want %d", len(got), err, len(want))
			}
			for _, not := range []string{"EFI/BOOT/grubx64.efi", "EFI/BOOT", "EFI/BOOT/bootx64.efi/x", "bootx64.efi"} {
				if _, err := image.EFIFile(not); err == nil {
					t.Errorf("%s was found", not)
				}
			}
		})
	}
}

func TestEFIFileInABrokenImage(t *testing.T) {
	loop := isotest.FAT("BOOTX64.EFI", make([]byte, 1024), true)
	copy(loop[512+2*4:], []byte{5, 0}) // cluster 4, the last one, leads back to the first
	for name, img := range map[string][]byte{
		"none":             nil,
		"no file system":   make([]byte, 4096),
		"cut off":          isotest.FAT("BOOTX64.EFI", make([]byte, 1024), true)[:4096],
		"a chain in rings": loop,
	} {
		files := map[string]string{"images/other": "x"}
		if img != nil {
			files["images/efiboot.img"] = string(img)
		}
		image, _ := testISO(t, files)
		if got, err := image.EFIFile("EFI/BOOT/BOOTX64.EFI"); err == nil {
			t.Errorf("%s: got %d bytes and no error", name, len(got))
		}
	}
}
