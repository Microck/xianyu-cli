package testutil

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// FakeEngine is a stand-in for the Galleton HTTP API, enough for the CLI's
// session lifecycle: connect, status, headers, request, refresh, forget, pause,
// resume, list, shutdown. It keeps cookies per session and lets a test read
// what the daemon saw, so the CLI's mtop signing can be checked end to end
// without the real engine.
type FakeEngine struct {
	srv *httptest.Server
	// CookieHeader is attached to every managed request. A test sets it and
	// then reads Requests to see what the CLI signed.
	CookieHeader string
	// Upstream is where managed requests are forwarded, with CookieHeader
	// attached, the way the real daemon sends them. Empty answers a canned
	// success instead.
	Upstream string
	// Respond answers a managed request instead of forwarding it.
	Respond func(method, rawURL string, body []byte) (int, []byte)
	// FailHeaders makes the headers endpoint refuse, for error tests.
	FailHeaders bool

	mu        sync.Mutex
	sessions  map[string]bool
	Requests  []ManagedRequest
	Forgets   []string
	Pauses    map[string]int
	Refreshed []string
	Puts      []map[string]any
}

// ManagedRequest is one request the CLI sent through the daemon, with the
// signature parameters it built.
type ManagedRequest struct {
	Method string
	URL    string
	Query  map[string]string
	Form   map[string]string
	Body   []byte
}

// NewFakeEngine starts a fake daemon and returns it with its base URL.
func NewFakeEngine() *FakeEngine {
	e := &FakeEngine{sessions: map[string]bool{}, Pauses: map[string]int{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ok": true, "version": "0.1.1"})
	})
	mux.HandleFunc("/v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		list := make([]map[string]any, 0, len(e.sessions))
		for id := range e.sessions {
			list = append(list, e.metadata(id))
		}
		e.mu.Unlock()
		writeJSON(w, map[string]any{"sessions": list})
	})
	mux.HandleFunc("/v1/sessions/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/v1/sessions/")
		id, action, _ := strings.Cut(rest, "/")
		switch action {
		case "":
			switch r.Method {
			case http.MethodPut:
				var in map[string]any
				_ = json.NewDecoder(r.Body).Decode(&in)
				e.mu.Lock()
				e.sessions[id] = true
				e.Puts = append(e.Puts, in)
				e.mu.Unlock()
				writeJSON(w, e.metadata(id))
			case http.MethodGet:
				if !e.has(id) {
					problem(w, 404, "not_found")
					return
				}
				writeJSON(w, e.metadata(id))
			case http.MethodDelete:
				e.mu.Lock()
				delete(e.sessions, id)
				e.Forgets = append(e.Forgets, id)
				e.mu.Unlock()
				w.WriteHeader(204)
			default:
				http.Error(w, "method", http.StatusMethodNotAllowed)
			}
		case "status":
			if !e.has(id) {
				problem(w, 404, "not_found")
				return
			}
			writeJSON(w, e.metadata(id))
		case "headers":
			if e.FailHeaders {
				problem(w, 401, "unauthorized")
				return
			}
			if !e.has(id) {
				problem(w, 404, "not_found")
				return
			}
			writeJSON(w, map[string]any{"headers": map[string]string{"Cookie": e.CookieHeader}, "revision": 1})
		case "request":
			e.handleRequest(w, r, id)
		case "refresh":
			e.mu.Lock()
			e.Refreshed = append(e.Refreshed, id)
			e.mu.Unlock()
			writeJSON(w, e.metadata(id))
		default:
			problem(w, 404, "not_found")
		}
	})
	mux.HandleFunc("/v1/providers/", func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		defer e.mu.Unlock()
		path := strings.TrimPrefix(r.URL.Path, "/v1/providers/")
		provider := strings.TrimSuffix(path, "/pause")
		if strings.HasSuffix(path, "/pause") {
			if r.Method == http.MethodPost {
				var in struct {
					Seconds int `json:"seconds"`
				}
				_ = json.NewDecoder(r.Body).Decode(&in)
				e.Pauses[provider] = in.Seconds
			} else {
				delete(e.Pauses, provider)
			}
			writeJSON(w, map[string]any{"provider": provider, "paused_until": nil})
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("/v1/shutdown", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(204)
	})
	e.srv = httptest.NewServer(mux)
	return e
}

func (e *FakeEngine) handleRequest(w http.ResponseWriter, r *http.Request, id string) {
	if !e.has(id) {
		problem(w, 404, "not_found")
		return
	}
	var in struct {
		Method     string            `json:"method"`
		URL        string            `json:"url"`
		Headers    map[string]string `json:"headers"`
		BodyBase64 string            `json:"body_base64"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		problem(w, 400, "invalid")
		return
	}
	body, _ := base64.StdEncoding.DecodeString(in.BodyBase64)
	u, _ := url.Parse(in.URL)
	form := map[string]string{}
	if vals, err := url.ParseQuery(string(body)); err == nil {
		for k, v := range vals {
			if len(v) > 0 {
				form[k] = v[0]
			}
		}
	}
	query := map[string]string{}
	for k, v := range u.Query() {
		if len(v) > 0 {
			query[k] = v[0]
		}
	}
	e.mu.Lock()
	e.Requests = append(e.Requests, ManagedRequest{Method: in.Method, URL: in.URL, Query: query, Form: form, Body: body})
	e.mu.Unlock()
	status, respBody := 200, []byte(`{"ret":["SUCCESS::调用成功"],"data":{}}`)
	if e.Respond != nil {
		status, respBody = e.Respond(in.Method, in.URL, body)
	} else if e.Upstream != "" {
		status, respBody = forward(e.Upstream, in.Method, in.URL, in.Headers, e.CookieHeader, body)
	}
	writeJSON(w, map[string]any{
		"status":      status,
		"headers":     http.Header{"Content-Type": {"application/json"}},
		"body_base64": base64.StdEncoding.EncodeToString(respBody),
		"revision":    1,
	})
}

// forward replays one managed request against the fake gateway, attaching the
// session's cookies and the CLI's own headers.
func forward(upstream, method, rawURL string, headers map[string]string, cookie string, body []byte) (int, []byte) {
	req, err := http.NewRequest(method, rawURL, strings.NewReader(string(body)))
	if err != nil {
		return 502, []byte(`{"ret":["FAIL_SYS_PARAM_INVALID::bad request"]}`)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 502, []byte(`{"ret":["FAIL_SYS_PARAM_INVALID::upstream unreachable"]}`)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func (e *FakeEngine) has(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sessions[id]
}

func (e *FakeEngine) metadata(id string) map[string]any {
	return map[string]any{
		"id": id, "provider": "goofish", "status": "ready", "revision": 1,
		"created_at":   "2026-01-01T00:00:00Z",
		"last_refresh": "2026-01-01T00:00:00Z",
		"next_refresh": "2026-01-01T00:05:00Z",
		"cookie_count": 7,
	}
}

// Close stops the fake daemon.
func (e *FakeEngine) Close() { e.srv.Close() }

// URL is the daemon's base URL.
func (e *FakeEngine) URL() string { return e.srv.URL }

// Requests returns a snapshot of what the CLI sent through the daemon.
func (e *FakeEngine) Sent() []ManagedRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]ManagedRequest(nil), e.Requests...)
}

// WriteToken writes the api.token file the CLI reads for an external daemon and
// returns its path.
func WriteToken(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "api.token")
	return path, os.WriteFile(path, []byte("test-token\n"), 0o600)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"type":"about:blank","title":%q,"status":%d,"code":%q}`, code, status, code)
}
