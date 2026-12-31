package identity

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type member struct {
	name, desc string
	flags      uint16
}
type class struct {
	name            string
	parents         []string
	fields, methods []member
}

// Read only declarations. No application bytecode or class initializers run.
type classReader struct {
	data []byte
	err  error
}

func (r *classReader) take(n int) []byte {
	if n < 0 || len(r.data) < n {
		r.err = io.ErrUnexpectedEOF
		return nil
	}
	b := r.data[:n]
	r.data = r.data[n:]
	return b
}
func (r *classReader) word() uint16 {
	b := r.take(2)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint16(b)
}
func (r *classReader) size() uint32 {
	b := r.take(4)
	if b == nil {
		return 0
	}
	return binary.BigEndian.Uint32(b)
}
func parseClass(data []byte) (class, error) {
	r := classReader{data: data}
	var c class
	if r.size() != 0xcafebabe {
		return c, errors.New("bad class magic")
	}
	r.take(4)
	n := int(r.word())
	names := make(map[uint16]string)
	refs := make(map[uint16]uint16)
	for i := 1; i < n; i++ {
		t := r.take(1)
		if t == nil {
			return c, r.err
		}
		switch t[0] {
		case 1:
			names[uint16(i)] = string(r.take(int(r.word())))
		case 7:
			refs[uint16(i)] = r.word()
		case 8, 16, 19, 20:
			r.take(2)
		case 3, 4, 9, 10, 11, 12, 17, 18:
			r.take(4)
		case 5, 6:
			r.take(8)
			i++
		case 15:
			r.take(3)
		default:
			return c, fmt.Errorf("unknown class constant %d", t[0])
		}
	}
	r.word()
	c.name = names[refs[r.word()]]
	if parent := names[refs[r.word()]]; parent != "" {
		c.parents = append(c.parents, parent)
	}
	for range r.word() {
		c.parents = append(c.parents, names[refs[r.word()]])
	}
	for _, list := range []*[]member{&c.fields, &c.methods} {
		for range r.word() {
			m := member{flags: r.word(), name: names[r.word()], desc: names[r.word()]}
			if m.name == "" || m.desc == "" {
				return c, errors.New("invalid class member")
			}
			*list = append(*list, m)
			for range r.word() {
				r.word()
				r.take(int(r.size()))
				if r.err != nil {
					return c, r.err
				}
			}
		}
	}
	if c.name == "" {
		return c, errors.New("missing class name")
	}
	return c, r.err
}

type library struct {
	classes   map[string]class
	remaining int64
}

func (l *library) add(data []byte, jar bool, depth int) error {
	if !jar {
		c, err := parseClass(data)
		if err == nil {
			if _, exists := l.classes[c.name]; !exists {
				l.classes[c.name] = c
			}
		}
		return err
	}
	if depth >= 6 {
		return errors.New("too many nested jars")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return err
	}
	for _, f := range z.File {
		nested := strings.HasSuffix(f.Name, ".jar")
		if !nested && !strings.HasSuffix(f.Name, ".class") || strings.HasPrefix(f.Name, "META-INF/versions/") {
			continue
		}
		if f.UncompressedSize64 > uint64(l.remaining) {
			return errors.New("classpath exceeds size limit")
		}
		file, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(file, l.remaining+1))
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			return errors.Join(err, closeErr)
		}
		l.remaining -= int64(len(b))
		if l.remaining < 0 {
			return errors.New("classpath exceeds size limit")
		}
		if err := l.add(b, nested, depth+1); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	return nil
}
func readLibrary(cp string) (library, error) {
	l := library{classes: map[string]class{}, remaining: 512 << 20}
	for _, path := range filepath.SplitList(cp) {
		st, err := os.Stat(path)
		if err != nil {
			return l, err
		}
		if !st.Mode().IsRegular() || st.Size() > l.remaining {
			return l, errors.New("expected jars totaling at most 512 MiB expanded")
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return l, err
		}
		l.remaining -= int64(len(b))
		if err := l.add(b, true, 0); err != nil {
			return l, fmt.Errorf("%s: %w", path, err)
		}
	}
	return l, nil
}
