/*
 * @file server_test.go
 * @brief Tests of the web page, with an analysis that the test controls.
 * @author Santiago Caicedo
 */

package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// site is a running page and the folder where it works.
type site struct {
	*httptest.Server
	page *Server
	dir  string
	stop context.CancelFunc
}

// newSite starts the page with the given analysis.
func newSite(t *testing.T, analyze Analyze) site {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	s := site{dir: t.TempDir(), stop: stop}
	own := func(host string) bool { return strings.HasPrefix(host, "127.0.0.1:") }
	s.page = New(ctx, s.dir, own, analyze)
	s.Server = httptest.NewServer(s.page)
	t.Cleanup(func() {
		stop()
		s.Close()
		if err := s.page.Wait(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return s
}

// good is an analysis that checks the project and writes every file.
func good(_ context.Context, dir, outDir, name string) error {
	if _, err := os.Stat(filepath.Join(dir, "a.php")); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(outDir, "parches"), 0o700); err != nil {
		return err
	}
	for file, text := range map[string]string{
		"informe.html": "<p>report of " + name, "informe.md": "# <b>" + name,
		"resumen.json":           `{"defensas_probadas": 4, "cumplen": 3, "fallan": 1, "reparadas": 1, "ataques_por_defensa": 24431}`,
		"parches/01-clean.patch": "--- a\n",
		"parches/notes.txt":      "secret",
		"crisol.log":             "secret",
	} {
		if err := os.WriteFile(filepath.Join(outDir, file), []byte(text), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// send uploads a zip and returns the answer without following it.
func (s site) send(t *testing.T, field, file string, data []byte, headers ...string) *http.Response {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile(field, file)
	if err == nil {
		_, err = part.Write(data)
	}
	if err = errors.Join(err, form.Close()); err != nil {
		t.Fatal(err)
	}
	return s.do(t, http.MethodPost, "/analisis", &body, append(headers, "Content-Type", form.FormDataContentType())...)
}

// do makes a request with pairs of header names and values.
func (s site) do(t *testing.T, method, path string, body io.Reader, headers ...string) *http.Response {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, s.URL+path, body)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(headers); i += 2 {
		if headers[i] == "Host" {
			r.Host = headers[i+1]
		}
		r.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

// get returns the status and the text of a page.
func (s site) get(t *testing.T, path string) (int, string) {
	t.Helper()
	res := s.do(t, http.MethodGet, path, nil)
	text, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(text)
}

// project is a small zip with a folder of the given name.
func project(t *testing.T, name string) []byte {
	return zipOf(t, entry{name: name + "/a.php", text: "<?php"})
}

// start uploads a project that must be taken and returns its address.
func (s site) start(t *testing.T, name string) string {
	t.Helper()
	res := s.send(t, "zipfile", "x.zip", project(t, name))
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("upload of %s: status %d", name, res.StatusCode)
	}
	return res.Header.Get("Location")
}

// waitFor waits until the page of an analysis says something.
func (s site) waitFor(t *testing.T, path, text string) string {
	t.Helper()
	for range 500 {
		if _, body := s.get(t, path); strings.Contains(body, text) {
			return body
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, body := s.get(t, path)
	t.Fatalf("%s never says %q:\n%s", path, text, body)
	return ""
}

// uploads counts the projects that are on disk.
func (s site) uploads(t *testing.T) int {
	t.Helper()
	list, err := os.ReadDir(filepath.Join(s.dir, uploadsDir))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return len(list)
}

// TestThreeInARow checks the whole way, three times with the same server.
func TestThreeInARow(t *testing.T) {
	t.Parallel()
	s := newSite(t, good)
	for _, name := range []string{"uno", "dos", "tres"} {
		at := s.start(t, name)
		body := s.waitFor(t, at, "Ver el informe")
		for _, want := range []string{"<h1>" + name + "</h1>", "4 defensas", "24.431 ataques", "width: 75%", "01-clean.patch", "1 tiene un arreglo"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: the page does not say %q", name, want)
			}
		}
		if strings.Contains(body, "http-equiv") || strings.Contains(body, "notes.txt") {
			t.Errorf("%s: the page refreshes or lists another file", name)
		}
	}
	if n := s.uploads(t); n != 0 {
		t.Errorf("%d projects left on disk", n)
	}
	if _, body := s.get(t, "/"); strings.Index(body, ">tres<") > strings.Index(body, ">uno<") || !strings.Contains(body, ">dos<") {
		t.Errorf("the list is not newest first:\n%s", body)
	}
}

// TestFiles checks which files are served, how, and that no other is.
func TestFiles(t *testing.T) {
	t.Parallel()
	s := newSite(t, good)
	at := s.start(t, "shop")
	s.waitFor(t, at, "Ver el informe")
	for path, kind := range map[string]string{
		"/informe": "text/html; charset=utf-8", "/informe.md": "text/plain; charset=utf-8", "/parches/01-clean.patch": "text/plain; charset=utf-8",
	} {
		res := s.do(t, http.MethodGet, at+path, nil)
		if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != kind {
			t.Errorf("%s: %d %s", path, res.StatusCode, res.Header.Get("Content-Type"))
		}
		if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s: policy %q", path, csp)
		}
	}
	for _, path := range []string{
		at + "/crisol.log", at + "/resumen.json", at + "/parches/notes.txt", at + "/parches/02-none.patch", at + "/parches/",
		at + "/parches/..%2Fcrisol.log", at + "/parches/01-..%2F..%2Fx.patch", "/analisis/", "/analisis/0", "/analisis/..%2F..%2Fetc", "/other",
	} {
		if status, body := s.get(t, path); status != http.StatusNotFound || strings.Contains(body, "secret") {
			t.Errorf("%s: %d %q", path, status, body)
		}
	}
}

// TestFailures checks that an error and a panic end one analysis and not the
// server, that the visitor does not see the detail, and that nothing is left.
func TestFailures(t *testing.T) {
	t.Parallel()
	s := newSite(t, func(ctx context.Context, dir, outDir, name string) error {
		switch name {
		case "error":
			return errors.New("secret detail")
		case "panic":
			panic("secret detail")
		}
		return good(ctx, dir, outDir, name)
	})
	for _, name := range []string{"error", "panic"} {
		at := s.start(t, name)
		if body := s.waitFor(t, at, "no pudo terminar"); strings.Contains(body, "secret") {
			t.Errorf("%s: the page shows the detail", name)
		}
		if status, _ := s.get(t, at+"/informe"); status != http.StatusNotFound {
			t.Errorf("%s: the report answers %d", name, status)
		}
	}
	s.waitFor(t, s.start(t, "fine"), "Ver el informe")
	if n := s.uploads(t); n != 0 {
		t.Errorf("%d projects left on disk", n)
	}
}

// TestQueue checks the page while it waits, the full queue, and that there is
// room again afterwards.
func TestQueue(t *testing.T) {
	t.Parallel()
	free := make(chan struct{})
	s := newSite(t, func(ctx context.Context, dir, outDir, name string) error {
		<-free
		return good(ctx, dir, outDir, name)
	})
	first := s.start(t, "first")
	if body := s.waitFor(t, first, "en curso"); !strings.Contains(body, "http-equiv") {
		t.Error("the page does not refresh while it runs")
	}
	if status, _ := s.get(t, first+"/informe"); status != http.StatusNotFound {
		t.Errorf("the report answers %d before it is ready", status)
	}
	var last string
	for i := range maxWaiting {
		last = s.start(t, fmt.Sprint("p", i))
	}
	if body := s.waitFor(t, last, "en espera"); !strings.Contains(body, "http-equiv") {
		t.Error("the page does not refresh while it waits")
	}
	if res := s.send(t, "zipfile", "x.zip", project(t, "more")); res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("full queue: status %d", res.StatusCode)
	}
	if n := s.uploads(t); n != maxWaiting+1 {
		t.Errorf("%d projects on disk, want %d", n, maxWaiting+1)
	}
	close(free)
	s.waitFor(t, last, "Ver el informe")
	s.waitFor(t, s.start(t, "more"), "Ver el informe")
}

// TestClose checks that closing cancels what runs, drops what waits and
// deletes the projects.
func TestClose(t *testing.T) {
	t.Parallel()
	s := newSite(t, func(ctx context.Context, _, _, _ string) error {
		<-ctx.Done()
		return ctx.Err()
	})
	s.waitFor(t, s.start(t, "runs"), "en curso")
	s.start(t, "waits")
	s.stop()
	if err := s.page.Wait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := s.uploads(t); n != 0 {
		t.Errorf("%d projects left on disk", n)
	}
}

// TestOtherSites checks who may send a zip and under which name the page answers.
func TestOtherSites(t *testing.T) {
	t.Parallel()
	s := newSite(t, good)
	data := project(t, "shop")
	for _, c := range []struct {
		status  int
		headers []string
	}{
		{http.StatusSeeOther, nil},
		{http.StatusSeeOther, []string{"Origin", s.URL, "Sec-Fetch-Site", "same-origin"}},
		{http.StatusForbidden, []string{"Origin", "http://evil.example"}},
		{http.StatusForbidden, []string{"Origin", s.URL + ".evil.example"}},
		{http.StatusForbidden, []string{"Origin", "null"}},
		{http.StatusForbidden, []string{"Sec-Fetch-Site", "cross-site"}},
		{http.StatusForbidden, []string{"Host", "evil.example"}},
	} {
		if res := s.send(t, "zipfile", "x.zip", data, c.headers...); res.StatusCode != c.status {
			t.Errorf("%v: status %d, want %d", c.headers, res.StatusCode, c.status)
		}
	}
	if res := s.do(t, http.MethodGet, "/", nil, "Host", "evil.example"); res.StatusCode != http.StatusForbidden {
		t.Errorf("reading under another name: status %d", res.StatusCode)
	}
	if res := s.do(t, http.MethodGet, "/", nil, "Sec-Fetch-Site", "cross-site"); res.StatusCode != http.StatusOK {
		t.Errorf("a link from another site: status %d", res.StatusCode)
	}
}

// TestRefusedUploads checks what the visitor reads for each bad upload, and
// that nothing of it stays.
func TestRefusedUploads(t *testing.T) {
	t.Parallel()
	s := newSite(t, good)
	for _, c := range []struct {
		name, field string
		data        []byte
		status      int
		text        string
	}{
		{"other field", "other", project(t, "a"), http.StatusBadRequest, "No llegó"},
		{"no zip", "zipfile", []byte("hello"), http.StatusBadRequest, "no es un .zip"},
		{"unsafe", "zipfile", zipOf(t, entry{name: "../a.php"}), http.StatusBadRequest, "rechazó completo"},
		{"no PHP", "zipfile", zipOf(t, entry{name: "a.txt"}), http.StatusBadRequest, "no tiene archivos PHP"},
	} {
		res := s.send(t, c.field, "x.zip", c.data)
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != c.status || !strings.Contains(string(body), c.text) {
			t.Errorf("%s: status %d\n%s", c.name, res.StatusCode, body)
		}
	}
	// Straight to the page: over the network the client may see the connection
	// close before it ends sending.
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, _ := form.CreateFormFile("zipfile", "x.zip")
	_, _ = part.Write(make([]byte, maxUpload+1))
	_ = form.Close()
	r := httptest.NewRequest(http.MethodPost, s.URL+"/analisis", &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	s.page.ServeHTTP(w, r)
	if w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "pasa de 50 MB") {
		t.Errorf("large: status %d\n%s", w.Code, w.Body)
	}
	if n := s.uploads(t); n != 0 {
		t.Errorf("%d projects left on disk", n)
	}
	if left, _ := filepath.Glob(filepath.Join(s.dir, "results", "*")); len(left) != 0 {
		t.Errorf("reports left on disk: %v", left)
	}
}

// TestOldAnalysesAreForgotten checks that only the last ones are kept.
func TestOldAnalysesAreForgotten(t *testing.T) {
	t.Parallel()
	s := newSite(t, good)
	first := s.start(t, "first")
	s.waitFor(t, first, "Ver el informe")
	for i := range maxFinished {
		s.waitFor(t, s.start(t, fmt.Sprint("p", i)), "Ver el informe")
	}
	if status, _ := s.get(t, first); status != http.StatusNotFound {
		t.Errorf("the oldest one answers %d", status)
	}
	if left, _ := filepath.Glob(filepath.Join(s.dir, "results", "*")); len(left) != maxFinished {
		t.Errorf("%d reports on disk, want %d", len(left), maxFinished)
	}
}

// TestNames checks the name of a project and that the page escapes it.
func TestNames(t *testing.T) {
	t.Parallel()
	for given, want := range map[string]string{
		"tienda-1.2": "tienda-1.2", "año nuevo": "año nuevo", `a<b>"c'`: "abc", "...": "proyecto", "": "proyecto",
		strings.Repeat("ñ", 80): strings.Repeat("ñ", 60),
	} {
		if got := projectName(given); got != want {
			t.Errorf("projectName(%q) = %q, want %q", given, got, want)
		}
	}
	s := newSite(t, good)
	res := s.send(t, "zipfile", "mi tienda.zip", zipOf(t, entry{name: "a.php"}))
	body := s.waitFor(t, res.Header.Get("Location"), "Ver el informe")
	if !strings.Contains(body, "<h1>mi tienda</h1>") || regexp.MustCompile(`\{\{|<no value>`).MatchString(body) {
		t.Errorf("page:\n%s", body)
	}
}
