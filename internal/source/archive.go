package source

import (
	"archive/zip"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
)

// Java keeps the source of its libraries in archives: x-1.2-sources.jar in
// Maven's and Gradle's caches, src.zip in a JDK. A file in one is read into
// memory, never unpacked to a path the archive names.

// IsArchive reports whether the operator named an archive at p, by its
// name: a directory is never called so.
func IsArchive(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	return ext == ".jar" || ext == ".zip"
}

// isSourceArchive reports whether an archive met in a directory holds
// source.
func isSourceArchive(name string) bool {
	return strings.HasSuffix(name, "-sources.jar") || name == "src.zip"
}

// list calls each for the source files called one of names, nil for all, in
// the archive at p.
func list(p string, names map[string]bool, each func(rel string) error) error {
	r, err := zip.OpenReader(p)
	if err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	defer func() { _ = r.Close() }()
	for _, f := range r.File {
		if !f.Mode().IsRegular() || !fs.ValidPath(f.Name) || !extensions[strings.ToLower(path.Ext(f.Name))] ||
			names != nil && !names[path.Base(f.Name)] {
			continue
		}
		if err := each(f.Name); err != nil {
			return err
		}
	}
	return nil
}

// inArchive is the archive f is in and its name there.
func (f File) inArchive() (zip, name string, ok bool) {
	if IsArchive(f.Root.Path) {
		return f.Root.Path, f.Rel, true
	}
	dir, name, ok := strings.Cut(f.Rel, archive+"/")
	if !ok || !isSourceArchive(path.Base(dir)) {
		return "", "", false
	}
	return filepath.Join(f.Root.Path, filepath.FromSlash(dir)), name, true
}

// extract is the file called name in the archive at p.
func extract(p, name string) ([]byte, error) {
	r, err := zip.OpenReader(p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	f, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	// The size an archive states may be a lie.
	data, err := io.ReadAll(io.LimitReader(f, MaxSize+1))
	if err == nil && len(data) > MaxSize {
		return nil, errUnshown
	}
	return data, err
}

// Text is the contents of f, for a copy where f is in an archive, which an
// editor cannot open; ok says whether it is.
func (f File) Text() (data []byte, ok bool, err error) {
	if _, _, ok = f.inArchive(); !ok {
		return nil, false, nil
	}
	data, err = contents(f)
	return data, true, err
}
