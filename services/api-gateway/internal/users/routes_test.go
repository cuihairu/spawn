package users

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tappi/tappi/services/api-gateway/internal/config"
	"github.com/tappi/tappi/services/api-gateway/internal/svc"

	"github.com/zeromicro/go-zero/rest"
)

// TestUserProxyRoutesPassthrough real rest server plus an httptest upstream:
// verifies the register route's method, path, Bearer/body pass-through and the
// verbatim response body.
func TestUserProxyRoutesPassthrough(t *testing.T) {
	type hit struct{ method, path, auth, body string }
	var hits []hit
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		hits = append(hits, hit{r.Method, r.URL.Path, r.Header.Get("Authorization"), string(b)})
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/users/7" && r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"code":401,"message":"missing authorization token"}`)
			return
		}
		io.WriteString(w, `{"proxied":true}`)
	}))
	t.Cleanup(upstream.Close)

	var cfg config.Config
	cfg.Upstreams.UserService.BaseURL = upstream.URL
	cfg.Upstreams.UserService.Timeout = 2000
	serverCtx := &svc.ServiceContext{Config: cfg}

	l := startTestServer(t, serverCtx)

	// Register: the envelope response passes through verbatim (business errors ride
	// HTTP 200 + code != 200, client-side semantics unchanged).
	resp, err := http.Post(l+"/auth/register", "application/json",
		strings.NewReader(`{"username":"alice","email":"a@x.dev","password":"pw"}`))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	body := readAll(t, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || body != `{"proxied":true}` {
		t.Fatalf("register status=%d body=%q", resp.StatusCode, body)
	}
	last := hits[len(hits)-1]
	if last.method != http.MethodPost || last.path != "/auth/register" ||
		!strings.Contains(last.body, `"username":"alice"`) {
		t.Fatalf("register hit = %+v", last)
	}

	// Profile: Bearer pass-through.
	req, _ := http.NewRequest(http.MethodGet, l+"/users/7", nil)
	req.Header.Set("Authorization", "Bearer gw-token")
	profResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /users/7: %v", err)
	}
	body = readAll(t, profResp.Body)
	profResp.Body.Close()
	if profResp.StatusCode != 200 || body != `{"proxied":true}` {
		t.Fatalf("profile status=%d body=%q", profResp.StatusCode, body)
	}
	last = hits[len(hits)-1]
	if last.method != http.MethodGet || last.path != "/users/7" || last.auth != "Bearer gw-token" {
		t.Fatalf("profile hit = %+v", last)
	}

	// Anonymous profile -> upstream 401 passes through verbatim (the app's
	// unified redirect to login on 401 depends on the status code).
	anonResp, err := http.Get(l + "/users/7")
	if err != nil {
		t.Fatalf("GET anon: %v", err)
	}
	anonResp.Body.Close()
	if anonResp.StatusCode != 401 {
		t.Fatalf("anon profile status=%d, want 401", anonResp.StatusCode)
	}
}

// TestRegisterUserProxyRoutesPanics an illegal upstream URL -> NewUpstream
// fails and panics.
func TestRegisterUserProxyRoutesPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("invalid upstream base url must panic at registration")
		}
	}()

	var cfg config.Config
	cfg.Upstreams.UserService.BaseURL = "/relative/only"
	cfg.Upstreams.UserService.Timeout = 1000
	RegisterUserProxyRoutes(rest.MustNewServer(rest.RestConf{}), &svc.ServiceContext{Config: cfg})
}

func startTestServer(t *testing.T, serverCtx *svc.ServiceContext) string {
	t.Helper()
	port := freePort(t)
	var conf rest.RestConf
	conf.Port = port
	server := rest.MustNewServer(conf)
	RegisterUserProxyRoutes(server, serverCtx)
	go server.Start()
	t.Cleanup(server.Stop)

	base := "http://127.0.0.1:" + strconv.Itoa(port)
	deadline := time.Now().Add(3 * time.Second)
	for {
		resp, err := http.Get(base + "/readyz") // unregistered path: liveness probe, not proxied
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			return base
		}
		if time.Now().After(deadline) {
			t.Fatal("proxy test server did not become ready")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("grab port: %v", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func readAll(t *testing.T, r io.Reader) string {
	t.Helper()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(b)
}
