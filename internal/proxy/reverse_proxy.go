package proxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

// Container lifecycle

// ensureRunning starts the service containers and waits until the target
// accepts connections.
func ensureRunning(ctx context.Context, rt ContainerRuntime, svc *ServiceState) error {
	_, err := ensureRunningTracked(ctx, rt, svc)
	return err
}

// ensureRunningTracked works like ensureRunning but also reports whether a
// container was actually started (a cold start). Callers use that flag to
// replay the first proxied request if the application refuses the connection
// right after being started — a common pattern for apps that bind the port,
// then restart their listener once the model/data is loaded.
func ensureRunningTracked(ctx context.Context, rt ContainerRuntime, svc *ServiceState) (bool, error) {
	// Serialise starts: when ten requests hit a sleeping service at once, only
	// one of them starts the containers and waits for readiness, the rest wait
	// here and then find the service already up.
	svc.startMu.Lock()
	defer svc.startMu.Unlock()

	// Snapshot first: startMu is held, but the API may still mutate the config.
	snap := svc.snapshot()

	names := containerNames(snap.Config)
	if len(names) == 0 {
		return false, fmt.Errorf("service %s has no containers", snap.Config.Name)
	}

	timeout := snap.Config.StartupTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	needWait := false

	for _, name := range names {
		st, err := rt.Inspect(opCtx, name)
		if err != nil {
			return false, fmt.Errorf("inspect %s: %w", name, err)
		}
		if st.Running {
			continue
		}
		log.Printf("starting container %s for service %s...", name, snap.Config.Name)
		if err := rt.Start(opCtx, name); err != nil {
			return false, fmt.Errorf("start %s: %w", name, err)
		}
		needWait = true
	}

	if !needWait {
		return false, nil
	}

	svc.startedAt = time.Now()

	hostPort := ""
	if snap.Target != nil {
		hostPort = snap.Target.Host
	}
	if hostPort == "" {
		log.Printf("service %s: no TargetURL/Host, skipping TCP/HTTP readiness check", snap.Config.Name)
		return true, nil
	}

	if err := waitTCP(opCtx, hostPort, timeout); err != nil {
		return true, err
	}
	if err := waitHTTP(opCtx, snap.Target, snap.Config.HealthPath, timeout); err != nil {
		return true, err
	}

	return true, nil
}

// Reverse proxy

func (c *Conslee) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	svc, ok := c.reg.GetByHost(host)
	if !ok {
		if r.URL.Path == "/" || r.URL.Path == "" {
			http.Redirect(w, r, "/ui/", http.StatusFound)
			return
		}
		log.Printf("unknown host: %s", host)
		http.Error(w, "unknown host", http.StatusBadGateway)
		return
	}

	snap := svc.snapshot()

	if snap.Config.Disabled {
		http.Error(w, "service is disabled", http.StatusServiceUnavailable)
		return
	}

	// A request in flight means the service is not idle: it covers the container
	// start wait, the proxied response and any long-lived stream (WebSocket
	// sessions of a web desktop or a document editor, large downloads) that can
	// outlast every idle timeout. Activity is stamped now as well, so the idle
	// window starts counting at the beginning, not only when the stream ends.
	svc.beginRequest()
	defer svc.endRequest()
	svc.touch()

	allowWakeHeader := strings.TrimSpace(strings.ToLower(r.Header.Get(probeAllowWakeHeader)))
	skipEnsure := allowWakeHeader == "false" || allowWakeHeader == "0" || allowWakeHeader == "no"

	now := time.Now()
	shouldUp := false
	mode := ModeOnDemand
	coldStart := false
	if snap.Schedule != nil {
		shouldUp = snap.ShouldBeUp(now)
		mode = snap.Schedule.Mode
	}

	switch mode {
	case ModeScheduleOnly:
		if !shouldUp {
			http.Error(w, "service is disabled by schedule", http.StatusServiceUnavailable)
			return
		}
		fallthrough
	case ModeBoth, ModeOnDemand:
		if skipEnsure {
			w.Header().Set(probeSignatureHeader, snap.Config.Name)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		started, err := ensureRunningTracked(r.Context(), c.rt, svc)
		if err != nil {
			log.Printf("ensureRunning error for %s: %v", snap.Config.Name, err)
			http.Error(w, "backend unavailable", http.StatusBadGateway)
			return
		}
		coldStart = started || svc.inStartupWindow()
	}

	if snap.Target == nil {
		http.Error(w, "service has no target configured", http.StatusServiceUnavailable)
		return
	}

	// The config may have changed while ensureRunning waited.
	snap = svc.snapshot()
	if snap.Target == nil {
		http.Error(w, "service has no target configured", http.StatusServiceUnavailable)
		return
	}

	c.serveProxy(w, r, svc, snap, coldStart)
}

const (
	// Requests up to this size are buffered so they can be replayed after a
	// cold start. Larger bodies are streamed and never retried.
	maxRetryBodyBytes = 8 << 20 // 8 MiB
	// Attempts for the first request after a cold start (including the first).
	// 12 * 250ms ≈ 3s of grace, still bounded by startup_timeout.
	coldStartAttempts   = 12
	coldStartRetryDelay = 250 * time.Millisecond
)

// serveProxy forwards the request to the target. When the containers were just
// started, a failed upstream connection is retried for a short while instead of
// handing a 502 to the client: applications like Infinity bind the port before
// they are actually ready and can refuse or reset the first connection.
func (c *Conslee) serveProxy(w http.ResponseWriter, r *http.Request, svc *ServiceState, snap ServiceSnapshot, coldStart bool) {
	body, replayable := bufferRequestBody(r)

	attempts := 1
	deadline := time.Now()
	if coldStart && replayable {
		attempts = coldStartAttempts
		startup := snap.Config.StartupTimeout
		if startup <= 0 {
			startup = 30 * time.Second
		}
		deadline = time.Now().Add(startup)
	}

	for attempt := 1; ; attempt++ {
		if body != nil {
			r.Body = io.NopCloser(bytes.NewReader(body))
		}

		var proxyErr error
		tw := &trackingWriter{ResponseWriter: w}

		proxy := newSingleHostReverseProxy(snap.Target, r)
		// Flush every write instead of buffering it. Go's reverse proxy only
		// flushes on its own for responses without a Content-Length (chunked),
		// so an endpoint that declares a length and then writes slowly — a
		// long-poll, a log tail, an SSE stream with a length, a token stream —
		// would reach the client in one piece at the end. -1 means "flush
		// immediately after each write", the equivalent of nginx's
		// proxy_buffering off.
		proxy.FlushInterval = -1
		proxy.ModifyResponse = func(resp *http.Response) error {
			resp.Header.Set(probeSignatureHeader, snap.Config.Name)
			return nil
		}
		proxy.ErrorHandler = func(_ http.ResponseWriter, req *http.Request, err error) {
			proxyErr = err
			log.Printf("proxy error for host=%s path=%s: %v", snap.Config.Name, req.URL.Path, err)
		}
		proxy.ServeHTTP(tw, r)

		if proxyErr == nil {
			svc.touch()
			return
		}

		if tw.wrote || attempt >= attempts || !isRetriableUpstreamError(proxyErr) || time.Now().After(deadline) {
			http.Error(w, "proxy error", http.StatusBadGateway)
			return
		}

		log.Printf("service %s: upstream not ready yet (%v), replaying request %d/%d",
			snap.Config.Name, proxyErr, attempt, attempts-1)
		time.Sleep(coldStartRetryDelay)
	}
}

// bufferRequestBody reads a small request body into memory so the request can
// be sent again. Returns replayable=false when the body is too large to buffer
// (the remaining bytes are streamed as usual).
func bufferRequestBody(r *http.Request) ([]byte, bool) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, true
	}

	buf, err := io.ReadAll(io.LimitReader(r.Body, maxRetryBodyBytes+1))
	if err != nil {
		// Broken body: forward whatever we already have.
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(buf), r.Body))
		return nil, false
	}

	if len(buf) > maxRetryBodyBytes {
		r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(buf), r.Body))
		return nil, false
	}

	_ = r.Body.Close()
	return buf, true
}

// trackingWriter records whether a response was already started, so a failed
// attempt can be replayed only while nothing has been sent to the client.
type trackingWriter struct {
	http.ResponseWriter
	wrote bool
}

func (t *trackingWriter) WriteHeader(code int) {
	t.wrote = true
	t.ResponseWriter.WriteHeader(code)
}

func (t *trackingWriter) Write(b []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(b)
}

func (t *trackingWriter) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		t.wrote = true
		f.Flush()
	}
}

// Unwrap exposes the wrapped writer to http.ResponseController, so streaming,
// flush deadlines and CloseNotify keep working through the proxy.
func (t *trackingWriter) Unwrap() http.ResponseWriter {
	return t.ResponseWriter
}

func (t *trackingWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := t.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("hijacking not supported")
	}
	t.wrote = true
	return hj.Hijack()
}

func isRetriableUpstreamError(err error) bool {
	if err == nil {
		return false
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"connection refused", "connection reset by peer", "broken pipe", "eof"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

func newSingleHostReverseProxy(target *url.URL, src *http.Request) *httputil.ReverseProxy {
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = &http.Transport{
		Proxy:             http.ProxyFromEnvironment,
		DialContext:       (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 0}).DialContext,
		ForceAttemptHTTP2: false,
		DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true,
		},
	}
	orig := proxy.Director
	proxy.Director = func(req *http.Request) {
		orig(req)
		req.Host = src.Host
		copyHeaders(src, req)
		setForwardedHeaders(src, req)
	}
	proxy.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, err error) {
		log.Printf("proxy error for host=%s path=%s: %v", src.Host, req.URL.Path, err)
		http.Error(rw, "proxy error", http.StatusBadGateway)
	}
	return proxy
}

// Header handling

func copyHeaders(src, dst *http.Request) {
	hopByHopHeaders := map[string]bool{
		"Connection":          true,
		"Keep-Alive":          true,
		"Proxy-Authenticate":  true,
		"Proxy-Authorization": true,
		"Te":                  true,
		"Trailers":            true,
		"Transfer-Encoding":   true,
		"Upgrade":             true,
	}

	for key, values := range src.Header {
		if hopByHopHeaders[key] {
			continue
		}
		dst.Header[key] = values
	}

	// Handle Connection header for WebSocket upgrades
	if conn := src.Header.Get("Connection"); conn != "" {
		dst.Header.Set("Connection", conn)
	}

	// Handle Upgrade header for WebSocket
	if upgrade := src.Header.Get("Upgrade"); upgrade != "" {
		dst.Header.Set("Upgrade", upgrade)
	}
}

// setForwardedHeaders sets X-Real-IP, X-Forwarded-For, X-Forwarded-Host, and X-Forwarded-Proto headers
func setForwardedHeaders(src, dst *http.Request) {
	// Handle X-Real-IP: forward if exists, otherwise set from RemoteAddr
	if v := src.Header.Get("X-Real-IP"); v != "" {
		dst.Header.Set("X-Real-IP", v)
	} else if ip := extractIPFromRemoteAddr(src.RemoteAddr); ip != "" {
		dst.Header.Set("X-Real-IP", ip)
	}

	// Handle X-Forwarded-For: append client IP
	clientIP := extractIPFromRemoteAddr(src.RemoteAddr)
	if clientIP == "" {
		clientIP = getClientIP(src)
	}
	if clientIP != "" {
		if existing := src.Header.Get("X-Forwarded-For"); existing != "" {
			dst.Header.Set("X-Forwarded-For", existing+", "+clientIP)
		} else {
			dst.Header.Set("X-Forwarded-For", clientIP)
		}
	} else if v := src.Header.Get("X-Forwarded-For"); v != "" {
		dst.Header.Set("X-Forwarded-For", v)
	}

	// Handle X-Forwarded-Host
	if v := src.Header.Get("X-Forwarded-Host"); v != "" {
		dst.Header.Set("X-Forwarded-Host", v)
	} else {
		dst.Header.Set("X-Forwarded-Host", src.Host)
	}

	// Handle X-Forwarded-Proto
	if v := src.Header.Get("X-Forwarded-Proto"); v != "" {
		dst.Header.Set("X-Forwarded-Proto", v)
	} else if src.TLS != nil {
		dst.Header.Set("X-Forwarded-Proto", "https")
	} else {
		dst.Header.Set("X-Forwarded-Proto", "http")
	}
}

// extractIPFromRemoteAddr extracts IP address from RemoteAddr string
func extractIPFromRemoteAddr(remoteAddr string) string {
	if remoteAddr == "" {
		return ""
	}
	ip, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		// If SplitHostPort fails, assume the whole string is the IP
		return remoteAddr
	}
	return ip
}

// getClientIP extracts the client IP address from the request headers
// Used as fallback when RemoteAddr is not available
func getClientIP(r *http.Request) string {
	// Check X-Real-IP first (set by upstream proxy)
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}
	// Check X-Forwarded-For (may contain multiple IPs, take the first)
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		ips := strings.Split(forwarded, ",")
		if len(ips) > 0 {
			return strings.TrimSpace(ips[0])
		}
	}
	return ""
}
