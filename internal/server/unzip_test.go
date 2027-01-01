/*
 * @file unzip_test.go
 * @brief Tests of the extraction of zips that nobody has checked.
 * @author Santiago Caicedo
 */

package server

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// entry is one thing in a zip.
type entry struct {
	name, text string
	mode       fs.FileMode // 0 for a plain file
}

// zipOf makes a zip with the entries.
func zipOf(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		f, err := w.CreateHeader(h)
		if err == nil && !strings.HasSuffix(e.name, "/") {
			_, err = f.Write([]byte(e.text))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// extracted extracts a zip and returns the files written, in order.
func extracted(t *testing.T, data []byte, limit limits) (files []string, top string, err error) {
	t.Helper()
	zipPath, dir := filepath.Join(t.TempDir(), "a.zip"), t.TempDir()
	if err := os.WriteFile(zipPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	top, err = extract(zipPath, dir, limit)
	walkErr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			files = append(files, filepath.ToSlash(rel))
		}
		return err
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	slices.Sort(files)
	return files, top, err
}

// TestExtract checks what is written of a good zip and where the project is.
func TestExtract(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		entries []entry
		files   string
		top     string
	}{
		{"one folder", []entry{{name: "shop/"}, {name: "shop/index.PHP", text: "<?php"}, {name: "shop/lib/a.inc"}, {name: "shop/logo.png"}}, "shop/index.PHP shop/lib/a.inc", "shop"},
		{"macOS folder", []entry{{name: "shop/a.php"}, {name: "__MACOSX/shop/._a.php"}}, "shop/a.php", "shop"},
		{"no folder", []entry{{name: "a.php"}, {name: "lib/b.php"}}, "a.php lib/b.php", ""},
		{"two folders", []entry{{name: "a/a.php"}, {name: "b/b.php"}}, "a/a.php b/b.php", ""},
		{"a file beside the folder", []entry{{name: "a/a.php"}, {name: "README"}}, "a/a.php", ""},
		{"dots that leave nothing", []entry{{name: "a/..b.php"}, {name: "a/...php"}}, "a/...php a/..b.php", "a"},
	} {
		files, top, err := extracted(t, zipOf(t, c.entries...), defaultLimits)
		if err != nil || strings.Join(files, " ") != c.files || top != c.top {
			t.Errorf("%s: files %v, top %q, error %v", c.name, files, top, err)
		}
	}
}

// TestExtractRefuses checks that one bad entry refuses the whole zip and that
// nothing is written.
func TestExtractRefuses(t *testing.T) {
	t.Parallel()
	good := entry{name: "ok/a.php", text: "<?php"}
	for name, bad := range map[string][]entry{
		"absolute":                  {{name: "/etc/a.php"}},
		"parent":                    {{name: "../a.php"}},
		"parent inside":             {{name: "ok/../../a.php"}},
		"parent that comes in":      {{name: "ok/../ok/b.php"}},
		"backslash":                 {{name: `ok\..\a.php`}},
		"NUL":                       {{name: "ok/b.php\x00.png"}},
		"link":                      {{name: "ok/b.php", text: "/etc/passwd", mode: fs.ModeSymlink | 0o777}},
		"link that is no PHP":       {{name: "ok/lib", text: "/etc", mode: fs.ModeSymlink | 0o777}},
		"pipe":                      {{name: "ok/b.php", mode: fs.ModeNamedPipe | 0o600}},
		"twice":                     {{name: "ok/a.php"}},
		"twice in another case":     {{name: "OK/A.php"}},
		"file in a file":            {{name: "ok/a.php/b.php"}},
		"file in place of a folder": {{name: "ok"}},
	} {
		files, _, err := extracted(t, zipOf(t, append([]entry{good}, bad...)...), defaultLimits)
		if !errors.Is(err, errUnsafe) || len(files) != 0 {
			t.Errorf("%s: error %v, files %v", name, err, files)
		}
	}
	if _, _, err := extracted(t, []byte("not a zip"), defaultLimits); !errors.Is(err, errNotZip) {
		t.Errorf("no zip: %v", err)
	}
	if _, _, err := extracted(t, zipOf(t, entry{name: "a.txt"}), defaultLimits); !errors.Is(err, errNoPHP) {
		t.Errorf("no PHP: %v", err)
	}
}

// TestExtractLimits checks the limits, also when the zip lies about a size.
func TestExtractLimits(t *testing.T) {
	t.Parallel()
	limit := limits{entries: 3, total: 100, file: 60}
	text := strings.Repeat("x", 50)
	for _, c := range []struct {
		name    string
		entries []entry
		files   int
		err     error
	}{
		{"fits", []entry{{name: "a.php", text: text}, {name: "b.php", text: text}}, 2, nil},
		{"many entries", []entry{{name: "1"}, {name: "2"}, {name: "3"}, {name: "a.php"}}, 0, errTooBig},
		{"large file left out", []entry{{name: "a.php", text: text}, {name: "b.php", text: text + text}}, 1, nil},
		{"total", []entry{{name: "a.php", text: text}, {name: "b.php", text: text}, {name: "c.php", text: "x"}}, 2, errTooBig},
	} {
		files, _, err := extracted(t, zipOf(t, c.entries...), limit)
		if !errors.Is(err, c.err) || len(files) != c.files {
			t.Errorf("%s: error %v, files %v", c.name, err, files)
		}
	}

	// A file of 5,000 bytes that says it has 10.
	data := zipOf(t, entry{name: "a.php", text: "<?php"}, entry{name: "b.php", text: strings.Repeat("y", 5000)})
	real := binary.LittleEndian.AppendUint32(nil, 5000)
	data = bytes.ReplaceAll(data, real, []byte{10, 0, 0, 0})
	if _, _, err := extracted(t, data, limit); !errors.Is(err, errNotZip) {
		t.Errorf("false size: error %v", err)
	}
}
