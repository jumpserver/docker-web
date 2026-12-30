// Serve private files only after Core has authorized an internal redirect.
package main

import (
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
)

type site struct {
	media        *dirRoot
	core, jdmc   http.Handler
	sessionCheck http.Handler
}

type dirRoot struct {
	path string
	mu   sync.Mutex
	root *os.Root
}

func directory(name string) *dirRoot { return &dirRoot{path: name} }
func (d *dirRoot) get() (*os.Root, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.root == nil {
		root, err := os.OpenRoot(d.path)
		if err != nil {
			return nil, err
		}
		d.root = root
	}
	return d.root, nil
}
func safeName(name string) bool {
	return fs.ValidPath(name) && name != "." && !strings.ContainsAny(name, "\\\x00\r\n")
}
func openFile(dir *dirRoot, p string) (*os.File, fs.FileInfo, error) {
	if dir == nil || !safeName(p) {
		return nil, nil, fs.ErrNotExist
	}
	root, err := dir.get()
	if err != nil {
		return nil, nil, err
	}
	f, err := root.Open(p)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, nil, fs.ErrNotExist
	}
	return f, st, nil
}
func servePrivateFile(w http.ResponseWriter, r *http.Request, dir *dirRoot, name string) bool {
	file, st, err := openFile(dir, name)
	if err != nil {
		return false
	}
	defer file.Close()
	if kind := mime.TypeByExtension(path.Ext(name)); kind != "" && w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", kind)
	}
	w.Header().Set("ETag", fmt.Sprintf("\"%x-%x-\"", st.ModTime().Unix(), st.Size()))
	http.ServeContent(w, r, path.Base(name), st.ModTime(), file)
	return true
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if p == "/healthz" && r.Method == http.MethodGet {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if s.sessionCheck != nil && p == "/v1/session" {
		s.sessionCheck.ServeHTTP(w, r)
		return
	}
	if s.jdmc != nil && component(p, "jdmc") {
		s.jdmc.ServeHTTP(w, r)
		return
	}
	if s.core != nil && (component(p, "media") || component(p, "api/v1/terminal/sessions") || component(p, "api/v1/tickets")) {
		s.core.ServeHTTP(w, r)
		return
	}
	http.NotFound(w, r)
}

func component(p, name string) bool { return p == "/"+name || strings.HasPrefix(p, "/"+name+"/") }
