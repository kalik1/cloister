package isoeditor

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"os"
	"strings"
	"testing"
)

// testISO builds a tiny ISO 9660 image with the files Cloister needs.
func testISO(t *testing.T, files map[string]string) (*Image, []byte) {
	t.Helper()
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
	desc := img[primaryDescriptorAt:]
	desc[0] = 1
	copy(desc[1:], "CD001")
	copy(desc[156:190], record("\x00", rootAt, sectorSize, true))
	image, err := Open(bytes.NewReader(img), int64(len(img)))
	if err != nil {
		t.Fatal(err)
	}
	return image, img
}

func coreosFiles() map[string]string {
	return map[string]string{
		"coreos/igninfo.json": `{"file":"images/ignition.img"}`,
		"coreos/kargs.json":   `{"default":"rw a=b","files":[{"path":"efi/grub.cfg","offset":6,"pad":"#","end":"\n"}],"size":40}`,
		"images/ignition.img": strings.Repeat("\x00", 4096),
		"efi/grub.cfg":        "linux rw a=b\n" + strings.Repeat("#", 33) + " AREA\ninitrd x\n",
	}
}

func TestCustomize(t *testing.T) {
	image, base := testISO(t, coreosFiles())
	config := []byte(`{"ignition":{"version":"3.4.0"}}`)
	out, err := image.Customize(config, []string{"console=ttyS0"})
	if err != nil {
		t.Fatal(err)
	}
	whole := make([]byte, len(base))
	if _, err := io.ReadFull(io.NewSectionReader(out, 0, int64(len(base))), whole); err != nil {
		t.Fatal(err)
	}

	changed, err := Open(bytes.NewReader(whole), int64(len(whole)))
	if err != nil {
		t.Fatal(err)
	}
	grub, err := changed.readSmall("efi/grub.cfg", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if want := "linux rw a=b console=ttyS0\n" + strings.Repeat("#", 19) + " AREA\ninitrd x\n"; string(grub) != want {
		t.Errorf("grub.cfg:\n%q, want\n%q", grub, want)
	}
	if got := unpack(t, changed); !bytes.Contains(got, config) || !bytes.Contains(got, []byte("config.ign\x00")) {
		t.Errorf("the Ignition config is not in the archive: %q", got)
	}

	// Any range must be the same bytes as the whole file: browsers and BMCs read in pieces.
	e, _ := image.Find("images/ignition.img")
	for _, r := range [][2]int64{{0, 10}, {e.Offset - 5, 10}, {e.Offset + 3, 7}, {e.Offset + 4090, 20}, {e.Offset - 100, 5000}} {
		part := make([]byte, r[1])
		if _, err := out.ReadAt(part, r[0]); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(part, whole[r[0]:r[0]+r[1]]) {
			t.Errorf("range %v differs from the whole", r)
		}
	}
}

func unpack(t *testing.T, image *Image) []byte {
	t.Helper()
	area, err := image.readSmall("images/ignition.img", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	z, err := gzip.NewReader(bytes.NewReader(area))
	if err != nil {
		t.Fatal(err)
	}
	z.Multistream(false)
	got, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// A kernel argument must stay one argument of one command, in every boot loader it reaches.
func TestCheckKernelArguments(t *testing.T) {
	for name, c := range map[string]struct {
		arguments []string
		ok        bool
	}{
		"none":                      {nil, true},
		"a serial console":          {[]string{"console=tty0", "console=ttyS0,115200n8"}, true},
		"a static address":          {[]string{"ip=192.0.2.5::192.0.2.1:255.255.255.0:rack-1:eno1:none", "rd.neednet=1"}, true},
		"empty":                     {[]string{""}, false},
		"two in one":                {[]string{"a b"}, false},
		"a newline":                 {[]string{"a\nlinux /evil"}, false},
		"the end of a command":      {[]string{"a;reboot"}, false},
		"a variable":                {[]string{"a=${b}"}, false},
		"iPXE: and then":            {[]string{"&&", "chain", "http://192.0.2.9/x.ipxe"}, false},
		"iPXE: or else":             {[]string{"||", "chain", "http://192.0.2.9/x.ipxe"}, false},
		"an operator inside a word": {[]string{"a=b&&c"}, false},
		"a pipe":                    {[]string{"a|b"}, false},
		"a redirection":             {[]string{"a>b"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if err := CheckKernelArguments(c.arguments); (err == nil) != c.ok {
				t.Errorf("error %v, want ok=%v", err, c.ok)
			}
		})
	}
}

func TestCustomizeRefuses(t *testing.T) {
	image, _ := testISO(t, coreosFiles())
	for name, c := range map[string]struct {
		config string
		kargs  []string
	}{
		"a newline would add a grub command": {"{}", []string{"a\nlinux /evil"}},
		"a variable":                         {"{}", []string{"a=$b"}},
		"too many arguments":                 {"{}", []string{strings.Repeat("x", 60)}},
		"a config that does not fit":         {noise(9000), nil},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := image.Customize([]byte(c.config), c.kargs); err == nil {
				t.Error("want an error")
			}
		})
	}
	if _, err := Open(bytes.NewReader(make([]byte, 40*sectorSize)), 40*sectorSize); err == nil {
		t.Error("zeros are not an ISO")
	}
}

// noise does not compress well.
func noise(n int) string {
	b, x := make([]byte, n), uint32(1)
	for i := range b {
		x = x*1664525 + 1013904223
		b[i] = byte(x >> 24)
	}
	return string(b)
}

// TestRealISO checks a real Fedora CoreOS ISO when CLOISTER_TEST_ISO names one.
func TestRealISO(t *testing.T) {
	path := os.Getenv("CLOISTER_TEST_ISO")
	if path == "" {
		t.Skip("CLOISTER_TEST_ISO is not set")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	image, err := Open(f, st.Size())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"images/pxeboot/vmlinuz", "images/pxeboot/initrd.img", "images/pxeboot/rootfs.img"} {
		if _, err := image.Find(p); err != nil {
			t.Error(err)
		}
	}
	out, err := image.Customize([]byte(`{"ignition":{"version":"3.4.0"}}`), []string{"console=ttyS0"})
	if err != nil {
		t.Fatal(err)
	}
	e, err := image.Find("EFI/fedora/grub.cfg")
	if err != nil {
		t.Fatal(err)
	}
	grub := make([]byte, e.Size)
	if _, err := out.ReadAt(grub, e.Offset); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(grub), " ignition.platform.id=metal console=ttyS0\n####") {
		t.Errorf("unexpected grub.cfg:\n%s", grub)
	}
}
