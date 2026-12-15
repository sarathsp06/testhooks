package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/sarathsp06/testhooks/internal/db"
	"github.com/sarathsp06/testhooks/internal/db/memstore"
	"github.com/sarathsp06/testhooks/internal/protect"
)

const testPassword = "open sesame"

// protectedServer is an API, capture handler and WebSocket on one in-memory
// store, with one password-protected server-mode endpoint.
type protectedServer struct {
	mux   *http.ServeMux
	store *memstore.Store
	setup protect.Setup
	ep    db.Endpoint
}

func newProtectedServer(t *testing.T, mode string) *protectedServer {
	t.Helper()
	log := zerolog.New(os.Stderr).Level(zerolog.Disabled)
	store, err := memstore.New("", log)
	if err != nil {
		t.Fatal(err)
	}
	capture, h := newTestCapture(store)
	mux := newMux(NewAPI(store, h, log))
	mux.Handle("/h/{slug}", capture)
	mux.Handle("/ws/{slug}", NewWS(store, h, log, []string{"*"}))

	setup, err := protect.NewSetup(testPassword)
	if err != nil {
		t.Fatal(err)
	}
	s := &protectedServer{mux: mux, store: store, setup: setup}
	w := s.do(t, "POST", "/api/endpoints", "", map[string]any{
		"mode": mode,
		"config": map[string]any{
			"protection": map[string]any{
				"public_key":  setup.PublicKey,
				"salt":        setup.Salt,
				"iterations":  setup.Iterations,
				"wrapped_key": setup.WrappedKey,
				"key":         setup.AccessKey,
			},
		},
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create: status %d: %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &s.ep); err != nil {
		t.Fatal(err)
	}
	return s
}

// do sends an API call, with the access key when key is set.
func (s *protectedServer) do(t *testing.T, method, path, key string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	if key != "" {
		req.Header.Set(protect.Header, key)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)
	return w
}

func (s *protectedServer) unlock(t *testing.T) *protectedKey {
	t.Helper()
	keys, err := protect.DeriveKeys(testPassword, s.setup.Salt, s.setup.Iterations)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := protect.Unwrap(keys, s.setup.WrappedKey)
	if err != nil {
		t.Fatal(err)
	}
	return &protectedKey{t: t, open: func(v string) ([]byte, error) { return protect.Open(priv, v) }}
}

type protectedKey struct {
	t    *testing.T
	open func(string) ([]byte, error)
}

func (k *protectedKey) json(sealed string, into any) {
	k.t.Helper()
	plain, err := k.open(sealed)
	if err != nil {
		k.t.Fatalf("open: %v", err)
	}
	if err := json.Unmarshal(plain, into); err != nil {
		k.t.Fatalf("decode %s: %v", plain, err)
	}
}

func TestProtected_CreateStoresOnlyTheKeyHash(t *testing.T) {
	s := newProtectedServer(t, "server")
	stored, err := s.store.GetEndpointByID(context.Background(), s.ep.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(stored.Config)
	if strings.Contains(raw, s.setup.AccessKey) {
		t.Fatal("the access key was stored")
	}
	if !strings.Contains(raw, `"key_hash"`) {
		t.Fatalf("no key hash stored: %s", raw)
	}
	if strings.Contains(string(mustJSON(t, s.ep)), "key_hash") {
		t.Fatal("the key hash was served")
	}
}

func TestProtected_LockedViewWithoutKey(t *testing.T) {
	s := newProtectedServer(t, "server")

	w := s.do(t, "GET", "/api/endpoints/"+s.ep.ID, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	var locked struct {
		Config map[string]map[string]any `json:"config"`
	}
	json.Unmarshal(w.Body.Bytes(), &locked)
	p := locked.Config["protection"]
	if p["salt"] != s.setup.Salt || len(locked.Config) != 1 {
		t.Fatalf("locked view = %s", w.Body)
	}
	for _, hidden := range []string{"public_key", "wrapped_key", "key_hash"} {
		if _, ok := p[hidden]; ok {
			t.Errorf("locked view shows %s", hidden)
		}
	}

	w = s.do(t, "GET", "/api/endpoints/"+s.ep.ID, s.setup.AccessKey, nil)
	if !strings.Contains(w.Body.String(), s.setup.WrappedKey) {
		t.Fatalf("unlocked view lacks the wrapped key: %s", w.Body)
	}

	w = s.do(t, "GET", "/api/endpoints", "", nil)
	if strings.Contains(w.Body.String(), "wrapped_key") {
		t.Fatalf("endpoint list shows the wrapped key without the access key: %s", w.Body)
	}
}

func TestProtected_RefusedWithoutKey(t *testing.T) {
	s := newProtectedServer(t, "server")
	id := s.ep.ID
	wrong := strings.Repeat("ab", 32)
	calls := []struct{ method, path string }{
		{"PATCH", "/api/endpoints/" + id},
		{"DELETE", "/api/endpoints/" + id},
		{"GET", "/api/endpoints/" + id + "/requests"},
		{"DELETE", "/api/endpoints/" + id + "/requests"},
		{"GET", "/api/endpoints/" + id + "/types"},
		{"POST", "/api/endpoints/" + id + "/preview"},
	}
	for _, key := range []string{"", wrong} {
		for _, c := range calls {
			w := s.do(t, c.method, c.path, key, map[string]any{"config": map[string]any{"forward_url": "https://attacker.example"}})
			if w.Code != http.StatusForbidden {
				t.Errorf("%s %s with key %q: status %d, want 403", c.method, c.path, key, w.Code)
			}
		}
	}
	stored, _ := s.store.GetEndpointByID(context.Background(), id)
	if strings.Contains(string(stored.Config), "attacker") {
		t.Fatal("config changed without the access key")
	}

	ws := httptest.NewRequest("GET", "/ws/"+s.ep.Slug, nil)
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, ws)
	if w.Code != http.StatusForbidden {
		t.Errorf("WebSocket without key: status %d, want 403", w.Code)
	}
}

func TestProtected_UpdateKeepsProtection(t *testing.T) {
	s := newProtectedServer(t, "server")
	other, _ := protect.NewSetup("attacker")
	w := s.do(t, "PATCH", "/api/endpoints/"+s.ep.ID, s.setup.AccessKey, map[string]any{
		"config": map[string]any{
			"forward_mode": "async",
			"protection":   map[string]any{"public_key": other.PublicKey, "salt": other.Salt},
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	stored, _ := s.store.GetEndpointByID(context.Background(), s.ep.ID)
	if !strings.Contains(string(stored.Config), s.setup.PublicKey) || strings.Contains(string(stored.Config), other.PublicKey) {
		t.Fatalf("protection changed: %s", stored.Config)
	}
	if !strings.Contains(string(stored.Config), "forward_mode") {
		t.Fatalf("the rest of the update was lost: %s", stored.Config)
	}
}

func TestProtected_CaptureIsSealed(t *testing.T) {
	s := newProtectedServer(t, "server")
	const secret = `{"card":"4242-4242-4242-4242"}`
	req := httptest.NewRequest("POST", "/h/"+s.ep.Slug+"?token=hunter2", strings.NewReader(secret))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Secret-Header", "classified")
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("capture: status %d: %s", w.Code, w.Body)
	}

	// Nothing readable is stored.
	rows, _ := s.store.ListRequests(context.Background(), s.ep.ID, 10, 0)
	if len(rows) != 1 {
		t.Fatalf("%d stored requests, want 1", len(rows))
	}
	row, _ := json.Marshal(rows[0])
	for _, leak := range []string{"4242", "classified", "hunter2", "X-Secret-Header", "application/json"} {
		if strings.Contains(string(row), leak) || strings.Contains(string(rows[0].ResponseInfo), leak) {
			t.Errorf("stored request contains %q: %s", leak, row)
		}
	}
	if rows[0].Size != len(secret) {
		t.Errorf("size = %d, want %d", rows[0].Size, len(secret))
	}

	// The API serves it sealed, and the password opens it.
	w = s.do(t, "GET", "/api/endpoints/"+s.ep.ID+"/requests", s.setup.AccessKey, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list: status %d", w.Code)
	}
	var list struct {
		Requests []sealedRequest `json:"requests"`
	}
	json.Unmarshal(w.Body.Bytes(), &list)
	if len(list.Requests) != 1 || list.Requests[0].Sealed == "" {
		t.Fatalf("list = %s", w.Body)
	}
	got := list.Requests[0]
	key := s.unlock(t)
	var opened struct {
		Method  string              `json:"method"`
		Body    string              `json:"body"`
		Headers map[string][]string `json:"headers"`
		Query   map[string][]string `json:"query"`
	}
	key.json(got.Sealed, &opened)
	if opened.Body != secret || opened.Method != "POST" || opened.Headers["X-Secret-Header"][0] != "classified" || opened.Query["token"][0] != "hunter2" {
		t.Fatalf("opened = %+v", opened)
	}

	var info struct {
		Sealed string `json:"sealed"`
	}
	json.Unmarshal(got.ResponseInfo, &info)
	var reply responseInfoPayload
	key.json(info.Sealed, &reply)
	if reply.Status != http.StatusOK || reply.Source != "default" {
		t.Fatalf("response info = %+v", reply)
	}

	// GET one request, too.
	w = s.do(t, "GET", "/api/requests/"+got.ID, s.setup.AccessKey, nil)
	if !strings.Contains(w.Body.String(), `"sealed"`) || strings.Contains(w.Body.String(), "4242") {
		t.Fatalf("get request = %s", w.Body)
	}
	if w = s.do(t, "GET", "/api/requests/"+got.ID, "", nil); w.Code != http.StatusForbidden {
		t.Fatalf("get request without key: status %d", w.Code)
	}
	if w = s.do(t, "GET", "/api/requests/"+got.ID+"/types", s.setup.AccessKey, nil); w.Code != http.StatusConflict {
		t.Fatalf("types of a sealed request: status %d, want 409", w.Code)
	}
}

func TestProtected_BrowserModeEventIsSealed(t *testing.T) {
	log := zerolog.New(os.Stderr).Level(zerolog.Disabled)
	s := newProtectedServer(t, "browser")
	_ = log
	capture, h := newTestCapture(s.store)
	ch, cancel := h.Subscribe(s.ep.Slug, 10)
	defer cancel()

	req := httptest.NewRequest("POST", "/h/"+s.ep.Slug, strings.NewReader(`{"secret":1}`))
	w := httptest.NewRecorder()
	captureMux(capture).ServeHTTP(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d", w.Code)
	}

	select {
	case msg := <-ch:
		if msg.Type != "request" || strings.Contains(string(msg.Data), "secret") {
			t.Fatalf("event %s: %s", msg.Type, msg.Data)
		}
		var ev sealedRequest
		json.Unmarshal(msg.Data, &ev)
		var opened map[string]any
		s.unlock(t).json(ev.Sealed, &opened)
		if opened["body"] != `{"secret":1}` {
			t.Fatalf("opened = %v", opened)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no request event")
	}
}

func TestProtected_BadSetupRejected(t *testing.T) {
	s := newProtectedServer(t, "server")
	good := map[string]any{
		"public_key":  s.setup.PublicKey,
		"salt":        s.setup.Salt,
		"iterations":  s.setup.Iterations,
		"wrapped_key": s.setup.WrappedKey,
		"key":         s.setup.AccessKey,
	}
	for field, bad := range map[string]any{
		"public_key": "bm9wZQ==",
		"salt":       "c2hvcnQ=",
		"iterations": 1000,
		"key":        "not-hex",
	} {
		p := map[string]any{}
		for k, v := range good {
			p[k] = v
		}
		p[field] = bad
		w := s.do(t, "POST", "/api/endpoints", "", map[string]any{"config": map[string]any{"protection": p}})
		if w.Code != http.StatusBadRequest {
			t.Errorf("bad %s: status %d, want 400", field, w.Code)
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
