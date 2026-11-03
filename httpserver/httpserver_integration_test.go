//go:build integration

package httpserver

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AndreiD108/d108-go/internal/itest"
	"github.com/AndreiD108/d108-go/logging"
)

func TestMain(m *testing.M) { os.Exit(itest.Main(m)) }

func TestServeOnTCP(t *testing.T) {
	itest.Test(t)
	serveOnce(t,
		func() (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") },
		func(addr string) (*http.Client, string) { return http.DefaultClient, "http://" + addr })
}

func TestListenAndServeStopsOnContextCancel(t *testing.T) {
	itest.Test(t)
	log, _ := newLog(t)
	srv := New(log, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if logging.FromContext(r.Context()) != log {
			t.Error("request context lacks the logger")
		}
		w.WriteHeader(http.StatusOK)
	}), Addr("127.0.0.1:0"))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv.Addr = ln.Addr().String()
	_ = ln.Close()

	ctx, cancel := context.WithCancel(logging.NewContext(context.Background(), log))
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe(ctx) }()

	var resp *http.Response
	for range 50 {
		resp, err = http.Get("http://" + srv.Addr + "/")
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("ListenAndServe: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListenAndServe did not return after cancel")
	}
}

// TestListenAndServeWaitsForRunningRequests holds a request open across the cancel and checks
// ListenAndServe returns only after the handler finished.
func TestListenAndServeWaitsForRunningRequests(t *testing.T) {
	itest.Test(t)
	log, _ := newLog(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var finished atomic.Bool
	srv := New(log, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		finished.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv.Addr = ln.Addr().String()
	_ = ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe(ctx) }()
	go func() {
		for range 50 {
			resp, err := http.Get("http://" + srv.Addr + "/")
			if err == nil {
				_ = resp.Body.Close()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	<-entered

	cancel()
	select {
	case err := <-done:
		t.Fatalf("ListenAndServe returned %v while a request was running", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-done:
		if err != nil || !finished.Load() {
			t.Errorf("err %v, finished %v", err, finished.Load())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListenAndServe did not return after the request finished")
	}
}
