// Package dashboard serves the factory dashboard: a local, server-rendered
// page with htmx. Its actions call the same operations as the CLI.
package dashboard

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/marco-souza/nixos/stow/factory/internal/deps"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

const (
	csp             = "default-src 'self'; img-src 'self' data:"
	readHeaderLimit = 5 * time.Second
	shutdownLimit   = 5 * time.Second
)

// Server is the dashboard of one repo.
type Server struct {
	repo    string
	project string
	deps    deps.Deps
	port    int
	tmpl    *template.Template
	// starts are the `factory new` runs the page started, until their job is
	// on the board or the reader dismisses a failed one.
	mu     sync.Mutex
	starts []start
	nextID int
}

// New is a dashboard of repo that listens on port. d's Exec, Spawner, Git, GH
// and Now are what the actions use.
func New(repo string, port int, d deps.Deps) *Server {
	s := &Server{repo: repo, project: filepath.Base(repo), deps: d, port: port}
	s.tmpl = template.Must(template.New("").Funcs(funcs).ParseFS(templateFS, "templates/*.html"))
	return s
}

// Serve listens on localhost:port (0 picks a free port), prints the address
// through d.Log and serves until ctx ends, then shuts down gracefully.
func Serve(ctx context.Context, repo string, port int, d deps.Deps) error {
	lc := net.ListenConfig{}
	ln, err := lc.Listen(ctx, "tcp", net.JoinHostPort("localhost", strconv.Itoa(port)))
	if err != nil {
		return err
	}
	var ok bool
	if port, ok = portOf(ln.Addr()); !ok {
		_ = ln.Close()
		return fmt.Errorf("unexpected listener address %s", ln.Addr())
	}
	s := New(repo, port, d)
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: readHeaderLimit}
	d.Log(fmt.Sprintf("http://localhost:%d", port))

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownLimit)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func portOf(a net.Addr) (int, bool) {
	t, ok := a.(*net.TCPAddr)
	if !ok {
		return 0, false
	}
	return t.Port, true
}

// Handler is the mux behind the guards.
func (s *Server) Handler() http.Handler {
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err) // the embedded folder exists: a build error
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.page)
	mux.HandleFunc("GET /board", s.boardHandler)
	mux.HandleFunc("GET /jobs/{id}", s.drawer)
	mux.HandleFunc("GET /jobs/{id}/doc", s.doc)
	mux.HandleFunc("GET /jobs/{id}/log", s.log)
	mux.HandleFunc("GET /jobs/{id}/file", s.file)
	mux.HandleFunc("POST /jobs/{id}/{action}", s.act)
	mux.HandleFunc("POST /jobs", s.newJob)
	mux.HandleFunc("POST /starts/{n}/dismiss", s.dismissStart)
	mux.HandleFunc("GET /static/{file}", func(w http.ResponseWriter, r *http.Request) {
		// Not http.FileServer: its errors drop the headers the guard set.
		data, err := fs.ReadFile(static, r.PathValue("file"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(r.PathValue("file"))))
		_, _ = w.Write(data) //nolint:gosec // the embedded files
	})
	return s.guard(mux)
}

// guard refuses requests that did not come from a page on this server and
// sets the headers every response carries.
func (s *Server) guard(next http.Handler) http.Handler {
	hosts := map[string]bool{
		"localhost:" + strconv.Itoa(s.port): true,
		"127.0.0.1:" + strconv.Itoa(s.port): true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		// Against DNS rebinding: a page on another name that resolves here.
		if !hosts[r.Host] {
			http.Error(w, "foreign host", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost {
			if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
				http.Error(w, "foreign origin", http.StatusForbidden)
				return
			}
			// No cross-site form can send this header.
			if r.Header.Get("X-Factory") != "1" {
				http.Error(w, "missing X-Factory header", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
