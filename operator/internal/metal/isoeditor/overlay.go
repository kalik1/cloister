package isoeditor

import "io"

// patch replaces the bytes from at on.
type patch struct {
	at   int64
	data []byte
}

// overlay reads the base with the patches over it. Reads may start and end anywhere, so ranges of the customized
// ISO work like ranges of a file.
type overlay struct {
	base    io.ReaderAt
	patches []patch
}

func (o *overlay) ReadAt(p []byte, off int64) (int, error) {
	n, err := o.base.ReadAt(p, off)
	end := off + int64(n)
	for _, c := range o.patches {
		from, to := max(off, c.at), min(end, c.at+int64(len(c.data)))
		if from < to {
			copy(p[from-off:to-off], c.data[from-c.at:to-c.at])
		}
	}
	return n, err
}
