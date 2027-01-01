/*
 * @file unzip.go
 * @brief Extracts the PHP files of a zip that nobody has checked before.
 * @author Santiago Caicedo
 */

package server

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// Why a zip is refused.
var (
	errNotZip = errors.New("not a readable zip")
	errUnsafe = errors.New("unsafe zip")
	errTooBig = errors.New("zip over the limits")
	errNoPHP  = errors.New("no PHP files in the zip")
)

// limits are how much of a zip is extracted.
type limits struct {
	entries int   // files and folders in the zip
	total   int64 // bytes of all the files written
	file    int64 // bytes of one file; a larger one is left out
}

// defaultLimits are the limits of the web page.
var defaultLimits = limits{entries: 20000, total: 300 << 20, file: 20 << 20}

// phpFiles are the endings of the files that are extracted. The analysis
// reads no others.
var phpFiles = []string{".php", ".inc", ".phtml", ".tpl", ".module"}

// extract writes the PHP files of the zip into dir, which must be empty. It
// refuses the whole zip, before writing anything, when one entry has a path
// that leaves the folder, is a link or a special file, or takes the place of
// another. It returns the only folder at the top of the zip, or "" when there
// is more than one thing there.
func extract(zipPath, dir string, limit limits) (top string, err error) {
	z, err := zip.OpenReader(zipPath)
	// The reader warns about unsafe paths, and they are all checked below.
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return "", fmt.Errorf("%w: %v", errNotZip, err)
	}
	defer z.Close()
	if len(z.File) > limit.entries {
		return "", fmt.Errorf("%w: %d entries", errTooBig, len(z.File))
	}
	files, err := check(z.File)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	left, written := limit.total, 0
	for _, f := range files {
		if f.UncompressedSize64 > uint64(limit.file) {
			continue
		}
		n, err := write(root, f, min(limit.file, left))
		left -= n
		switch {
		case err == nil:
			written++
		case !errors.Is(err, errTooBig):
			return "", err
		case left <= 0 || n < limit.file:
			return "", err // the limit of the whole zip
		}
	}
	if written == 0 {
		return "", errNoPHP
	}
	return topFolder(z.File), nil
}

// check looks at every entry and returns the PHP files.
func check(entries []*zip.File) ([]*zip.File, error) {
	var files []*zip.File
	kind := make(map[string]string) // path in lower case -> "file" or "folder"
	for _, f := range entries {
		name := strings.TrimSuffix(f.Name, "/")
		if name == "" || strings.ContainsAny(name, "\\\x00") || path.IsAbs(name) || path.Clean(name) != name ||
			name == "." || name == ".." || strings.HasPrefix(name, "../") {
			return nil, fmt.Errorf("%w: path %q", errUnsafe, f.Name)
		}
		mode := f.Mode()
		if !mode.IsRegular() && !mode.IsDir() {
			return nil, fmt.Errorf("%w: %q is not a file", errUnsafe, f.Name)
		}
		lower := strings.ToLower(name)
		for folder := path.Dir(lower); folder != "."; folder = path.Dir(folder) {
			if kind[folder] == "file" {
				return nil, fmt.Errorf("%w: %q is inside a file", errUnsafe, f.Name)
			}
			kind[folder] = "folder"
		}
		if mode.IsDir() {
			if kind[lower] == "file" {
				return nil, fmt.Errorf("%w: %q is there twice", errUnsafe, f.Name)
			}
			kind[lower] = "folder"
			continue
		}
		if kind[lower] != "" {
			return nil, fmt.Errorf("%w: %q is there twice", errUnsafe, f.Name)
		}
		kind[lower] = "file"
		if isPHP(lower) && !strings.HasPrefix(name, "__MACOSX/") {
			files = append(files, f)
		}
	}
	return files, nil
}

// isPHP reports whether a file, named in lower case, is one that is analysed.
func isPHP(name string) bool {
	for _, ending := range phpFiles {
		if strings.HasSuffix(name, ending) {
			return true
		}
	}
	return false
}

// write extracts one file with at most max bytes. The size that the zip
// declares may be false, so what is written is counted. A file over the limit
// is deleted. It returns how many bytes it wrote, at most max.
func write(root *os.Root, f *zip.File, max int64) (int64, error) {
	src, err := f.Open()
	if err != nil {
		return 0, fmt.Errorf("%w: %v", errNotZip, err)
	}
	defer src.Close()
	if folder := path.Dir(f.Name); folder != "." {
		if err := root.MkdirAll(folder, 0o700); err != nil {
			return 0, err
		}
	}
	dst, err := root.OpenFile(f.Name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(dst, io.LimitReader(src, max))
	if closeErr := dst.Close(); closeErr != nil {
		return n, closeErr
	}
	if err != nil {
		return n, fmt.Errorf("%w: %v", errNotZip, err)
	}
	if more, _ := io.CopyN(io.Discard, src, 1); more > 0 {
		return n, errors.Join(fmt.Errorf("%w: %q", errTooBig, f.Name), root.Remove(f.Name))
	}
	return n, nil
}

// topFolder returns the folder that holds everything in the zip, or "". The
// folder that macOS adds does not count.
func topFolder(entries []*zip.File) string {
	top := ""
	for _, f := range entries {
		first, _, inside := strings.Cut(f.Name, "/")
		if first == "__MACOSX" {
			continue
		}
		if !inside || top != "" && first != top {
			return ""
		}
		top = first
	}
	return top
}
