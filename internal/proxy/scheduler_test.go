package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"conslee/internal/config"
)

func configForTest(name, container string, idle time.Duration) config.ServiceConfig {
	return config.ServiceConfig{
		Name:           name,
		Containers:     []string{container},
		Mode:           "on_demand",
		IdleTimeout:    idle,
		RawIdleTimeout: idle.String(),
	}
}

// fakeRuntime is an in-memory, goroutine-safe ContainerRuntime for tests.
type fakeRuntime struct {
	mu      sync.Mutex
	running map[string]bool
	started []string
	stopped []string
}

func (f *fakeRuntime) Inspect(_ context.Context, name string) (ContainerState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return ContainerState{Running: f.running[name]}, nil
}

func (f *fakeRuntime) Start(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running[name] = true
	f.started = append(f.started, name)
	return nil
}

func (f *fakeRuntime) Stop(_ context.Context, name string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.running[name] = false
	f.stopped = append(f.stopped, name)
	return nil
}

func (f *fakeRuntime) startCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.started)
}

func (f *fakeRuntime) stopCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.stopped)
}

func (f *fakeRuntime) List(context.Context, bool) ([]ContainerInfo, error) {
	return nil, nil
}

// A container that must stay up because of the schedule window must not be
// stopped by the idle reaper (regression test for the "both" mode restart loop).
func TestReapIdleKeepsScheduledServiceUp(t *testing.T) {
	rt := &fakeRuntime{running: map[string]bool{"app-1": true}}
	c := &Conslee{rt: rt, reg: NewRegistry()}

	startMinutes := time.Now().Add(-1 * time.Hour)
	stopMinutes := time.Now().Add(1 * time.Hour)

	svc := &ServiceState{
		Config:       configForTest("app", "app-1", time.Minute),
		LastActivity: time.Now().Add(-24 * time.Hour),
		Schedule: &ServiceSchedule{
			Mode:         ModeBoth,
			Days:         map[time.Weekday]bool{},
			StartMinutes: startMinutes.Hour()*60 + startMinutes.Minute(),
			StopMinutes:  stopMinutes.Hour()*60 + stopMinutes.Minute(),
		},
	}
	c.reg.Add("app.example.com", svc)

	c.reapIdle(context.Background())

	if len(rt.stopped) != 0 {
		t.Errorf("scheduled service was stopped inside its window: %v", rt.stopped)
	}
}

func TestReapIdleStopsIdleOnDemandService(t *testing.T) {
	rt := &fakeRuntime{running: map[string]bool{"app-1": true}}
	c := &Conslee{rt: rt, reg: NewRegistry()}

	svc := &ServiceState{
		Config:       configForTest("app", "app-1", time.Minute),
		LastActivity: time.Now().Add(-10 * time.Minute),
	}
	c.reg.Add("app.example.com", svc)

	c.reapIdle(context.Background())

	if len(rt.stopped) != 1 || rt.stopped[0] != "app-1" {
		t.Errorf("expected app-1 to be stopped, got %v", rt.stopped)
	}
}

func TestReapIdleIgnoresDisabledService(t *testing.T) {
	rt := &fakeRuntime{running: map[string]bool{"app-1": true}}
	c := &Conslee{rt: rt, reg: NewRegistry()}

	cfg := configForTest("app", "app-1", time.Minute)
	cfg.Disabled = true
	svc := &ServiceState{Config: cfg, LastActivity: time.Now().Add(-time.Hour)}
	c.reg.Add("app.example.com", svc)

	c.reapIdle(context.Background())

	if len(rt.stopped) != 0 {
		t.Errorf("disabled service was stopped: %v", rt.stopped)
	}
}

// A live request must protect the container from the reaper: a web desktop or
// editor session produces no new requests while it is open.
func TestReapIdleSkipsServiceWithRequestInFlight(t *testing.T) {
	rt := &fakeRuntime{running: map[string]bool{"app-1": true}}
	c := &Conslee{rt: rt, reg: NewRegistry()}

	svc := &ServiceState{
		Config:       configForTest("app", "app-1", time.Minute),
		LastActivity: time.Now().Add(-time.Hour),
	}
	c.reg.Add("app.example.com", svc)

	svc.beginRequest()
	c.reapIdle(context.Background())
	if rt.stopCount() != 0 {
		t.Fatalf("container was stopped under a live request")
	}

	svc.endRequest()
	c.reapIdle(context.Background())
	if rt.stopCount() != 1 {
		t.Fatalf("expected the container to be stopped once the request finished, stops=%d", rt.stopCount())
	}
}

func TestSnapshotReportsActiveRequests(t *testing.T) {
	svc := &ServiceState{Config: configForTest("app", "app-1", time.Minute)}
	if svc.snapshot().HasActiveRequests() {
		t.Fatal("idle service must not report active requests")
	}

	svc.beginRequest()
	svc.beginRequest()
	if got := svc.snapshot().Active; got != 2 {
		t.Fatalf("active = %d, want 2", got)
	}

	svc.endRequest()
	svc.endRequest()
	svc.endRequest() // extra end must not go negative
	if got := svc.snapshot().Active; got != 0 {
		t.Fatalf("active = %d, want 0", got)
	}
}

// The whole request is bracketed, including a response that streams for far
// longer than the idle timeout.
func TestServeHTTPKeepsServiceBusyWhileStreaming(t *testing.T) {
	release := make(chan struct{})
	upstreamStarted := make(chan struct{})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(upstreamStarted)
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("done"))
	}))
	defer upstream.Close()

	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}

	rt := &fakeRuntime{running: map[string]bool{"app-1": true}}
	c := &Conslee{rt: rt, reg: NewRegistry()}

	cfg := configForTest("app", "app-1", time.Millisecond)
	cfg.StartupTimeout = 5 * time.Second
	svc := &ServiceState{Config: cfg, Target: target, LastActivity: time.Now().Add(-time.Hour)}
	c.reg.Add("app.example.com", svc)

	req := httptest.NewRequest(http.MethodGet, "http://app.example.com/stream", nil)
	rec := httptest.NewRecorder()

	done := make(chan struct{})
	go func() {
		c.ServeHTTP(rec, req)
		close(done)
	}()

	<-upstreamStarted

	if !svc.snapshot().HasActiveRequests() {
		t.Error("service must look busy while a request is being served")
	}
	c.reapIdle(context.Background())
	if rt.stopCount() != 0 {
		t.Fatal("container was stopped while the upstream request was still open")
	}

	close(release)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("request did not finish")
	}

	if svc.snapshot().HasActiveRequests() {
		t.Error("service must be idle again after the request finished")
	}
	// The idle window restarts from the end of the request.
	time.Sleep(20 * time.Millisecond)
	c.reapIdle(context.Background())
	if rt.stopCount() != 1 {
		t.Fatalf("expected the container to stop after the stream ended, stops=%d", rt.stopCount())
	}
}
