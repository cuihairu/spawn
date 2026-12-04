package proxy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Upstream struct {
	baseURL *url.URL
	client  *http.Client
	// streamClient has no overall timeout (dial/handshake/TLS each have their own limit): a GB-scale package transfer
	// must not be bound by the JSON reverse proxy's overall Timeout (GP-105 package channel).
	streamClient *http.Client
}

func NewUpstream(baseURL string, timeout time.Duration) (*Upstream, error) {
	if strings.TrimSpace(baseURL) == "" {
		return nil, fmt.Errorf("upstream base url is empty")
	}
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil {
		return nil, fmt.Errorf("parse upstream base url: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("invalid upstream base url: %s", baseURL)
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return &Upstream{
		baseURL:      u,
		client:       &http.Client{Timeout: timeout},
		streamClient: &http.Client{Transport: transport},
	}, nil
}

func (u *Upstream) Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u.serveHTTP(w, r)
	}
}

// HandlerFor forwards to a fixed path: use it when the gateway path and the upstream path differ in name. The gateway's route table
// is globally unique (registering the same method+path twice panics the rest server at startup), whereas an upstream
// service decides its own public path (e.g. both courier-adapter and payments mount audit read-back at /admin/audit); the two same-named paths must therefore each occupy one in-domain path
// (/admin/courier/audit, /admin/payments/audit) through the gateway and are restored to the upstream path when forwarded.
func (u *Upstream) HandlerFor(upstreamPath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u.serveHTTPPath(w, r, upstreamPath)
	}
}

// StreamingHandler GP-105 package channel (partner upload/player controlled download): the request body is not buffered,
// no overall timeout is set, and bytes pass through in a stream — the JSON reverse proxy, bounded by a 1 MiB buffer and an overall timeout, cannot carry
// a GB-scale package. The size cap (2 GiB) and auth are enforced on the game-catalog side; a fixed-length body takes priority
// (ContentLength passthrough), and Go falls back to chunked when the length is unknown (game-catalog's multipart
// parsing is stream-based and does not depend on a fixed length).
func (u *Upstream) StreamingHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u.serveHTTPStreaming(w, r)
	}
}

func (u *Upstream) serveHTTPStreaming(w http.ResponseWriter, r *http.Request) {
	upstreamURL := *u.baseURL
	upstreamURL.Path = strings.TrimRight(u.baseURL.Path, "/") + r.URL.Path
	upstreamURL.RawQuery = r.URL.RawQuery

	req, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL.String(), r.Body)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "bad gateway")
		return
	}
	req.Header = cloneHeader(r.Header)
	if r.ContentLength >= 0 {
		req.ContentLength = r.ContentLength
	}
	req.Host = u.baseURL.Host

	resp, err := u.streamClient.Do(req)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "upstream unavailable")
		return
	}
	defer resp.Body.Close()

	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// maxProxyBody caps the reverse-proxy request body: mobile requests are all small JSON and are forwarded with a fixed
// Content-Length after buffering (see the note inside serveHTTP); exceeding it yields a 413 immediately.
const maxProxyBody = 1 << 20 // 1 MiB

func (u *Upstream) serveHTTP(w http.ResponseWriter, r *http.Request) {
	u.serveHTTPPath(w, r, r.URL.Path)
}

// serveHTTPPath is the reverse proxy's shared implementation; upstreamPath is the upstream-side path (same-name forwarding passes
// r.URL.Path, HandlerFor passes a fixed path).
func (u *Upstream) serveHTTPPath(w http.ResponseWriter, r *http.Request, upstreamPath string) {
	upstreamURL := *u.baseURL
	upstreamURL.Path = strings.TrimRight(u.baseURL.Path, "/") + upstreamPath
	upstreamURL.RawQuery = r.URL.RawQuery

	// Buffer the request body before forwarding: forwarding r.Body directly leaves the length unknown, so Go switches to chunked
	// encoding, which go-zero upstreams fail to parse (user-service empirically reports httpx.Parse
	// "field is not set", while the identical request sent directly with Content-Length works).
	// After buffering, a *bytes.Reader lets the http library attach a fixed-length Content-Length automatically.
	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, maxProxyBody+1))
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "read request body")
		return
	}
	if len(bodyBytes) > maxProxyBody {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	var body io.Reader
	if len(bodyBytes) > 0 {
		body = bytes.NewReader(bodyBytes)
	}

	req, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL.String(), body)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "bad gateway")
		return
	}
	req.Header = cloneHeader(r.Header)
	req.Header.Del("Content-Length") // the fixed length is driven by req.ContentLength; avoid writing it twice
	req.Host = u.baseURL.Host

	resp, err := u.client.Do(req)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "upstream unavailable")
		return
	}
	defer resp.Body.Close()

	copyHeader(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, fmt.Sprintf(`{"code":%d,"message":%q}`, status, message))
}

func cloneHeader(h http.Header) http.Header {
	out := make(http.Header, len(h))
	for k, vv := range h {
		if isHopByHopHeader(k) {
			continue
		}
		copied := make([]string, len(vv))
		copy(copied, vv)
		out[k] = copied
	}
	return out
}

func copyHeader(dst, src http.Header) {
	for k := range dst {
		if isHopByHopHeader(k) {
			dst.Del(k)
		}
	}
	for k, vv := range src {
		if isHopByHopHeader(k) {
			continue
		}
		for _, v := range vv {
			dst.Add(k, v)
		}
	}
}

func isHopByHopHeader(k string) bool {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "connection", "proxy-connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
		"te", "trailer", "transfer-encoding", "upgrade":
		return true
	default:
		return false
	}
}

func (u *Upstream) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.baseURL.String()+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("upstream unhealthy: %d", resp.StatusCode)
	}
	return nil
}
