// Package realtime implements the gateway WS tunnel: /ws is raw-byte passthrough to realtime-hub.
// The buffered reverse proxy (internal/proxy) cannot carry a WS upgrade, so nothing is parsed or buffered before or after the handshake: Hijack the client connection, forward the request head verbatim, then splice both directions.
// JWT validation is still performed by the hub at upgrade time (the trust boundary is unchanged; the gateway only adds X-Forwarded-For).
package realtime

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Tunnel is the raw passthrough tunnel to realtime-hub.
type Tunnel struct {
	hostPort    string
	dialTimeout time.Duration
}

// NewTunnel takes a base URL of the form http://host:port (cleartext intranet convention; only http is supported).
func NewTunnel(baseURL string, timeout time.Duration) (*Tunnel, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(baseURL), "/"))
	if err != nil {
		return nil, fmt.Errorf("parse realtime hub base url: %w", err)
	}
	if u.Scheme != "http" || u.Host == "" {
		return nil, fmt.Errorf("invalid realtime hub base url: %s", baseURL)
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Tunnel{hostPort: u.Host, dialTimeout: timeout}, nil
}

// Handler does raw passthrough for GET /ws. An unreachable hub returns 502 before the Hijack (preserving normal error
// semantics); a failed upgrade or a non-WS request flows back to the client verbatim as the hub's response.
func (t *Tunnel) Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		backend, err := net.DialTimeout("tcp", t.hostPort, t.dialTimeout)
		if err != nil {
			writeTunnelError(w, http.StatusBadGateway, "realtime hub unavailable")
			return
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			_ = backend.Close()
			writeTunnelError(w, http.StatusInternalServerError, "connection does not support upgrade")
			return
		}
		clientConn, clientRW, err := hijacker.Hijack()
		if err != nil {
			_ = backend.Close()
			return
		}
		if _, err := backend.Write(tunnelRequestHead(r, t.hostPort)); err != nil {
			_ = clientConn.Close()
			_ = backend.Close()
			return
		}
		// The tunnel shuttles in the background and the handler returns immediately (a long-lived connection must not be charged to go-zero's
		// timeout watchdog); the connection is already Hijacked, so net/http no longer owns it.
		go splice(backend, clientConn, clientRW.Reader)
	}
}

// splice shuttles bytes both ways until either side closes; the request head has already been written, so this is a pure byte stream afterwards.
func splice(backend net.Conn, clientConn net.Conn, clientSide io.Reader) {
	defer backend.Close()
	defer clientConn.Close()
	go func() {
		_, _ = io.Copy(backend, clientSide)
		_ = backend.Close() // unblock the copy on the other side
	}()
	_, _ = io.Copy(clientConn, backend)
}

// tunnelRequestHead rewrites the request line and Host and passes all other client headers through verbatim —
// Connection/Upgrade/Sec-WebSocket-* are the upgrade handshake itself and must not be stripped
// (different from the buffered reverse proxy's hop-by-hop stripping: this connection is the last hop).
func tunnelRequestHead(r *http.Request, hostPort string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\n", r.Method, r.URL.RequestURI())
	fmt.Fprintf(&b, "Host: %s\r\n", hostPort)
	if ip, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && ip != "" {
		fmt.Fprintf(&b, "X-Forwarded-For: %s\r\nX-Real-Ip: %s\r\n", ip, ip)
	}
	for key, values := range r.Header {
		switch strings.ToLower(key) {
		case "host", "x-forwarded-for", "x-real-ip":
			continue
		}
		for _, v := range values {
			fmt.Fprintf(&b, "%s: %s\r\n", key, v)
		}
	}
	b.WriteString("\r\n")
	return []byte(b.String())
}

func writeTunnelError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, fmt.Sprintf(`{"code":%d,"message":%q}`, status, message))
}
