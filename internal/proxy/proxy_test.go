package proxy

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// delayedTarget reserves a loopback address, releases it, and starts an HTTP
// server on it after `delay` — the pattern that makes the first request fail on
// applications that refuse connections while they warm up. It returns without
// waiting for the server, so callers really exercise the retry path.
func delayedTarget(t *testing.T, delay time.Duration) (addr string, lastBody func() string, stop func(), listenErr func() error) {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve address: %v", err)
	}
	addr = ln.Addr().String()
	ln.Close()

	var mu sync.Mutex
	var received []string
	var srv *http.Server
	var lErr error

	go func() {
		time.Sleep(delay)
		l, err := net.Listen("tcp", addr)
		if err != nil {
			mu.Lock()
			lErr = err
			mu.Unlock()
			return
		}
		s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			received = append(received, string(b))
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		})}
		mu.Lock()
		srv = s
		mu.Unlock()
		_ = s.Serve(l)
	}()

	return addr, func() string {
			mu.Lock()
			defer mu.Unlock()
			if len(received) == 0 {
				return ""
			}
			return received[len(received)-1]
		}, func() {
			mu.Lock()
			s := srv
			mu.Unlock()
			if s != nil {
				_ = s.Close()
			}
		}, func() error {
			mu.Lock()
			defer mu.Unlock()
			return lErr
		}
}

func TestServeProxyReplaysRequestAfterColdStart(t *testing.T) {
	addr, lastBody, stop, listenErr := delayedTarget(t, 300*time.Millisecond)
	defer stop()

	target, err := url.Parse("http://" + addr)
	if err != nil {
		t.Fatal(err)
	}

	c := &Conslee{rt: &fakeRuntime{running: map[string]bool{}}, reg: NewRegistry()}
	svc := &ServiceState{
		Config: configForTest("rerank", "infinity", time.Minute),
		Target: target,
	}
	svc.Config.StartupTimeout = 5 * time.Second

	req := httptest.NewRequest(http.MethodPost, "http://reranker.local/rerank", strings.NewReader(`{"query":"hi"}`))
	rec := httptest.NewRecorder()

	c.serveProxy(rec, req, svc, svc.snapshot(), true)

	if err := listenErr(); err != nil {
		t.Skipf("could not bind %s later: %v", addr, err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after replay, got %d (%s)", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "ok" {
		t.Fatalf("unexpected body %q", body)
	}
	if body := lastBody(); body != `{"query":"hi"}` {
		t.Fatalf("request body was not replayed intact, got %q", body)
	}
}

func TestServeProxyDoesNotReplayWithoutColdStart(t *testing.T) {
	addr, _, stop, _ := delayedTarget(t, 300*time.Millisecond)
	defer stop()

	target, err := url.Parse("http://" + addr)
	if err != nil {
		t.Fatal(err)
	}

	c := &Conslee{rt: &fakeRuntime{running: map[string]bool{}}, reg: NewRegistry()}
	svc := &ServiceState{
		Config: configForTest("app", "app-1", time.Minute),
		Target: target,
	}

	start := time.Now()
	req := httptest.NewRequest(http.MethodGet, "http://app.example.com/", nil)
	rec := httptest.NewRecorder()

	c.serveProxy(rec, req, svc, svc.snapshot(), false)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 without cold start, got %d", rec.Code)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("request should fail fast without a cold start, took %v", elapsed)
	}
}

func TestBufferRequestBodyMarksLargeBodiesAsNotReplayable(t *testing.T) {
	big := strings.Repeat("x", maxRetryBodyBytes+10)
	req := httptest.NewRequest(http.MethodPost, "http://app.example.com/", strings.NewReader(big))

	body, replayable := bufferRequestBody(req)
	if replayable {
		t.Fatal("large body must not be reported as replayable")
	}
	if body != nil {
		t.Fatal("large body must not be buffered")
	}

	// The full payload must still be forwarded to the target.
	rest, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatalf("read remaining body: %v", err)
	}
	if len(rest) != len(big) {
		t.Fatalf("body was truncated: got %d bytes, want %d", len(rest), len(big))
	}
}

func TestBufferRequestBodyReplayableForSmallBodies(t *testing.T) {
	payload := `{"query":"hi"}`
	req := httptest.NewRequest(http.MethodPost, "http://app.example.com/", strings.NewReader(payload))

	body, replayable := bufferRequestBody(req)
	if !replayable || string(body) != payload {
		t.Fatalf("expected replayable body, got replayable=%v body=%q", replayable, string(body))
	}

	noBody := httptest.NewRequest(http.MethodGet, "http://app.example.com/", nil)
	if _, replayable := bufferRequestBody(noBody); !replayable {
		t.Fatal("request without body must be replayable")
	}
}

func TestIsRetriableUpstreamError(t *testing.T) {
	if isRetriableUpstreamError(nil) {
		t.Fatal("nil error must not be retriable")
	}
	if !isRetriableUpstreamError(&net.OpError{Op: "dial", Err: errRefused{}}) {
		t.Fatal("dial errors must be retriable")
	}
	if !isRetriableUpstreamError(errString("read tcp: connection reset by peer")) {
		t.Fatal("connection reset must be retriable")
	}
	if isRetriableUpstreamError(errString("context deadline exceeded")) {
		t.Fatal("deadline exceeded must not be retried")
	}
}

type errString string

func (e errString) Error() string { return string(e) }

type errRefused struct{}

func (errRefused) Error() string { return "connection refused" }

// Ten requests hitting a sleeping service at the same time must start the
// container exactly once (real-world 502 storm found by the e2e run).
func TestEnsureRunningSerialisesConcurrentStarts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	rt := &fakeRuntime{running: map[string]bool{}}
	svc := &ServiceState{
		Config: configForTest("app", "app-1", time.Minute),
		Target: target,
	}
	svc.Config.StartupTimeout = 5 * time.Second

	var wg sync.WaitGroup
	errs := make(chan error, 10)
	startedFlags := make(chan bool, 10)

	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			started, err := ensureRunningTracked(context.Background(), rt, svc)
			errs <- err
			startedFlags <- started
		}()
	}
	wg.Wait()
	close(errs)
	close(startedFlags)

	for err := range errs {
		if err != nil {
			t.Fatalf("ensureRunning failed: %v", err)
		}
	}

	if got := rt.startCount(); got != 1 {
		t.Errorf("container started %d times, want 1", got)
	}

	exactlyOne := 0
	for started := range startedFlags {
		if started {
			exactlyOne++
		}
	}
	if exactlyOne != 1 {
		t.Errorf("%d callers reported a cold start, want exactly 1", exactlyOne)
	}
}

func TestInStartupWindow(t *testing.T) {
	svc := &ServiceState{Config: configForTest("app", "app-1", time.Minute)}
	svc.Config.StartupTimeout = 2 * time.Second

	if svc.inStartupWindow() {
		t.Fatal("service that was never started must not be in the startup window")
	}

	svc.startMu.Lock()
	svc.startedAt = time.Now()
	svc.startMu.Unlock()

	if !svc.inStartupWindow() {
		t.Fatal("service started just now must be in the startup window")
	}

	svc.startMu.Lock()
	svc.startedAt = time.Now().Add(-10 * time.Second)
	svc.startMu.Unlock()

	if svc.inStartupWindow() {
		t.Fatal("service started long ago must be outside the startup window")
	}
}
