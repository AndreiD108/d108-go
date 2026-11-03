package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/logging"
	"github.com/AndreiD108/d108-go/socket"
)

func newLog(t *testing.T) (*slog.Logger, *bytes.Buffer) {
	t.Helper()
	t.Setenv("LOG_LEVEL", "")
	var buf bytes.Buffer
	return logging.New(identity.New("srvtest"), logging.Writer(&buf)), &buf
}

func lines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, raw := range bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n")) {
		if len(raw) == 0 {
			continue
		}
		var m map[string]any
		require.NoError(t, json.Unmarshal(raw, &m), "decode %s", raw)
		out = append(out, m)
	}
	return out
}

func get(t *testing.T, h http.Handler, method, path string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthzOutsideTheMiddleware(t *testing.T) {
	log, buf := newLog(t)
	srv := New(log, http.NotFoundHandler())
	rec := get(t, srv.Handler, http.MethodGet, "/healthz", nil)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "ok\n", rec.Body.String())
	assert.Empty(t, lines(t, buf), "/healthz wrote lines")
	assert.Equal(t, http.StatusNotFound, get(t, srv.Handler, http.MethodPost, "/healthz", nil).Code, "POST /healthz, want the app's 404")
}

func TestPanicIs500WithErrorLine(t *testing.T) {
	log, buf := newLog(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /boom", func(http.ResponseWriter, *http.Request) { panic("kaboom") })
	srv := New(log, mux)
	rec := get(t, srv.Handler, http.MethodGet, "/boom", nil)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	all := lines(t, buf)
	require.Len(t, all, 1)
	l := all[0]
	for k, v := range map[string]string{
		"event_name":        "request.handled",
		"severity_text":     "ERROR",
		"outcome":           "error",
		"http.route":        "/boom",
		"exception.type":    "work.PanicError",
		"exception.message": "panic: kaboom",
	} {
		assert.Equal(t, v, l[k], k)
	}
	assert.Contains(t, l, "exception.stacktrace")
}

func TestPlainHandlerHasNoRoute(t *testing.T) {
	log, buf := newLog(t)
	srv := New(log, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	get(t, srv.Handler, http.MethodGet, "/anything", nil)
	all := lines(t, buf)
	require.NotEmpty(t, all)
	assert.NotContains(t, all[0], "http.route", "a handler without patterns")
}

func TestCORS(t *testing.T) {
	log, _ := newLog(t)
	app := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	srv := New(log, app, CORS("https://app.example"))

	rec := get(t, srv.Handler, http.MethodGet, "/x", http.Header{"Origin": {"https://app.example"}})
	assert.Equal(t, "https://app.example", rec.Header().Get("Access-Control-Allow-Origin"))
	assert.Equal(t, "Origin", rec.Header().Get("Vary"))
	rec = get(t, srv.Handler, http.MethodGet, "/x", http.Header{"Origin": {"https://evil.example"}})
	assert.Empty(t, rec.Header().Get("Access-Control-Allow-Origin"), "other origin allowed")
	rec = get(t, srv.Handler, http.MethodOptions, "/x", http.Header{
		"Origin":                         {"https://app.example"},
		"Access-Control-Request-Method":  {"POST"},
		"Access-Control-Request-Headers": {"Content-Type, Caller-Id"},
	})
	assert.Equal(t, http.StatusNoContent, rec.Code, "preflight")
	assert.Equal(t, "Content-Type, Caller-Id", rec.Header().Get("Access-Control-Allow-Headers"), "preflight")
	assert.Contains(t, rec.Header().Get("Access-Control-Allow-Methods"), "POST", "preflight")
	star := New(log, app, CORS("*"))
	rec = get(t, star.Handler, http.MethodGet, "/x", http.Header{"Origin": {"https://any.example"}})
	assert.Equal(t, "https://any.example", rec.Header().Get("Access-Control-Allow-Origin"), "star")
}

func TestPprofOnlyWhenAsked(t *testing.T) {
	log, buf := newLog(t)
	off := New(log, http.NotFoundHandler())
	assert.Equal(t, http.StatusNotFound, get(t, off.Handler, http.MethodGet, "/debug/pprof/", nil).Code, "pprof served without the option")
	on := New(log, http.NotFoundHandler(), Pprof())
	assert.Equal(t, http.StatusOK, get(t, on.Handler, http.MethodGet, "/debug/pprof/", nil).Code, "pprof index")
	assert.Len(t, lines(t, buf), 1, "the 404 through the app")
}

// serveOnce serves a server on the listener: the request context carries ctx's logger and
// cancel returns nil.
func serveOnce(t *testing.T, listen func() (net.Listener, error), client func(addr string) (*http.Client, string)) {
	t.Helper()
	log, _ := newLog(t)
	srv := New(log, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Same(t, log, logging.FromContext(r.Context()), "request context lacks the logger")
		w.WriteHeader(http.StatusNoContent)
	}))
	ln, err := listen()
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(logging.NewContext(context.Background(), log))
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	c, url := client(ln.Addr().String())
	resp, err := c.Get(url + "/v1/things")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	c.CloseIdleConnections()

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err, "Serve")
	case <-time.After(5 * time.Second):
		require.FailNow(t, "Serve did not return after cancel")
	}
}

// TestServeOnUnix serves on a socket.Listen listener; the socket file is gone after.
func TestServeOnUnix(t *testing.T) {
	base, err := os.MkdirTemp("", "srv")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	path := socket.Path(filepath.Join(base, "app"), "app")
	serveOnce(t,
		func() (net.Listener, error) { return socket.Listen(context.Background(), path) },
		func(string) (*http.Client, string) {
			return &http.Client{Transport: &http.Transport{DialContext: socket.Dialer(path, "start")}}, "http://app"
		})
	_, err = os.Lstat(path)
	assert.ErrorIs(t, err, fs.ErrNotExist, "socket file after Serve")
}

func TestShutdownBeforeServeIsNil(t *testing.T) {
	log, _ := newLog(t)
	srv := New(log, http.NotFoundHandler())
	require.NoError(t, srv.Shutdown(context.Background()))
	assert.NoError(t, srv.ListenAndServe(context.Background()), "ListenAndServe after Shutdown")
}
