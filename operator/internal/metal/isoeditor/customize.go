package isoeditor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// ignitionInfo is coreos/igninfo.json.
type ignitionInfo struct {
	File   string `json:"file"`
	Offset int64  `json:"offset"`
	Length int64  `json:"length"`
}

// kargsInfo is coreos/kargs.json.
type kargsInfo struct {
	Default string `json:"default"`
	Size    int64  `json:"size"`
	Files   []struct {
		Path   string  `json:"path"`
		Offset int64   `json:"offset"`
		Pad    *string `json:"pad"`
		End    *string `json:"end"`
	} `json:"files"`
}

const maxInfoSize = 64 << 10

// Customize returns the ISO with an Ignition config and more kernel arguments in it. It has the size of the base.
func (i *Image) Customize(ignition []byte, kernelArguments []string) (io.ReaderAt, error) {
	ign, err := i.ignitionPatch(ignition)
	if err != nil {
		return nil, err
	}
	patches := []patch{ign}
	if len(kernelArguments) > 0 {
		kargs, err := i.kargsPatches(kernelArguments)
		if err != nil {
			return nil, err
		}
		patches = append(patches, kargs...)
	}
	return &overlay{base: i.r, patches: patches}, nil
}

// CheckKernelArguments refuses what could end the boot loader's command and start another. The arguments go into
// the command lines of GRUB, ISOLINUX and iPXE, one after the other with spaces between: iPXE takes && and || as
// the end of a command also when they are an argument of their own, and GRUB keeps & | < > for itself.
func CheckKernelArguments(arguments []string) error {
	for _, a := range arguments {
		if strings.ContainsAny(a, " \t\r\n\"'\\{}$;#&|<>") || a == "" {
			return fmt.Errorf("kernel argument %q: spaces, quotes and the signs \\ { } $ ; # & | < > cannot be used", a)
		}
	}
	return nil
}

func (i *Image) ignitionPatch(config []byte) (patch, error) {
	var info ignitionInfo
	if err := i.readInfo("coreos/igninfo.json", &info); err != nil {
		return patch{}, err
	}
	file, err := i.Find(info.File)
	if err != nil {
		return patch{}, err
	}
	if info.Length == 0 {
		info.Length = file.Size - info.Offset
	}
	if info.Offset < 0 || info.Length <= 0 || info.Offset+info.Length > file.Size {
		return patch{}, fmt.Errorf("the ISO's Ignition area does not fit in %s; the image is damaged", info.File)
	}
	packed, err := ignitionArchive(config)
	if err != nil {
		return patch{}, err
	}
	if int64(len(packed)) > info.Length {
		return patch{}, fmt.Errorf("the Ignition config needs %d bytes and the ISO has room for %d", len(packed), info.Length)
	}
	area := make([]byte, info.Length) // the rest must be zeros: the kernel skips them between archives
	copy(area, packed)
	return patch{at: file.Offset + info.Offset, data: area}, nil
}

func (i *Image) kargsPatches(more []string) ([]patch, error) {
	if err := CheckKernelArguments(more); err != nil {
		return nil, err
	}
	var info kargsInfo
	if err := i.readInfo("coreos/kargs.json", &info); err != nil {
		return nil, err
	}
	line := strings.TrimSpace(info.Default) + " " + strings.Join(more, " ")
	var out []patch
	for _, f := range info.Files {
		file, err := i.Find(f.Path)
		if err != nil {
			return nil, err
		}
		if f.Offset < 0 || info.Size < 0 || f.Offset+info.Size > file.Size {
			return nil, fmt.Errorf("the ISO's kernel argument area does not fit in %s; the image is damaged", f.Path)
		}
		end, pad := "\n", "#"
		if f.End != nil {
			end = *f.End
		}
		if f.Pad != nil {
			pad = *f.Pad
		}
		text := line + end
		room := info.Size - int64(len(text))
		if room < 0 {
			return nil, fmt.Errorf("the kernel arguments need %d bytes and the ISO has room for %d: use fewer", len(text), info.Size)
		}
		if len(pad) != 1 {
			return nil, fmt.Errorf("the ISO pads its kernel arguments with %q, which Cloister does not know", pad)
		}
		out = append(out, patch{at: file.Offset + f.Offset, data: append([]byte(text), bytes.Repeat([]byte(pad), int(room))...)})
	}
	return out, nil
}

func (i *Image) readInfo(path string, into any) error {
	b, err := i.readSmall(path, maxInfoSize)
	if err != nil {
		return fmt.Errorf("this is not a Fedora CoreOS live ISO Cloister can customize: %w", err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		return fmt.Errorf("%s in the ISO: %w", path, err)
	}
	return nil
}
