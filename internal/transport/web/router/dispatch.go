package router

import (
	"context"
	"net/http"
	"strings"

	"github.com/jbeshir/bardic-torch/internal/transport/web/httpjson"
)

// router serves a route table on a net/http.ServeMux, with the API's JSON error body in place of the ServeMux's
// plain-text 404 and 405.
type router struct {
	mux *http.ServeMux
}

// newRouter registers every route on a new ServeMux, wrapping authenticated routes in authenticate.
func newRouter(routes []route, authenticate func(http.Handler) http.Handler) *router {
	mux := http.NewServeMux()
	for _, rt := range routes {
		handler := rt.handler
		if rt.authenticated {
			handler = authenticate(handler)
		}
		mux.Handle(rt.method+" "+rt.path, handler)
	}

	return &router{mux: mux}
}

func (rt *router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if _, ok := rt.lookup(r); !ok {
		w = &unroutedWriter{ResponseWriter: w, ctx: r.Context()}
	}
	rt.mux.ServeHTTP(w, r)
}

// lookup returns the path template of the route r matches, or false if no route matches it.
func (rt *router) lookup(r *http.Request) (string, bool) {
	_, pattern := rt.mux.Handler(r)
	_, template, ok := strings.Cut(pattern, " ")
	return template, ok
}

// unroutedWriter replaces the ServeMux's plain-text 404 and 405 bodies with JSON errors. Its redirects to
// cleaned paths pass through.
type unroutedWriter struct {
	http.ResponseWriter
	ctx      context.Context //nolint:containedctx // lives only as long as the request it answers
	replaced bool
}

func (u *unroutedWriter) WriteHeader(status int) {
	switch status {
	case http.StatusNotFound:
		u.replaced = true
		httpjson.WriteError(u.ctx, u.ResponseWriter, status, httpjson.CodeNotFound, "no route matches the path")
	case http.StatusMethodNotAllowed:
		u.replaced = true
		httpjson.WriteError(u.ctx, u.ResponseWriter, status, httpjson.CodeMethodNotAllowed,
			"method not allowed for this path")
	default:
		u.ResponseWriter.WriteHeader(status)
	}
}

func (u *unroutedWriter) Write(b []byte) (int, error) {
	if u.replaced {
		return len(b), nil
	}
	return u.ResponseWriter.Write(b)
}
