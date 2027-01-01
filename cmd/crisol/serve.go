/*
 * @file serve.go
 * @brief Web server command for uploading and analyzing PHP projects.
 * @author Santiago Caicedo
 */

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/santyxswc/crisol/internal/server"
)

// runServe serves the web page until it is interrupted and returns the exit status.
func runServe(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	addr := fs.String("addr", "127.0.0.1:8080", "address to listen on")
	workDir := fs.String("work", ".crisol-web", "working directory for uploads and analyses")
	sinkPHP := fs.String("sink-php", "sink-php", "path to sink-php analyzer binary")
	image := fs.String("image", "php:8.2-cli", "PHP container image for bench runs")
	max := fs.Int("max", 60, "maximum candidates to test (0 = all)")
	repair := fs.Bool("repair", true, "attempt to repair broken defences (default true)")
	noModel := fs.Bool("no-model", false, "disable language model (use default HTML escaper call)")
	all := fs.Bool("all", true, "also test functions that look like defences although no alarm names them")
	rounds := fs.Int("rounds", 2, "repair rounds")
	jobs := fs.Int("jobs", 4, "functions tested at the same time; each one uses a container of 512 MB")
	fragmentsInBody := fs.Bool("fragments-in-body", false, "supone que los archivos que no empiezan la página se incluyen en el texto de la página, y que ahí se llama a las funciones que escriben")
	cacheDir := fs.String("cache", "", "directorio donde se guardan las respuestas del modelo (vacío: sin caché)")
	offline := fs.Bool("offline", false, "no llamar al modelo: usar solo las respuestas guardadas (requiere -cache)")

	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			fs.SetOutput(os.Stdout)
			fs.Usage()
			return 0
		}
		fmt.Fprintf(os.Stderr, "flag error: %v\n", err)
		return 2
	}

	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "invalid address: %v\n", err)
		return 2
	}
	var hosts func(string) bool
	if isOwnName(host) {
		hosts = func(given string) bool {
			if name, _, err := net.SplitHostPort(given); err == nil {
				given = name
			}
			return isOwnName(given)
		}
	} else {
		fmt.Fprintln(os.Stderr, "Advertencia: la página queda abierta a la red y no pide contraseña. Cualquiera que llegue a ella puede subir código y gastar el modelo.")
	}

	work, err := filepath.Abs(*workDir)
	if err == nil {
		err = os.MkdirAll(work, 0o700)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "creating work dir: %v\n", err)
		return 2
	}

	// Open model once at start (unless -no-model)
	var model openedModel
	if !*noModel {
		model, err = openModel(*cacheDir, *offline)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			fmt.Fprintln(os.Stderr, "Use -no-model to run without a model")
			return 2
		}
	}

	// Create the Analyze function that the server will use
	analyze := func(ctx context.Context, dir, outDir, name string) error {
		logFile, err := os.Create(filepath.Join(outDir, "crisol.log"))
		if err != nil {
			return fmt.Errorf("creating log file: %w", err)
		}
		defer logFile.Close()

		cfg := analysis{
			projectDir:      dir,
			name:            name,
			outDir:          outDir,
			sinkPHP:         *sinkPHP,
			image:           *image,
			max:             *max,
			repair:          *repair,
			all:             *all,
			rounds:          *rounds,
			jobs:            *jobs,
			fragmentsInBody: *fragmentsInBody,
			log:             logFile,
			model:           model,
		}
		_, err = cfg.run(ctx)
		return err
	}

	// The port is taken before saying that the page is ready.
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "no se pudo abrir %s: %v\n", *addr, err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	page := server.New(ctx, work, hosts, analyze)
	web := &http.Server{
		Handler:           page,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       5 * time.Minute, // a slow upload
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       time.Minute,
	}
	ended := make(chan error, 1)
	go func() { ended <- web.Serve(listener) }()
	fmt.Printf("Abre http://%s en el navegador. Ctrl+C para terminar.\n", listener.Addr())

	select {
	case err := <-ended:
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		return 2
	case <-ctx.Done():
	}
	stop() // a second Ctrl+C ends at once
	fmt.Println("Cerrando: se cancela el análisis en curso.")
	last, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := errors.Join(web.Shutdown(last), page.Wait(last)); err != nil {
		fmt.Fprintf(os.Stderr, "closing: %v\n", err)
		return 2
	}
	return 0
}

// isOwnName reports whether a name or address is the one of this computer.
func isOwnName(host string) bool {
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return strings.EqualFold(host, "localhost") || ip != nil && ip.IsLoopback()
}
