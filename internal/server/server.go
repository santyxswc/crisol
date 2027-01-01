/*
 * @file server.go
 * @brief Web page to upload a PHP project as a zip, test its defences and read the report.
 * @author Santiago Caicedo
 */

// Package server is the web page of Crisol. It has no accounts: whoever can
// reach it can use it, so it is meant for the own computer.
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/santyxswc/crisol/internal/pipeline"
)

// Analyze tests the project in dir and writes informe.html, informe.md,
// resumen.json and the patches in outDir.
type Analyze func(ctx context.Context, dir, outDir, name string) error

// Limits of the page.
const (
	maxUpload   = 50 << 20 // bytes of a zip
	maxWaiting  = 10       // analyses in the queue
	maxUploads  = 3        // zips received at the same time
	maxFinished = 50       // analyses that are kept after they end
)

// uploadsDir is the folder, inside the working one, of the projects that are
// being analysed.
const uploadsDir = ".crisol-uploads"

// state is where an analysis is, in the words of the page.
type state string

const (
	waiting state = "en espera"
	running state = "en curso"
	done    state = "listo"
	failed  state = "falló"
)

// analysis is one uploaded project. Its fields are read and written with the
// lock of the server.
type analysis struct {
	ID      string
	Name    string
	State   state
	Reason  string // why it failed, for the visitor
	Created time.Time
	Started time.Time
	Ended   time.Time

	outDir string // the report, kept
	tmpDir string // the zip and its files, deleted at the end
	root   string // the project inside tmpDir
}

// Server is the web page. It runs one analysis at a time.
type Server struct {
	workDir string
	analyze Analyze
	hosts   func(host string) bool
	queue   chan *analysis
	uploads chan struct{}
	mux     *http.ServeMux
	ended   chan struct{} // closed when the worker ends

	mu       sync.Mutex
	analyses map[string]*analysis
}

// New returns the page and starts its worker, which ends with ctx. hosts says
// whether the page answers to the given Host header; nil takes any. A page
// that listens only on the own computer must take only its own names, or a
// site could reach it by pointing a name of its own to 127.0.0.1.
func New(ctx context.Context, workDir string, hosts func(string) bool, analyze Analyze) *Server {
	// What a server that did not end well left behind.
	if err := os.RemoveAll(filepath.Join(workDir, uploadsDir)); err != nil {
		log.Printf("deleting old uploads: %v", err)
	}
	s := &Server{
		workDir:  workDir,
		analyze:  analyze,
		hosts:    hosts,
		queue:    make(chan *analysis, maxWaiting),
		uploads:  make(chan struct{}, maxUploads),
		mux:      http.NewServeMux(),
		ended:    make(chan struct{}),
		analyses: make(map[string]*analysis),
	}
	s.mux.HandleFunc("GET /{$}", s.index)
	s.mux.HandleFunc("POST /analisis", s.upload)
	s.mux.HandleFunc("GET /analisis/{id}", s.show)
	s.mux.HandleFunc("GET /analisis/{id}/informe", s.file("informe.html", "text/html; charset=utf-8"))
	s.mux.HandleFunc("GET /analisis/{id}/informe.md", s.file("informe.md", "text/plain; charset=utf-8"))
	s.mux.HandleFunc("GET /analisis/{id}/parches/{file}", s.patch)
	go s.work(ctx)
	return s
}

// ServeHTTP sets the headers that every answer has, refuses what comes from
// another site, and serves the page.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
	if s.hosts != nil && !s.hosts(r.Host) {
		http.Error(w, "Esta página no responde a ese nombre de servidor.", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameSite(r) {
		http.Error(w, "El envío viene de otro sitio y no se acepta.", http.StatusForbidden)
		return
	}
	s.mux.ServeHTTP(w, r)
}

// sameSite reports whether the headers that browsers send say that the form
// is the one of this page. Programs such as curl send none of them.
func sameSite(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host == r.Host
}

// work runs the analyses of the queue, one after another, until ctx ends.
func (s *Server) work(ctx context.Context) {
	defer close(s.ended)
	defer s.emptyQueue()
	for {
		select {
		case <-ctx.Done():
			return
		case a := <-s.queue:
			s.update(func() { a.State, a.Started = running, time.Now() })
			err := s.run(ctx, a)
			if err := os.RemoveAll(a.tmpDir); err != nil {
				log.Printf("%s: deleting the project: %v", a.ID, err)
			}
			if err != nil {
				log.Printf("%s: %v", a.ID, err)
			}
			s.update(func() {
				a.State, a.Ended = done, time.Now()
				if err != nil {
					a.State = failed
					a.Reason = "El análisis no pudo terminar. El detalle está en el registro del servidor."
				}
				if ctx.Err() != nil {
					a.Reason = "El servidor se apagó antes de terminar."
				}
				s.forgetOldest()
			})
		}
	}
}

// emptyQueue deletes the projects that were waiting when the server closed.
func (s *Server) emptyQueue() {
	for {
		select {
		case a := <-s.queue:
			discard(a)
		default:
			return
		}
	}
}

// Wait waits for the worker to end and to delete the projects, after the
// context of New ends. It gives up with ctx.
func (s *Server) Wait(ctx context.Context) error {
	select {
	case <-s.ended:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// run analyses one project. A panic of the analysis is an error like any other.
func (s *Server) run(ctx context.Context, a *analysis) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return s.analyze(ctx, a.root, a.outDir, a.Name)
}

// update changes analyses with the lock held.
func (s *Server) update(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

// forgetOldest deletes the finished analyses over the limit, with their
// reports. The lock must be held.
func (s *Server) forgetOldest() {
	var ended []*analysis
	for _, a := range s.analyses {
		if !a.Ended.IsZero() {
			ended = append(ended, a)
		}
	}
	slices.SortFunc(ended, func(a, b *analysis) int { return b.Ended.Compare(a.Ended) })
	for _, a := range ended[min(maxFinished, len(ended)):] {
		delete(s.analyses, a.ID)
		if err := os.RemoveAll(a.outDir); err != nil {
			log.Printf("%s: deleting the report: %v", a.ID, err)
		}
	}
}

// find returns a copy of the analysis that the address names.
func (s *Server) find(r *http.Request) (analysis, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.analyses[r.PathValue("id")]
	if !ok {
		return analysis{}, false
	}
	return *a, true
}

// index shows the form and the analyses, newest first.
func (s *Server) index(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	list := make([]analysis, 0, len(s.analyses))
	for _, a := range s.analyses {
		list = append(list, *a)
	}
	s.mu.Unlock()
	slices.SortFunc(list, func(a, b analysis) int { return b.Created.Compare(a.Created) })
	render(w, http.StatusOK, "index.html", map[string]any{"Analyses": list})
}

// show shows one analysis: that it is not ready yet, why it failed, or its
// figures and reports.
func (s *Server) show(w http.ResponseWriter, r *http.Request) {
	a, ok := s.find(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	data := map[string]any{
		"A":       a,
		"Refresh": a.State == waiting || a.State == running,
		"Seconds": int(time.Since(a.Started).Seconds()),
	}
	if a.State == done {
		var sum pipeline.Summary
		raw, err := os.ReadFile(filepath.Join(a.outDir, "resumen.json"))
		if err == nil {
			err = json.Unmarshal(raw, &sum)
		}
		if err != nil {
			log.Printf("%s: reading the summary: %v", a.ID, err)
		} else {
			data["Sum"] = sum
		}
		patches, err := filepath.Glob(filepath.Join(a.outDir, "parches", "*.patch"))
		if err != nil {
			log.Printf("%s: listing the patches: %v", a.ID, err)
		}
		for i := range patches {
			patches[i] = filepath.Base(patches[i])
		}
		data["Patches"] = slices.DeleteFunc(patches, func(p string) bool { return !patchName.MatchString(p) })
	}
	render(w, http.StatusOK, "analysis.html", data)
}

// file serves one file of the report of a finished analysis.
func (s *Server) file(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.send(w, r, name, contentType)
	}
}

// patchName is the form of the names of the patches.
var patchName = regexp.MustCompile(`^[0-9]{2,}-[A-Za-z0-9_.-]+\.patch$`)

// patch serves one patch of a finished analysis, to be saved.
func (s *Server) patch(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if !patchName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	s.send(w, r, filepath.Join("parches", name), "text/plain; charset=utf-8")
}

// send writes a file of the folder of a finished analysis.
func (s *Server) send(w http.ResponseWriter, r *http.Request, name, contentType string) {
	a, ok := s.find(r)
	if !ok || a.State != done {
		w.Header().Del("Content-Disposition")
		http.NotFound(w, r)
		return
	}
	body, err := os.ReadFile(filepath.Join(a.outDir, name))
	if err != nil {
		w.Header().Del("Content-Disposition")
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(body) // the visitor may have left
}

// errNoZip says that the form came without a file.
var errNoZip = errors.New("no zip in the form")

// upload receives a zip, extracts it and puts it in the queue.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	select {
	case s.uploads <- struct{}{}:
		defer func() { <-s.uploads }()
	default:
		refuse(w, errBusy)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	a, err := s.receive(r)
	if err != nil {
		refuse(w, err)
		return
	}
	// It is in the list before the worker can take it.
	s.update(func() {
		select {
		case s.queue <- a:
			s.analyses[a.ID] = a
		default:
			err = errBusy
		}
	})
	if err != nil {
		discard(a)
		refuse(w, err)
		return
	}
	http.Redirect(w, r, "/analisis/"+a.ID, http.StatusSeeOther)
}

// receive saves the zip of the form and extracts it. It leaves nothing on
// disk when it fails.
func (s *Server) receive(r *http.Request) (_ *analysis, err error) {
	form, err := r.MultipartReader()
	if err != nil {
		return nil, errNoZip
	}
	var file io.Reader
	var uploaded string
	for file == nil {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, errNoZip
		}
		if err != nil {
			return nil, err
		}
		if part.FormName() == "zipfile" && part.FileName() != "" {
			file, uploaded = part, part.FileName()
		}
	}
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	a := &analysis{ID: hex.EncodeToString(random), State: waiting, Created: time.Now()}
	a.tmpDir = filepath.Join(s.workDir, uploadsDir, a.ID)
	a.outDir = filepath.Join(s.workDir, "results", a.ID)
	defer func() {
		if err != nil {
			discard(a)
		}
	}()
	code := filepath.Join(a.tmpDir, "code")
	for _, dir := range []string{code, a.outDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	zipPath := filepath.Join(a.tmpDir, "upload.zip")
	dst, err := os.OpenFile(zipPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = io.Copy(dst, file)
	if err = errors.Join(err, dst.Close()); err != nil {
		return nil, err
	}
	top, err := extract(zipPath, code, defaultLimits)
	if err != nil {
		return nil, err
	}
	if err := os.Remove(zipPath); err != nil {
		return nil, err
	}
	a.root = filepath.Join(code, top)
	if top == "" {
		top = strings.TrimSuffix(uploaded, filepath.Ext(uploaded))
	}
	a.Name = projectName(top)
	return a, nil
}

// discard deletes the folders of an analysis that will not run.
func discard(a *analysis) {
	for _, dir := range []string{a.tmpDir, a.outDir} {
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("%s: deleting %s: %v", a.ID, dir, err)
		}
	}
}

// projectName is the name that the page and the report show for a project.
func projectName(given string) string {
	name := strings.TrimSpace(regexp.MustCompile(`[^\p{L}\p{N} ._-]+`).ReplaceAllString(given, ""))
	if letters := []rune(name); len(letters) > 60 {
		name = strings.TrimSpace(string(letters[:60]))
	}
	if strings.Trim(name, " ._-") == "" {
		return "proyecto"
	}
	return name
}

// errBusy says that no more analyses or uploads fit now.
var errBusy = errors.New("busy")

// refuse tells the visitor why the upload was not taken. What is not the
// fault of the zip goes to the log.
func refuse(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	status, text := http.StatusBadRequest, ""
	switch {
	case errors.Is(err, errBusy):
		status, text = http.StatusServiceUnavailable, "Hay demasiados análisis esperando. Inténtalo de nuevo en unos minutos."
	case errors.As(err, &tooLarge):
		status, text = http.StatusRequestEntityTooLarge, "El archivo pasa de 50 MB."
	case errors.Is(err, errNoZip):
		text = "No llegó ningún archivo .zip."
	case errors.Is(err, errNotZip):
		text = "El archivo no es un .zip que se pueda leer."
	case errors.Is(err, errUnsafe):
		text = "El .zip tiene rutas peligrosas, repetidas o enlaces, así que se rechazó completo."
	case errors.Is(err, errTooBig):
		text = "El .zip tiene demasiados archivos o pesa demasiado al extraerlo."
	case errors.Is(err, errNoPHP):
		text = "El .zip no tiene archivos PHP."
	default:
		log.Printf("upload: %v", err)
		status, text = http.StatusInternalServerError, "No se pudo recibir el archivo. El detalle está en el registro del servidor."
	}
	render(w, status, "error.html", map[string]any{"Text": text})
}
