package handler

import (
	"crypto/ecdh"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/sarathsp06/testhooks/internal/config"
	"github.com/sarathsp06/testhooks/internal/db"
	"github.com/sarathsp06/testhooks/internal/protect"
)

// Password-protected endpoints (see internal/protect). The server seals what
// it captures with the endpoint's public key, keeps only a hash of the access
// key, and asks for that key before showing or changing anything.

// protectionError is a bad protection object in a create request.
type protectionError string

func (e protectionError) Error() string { return string(e) }

// errProtected is the body of the 403 sent without the right access key.
const errProtected = "this endpoint is password-protected: unlock it with its password (the access key goes in the " + protect.Header + " header)"

// errSealedTypes is sent where the server would need to read a sealed body.
const errSealedTypes = "this endpoint's requests are encrypted and the server can't read them: decrypt the body and send it to POST /api/types"

// protectionOf returns ep's protection, or nil when it has none.
func protectionOf(ep *db.Endpoint) *config.ProtectionConfig {
	if ep == nil {
		return nil
	}
	p := config.ParseEndpointConfig(ep.Config).Protection
	if p == nil || p.KeyHash == "" {
		return nil
	}
	return p
}

// prepareProtection checks the protection object in a new endpoint's config
// and replaces its access key with the key's hash. A config without one is
// returned as is.
func prepareProtection(cfg json.RawMessage) (json.RawMessage, error) {
	var top map[string]json.RawMessage
	if len(cfg) == 0 || json.Unmarshal(cfg, &top) != nil || top == nil {
		return cfg, nil
	}
	raw, has := top["protection"]
	if !has || string(raw) == "null" {
		delete(top, "protection")
		return json.Marshal(top)
	}
	var p config.ProtectionConfig
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, protectionError("protection must be an object: " + err.Error())
	}
	if p.Version != 0 && p.Version != protect.Version {
		return nil, protectionError(fmt.Sprintf("protection.version %d is not supported; use %d", p.Version, protect.Version))
	}
	if _, err := protect.ParsePublicKey(p.PublicKey); err != nil {
		return nil, protectionError("protection.public_key: must be a base64 uncompressed P-256 public key")
	}
	if !protect.ValidSalt(p.Salt) {
		return nil, protectionError("protection.salt: must be at least 16 random bytes, base64")
	}
	if p.Iterations < protect.MinIterations || p.Iterations > protect.MaxIterations {
		return nil, protectionError(fmt.Sprintf("protection.iterations: must be between %d and %d", protect.MinIterations, protect.MaxIterations))
	}
	if !protect.ValidWrappedKey(p.WrappedKey) {
		return nil, protectionError("protection.wrapped_key: must be the private key wrapped with the password, base64")
	}
	hash, err := protect.HashAccessKey(p.Key)
	if err != nil {
		return nil, protectionError("protection.key: must be the 64-character hex access key derived from the password")
	}
	p.Version = protect.Version
	p.Key = ""
	p.KeyHash = hash
	if top["protection"], err = json.Marshal(p); err != nil {
		return nil, err
	}
	return json.Marshal(top)
}

// keepProtection returns cfg with the protection object of old, the stored
// config: protection is set when an endpoint is created and can't be added,
// changed or removed later. Clients send back the config they were served, so
// a protection object in cfg is expected and ignored.
func keepProtection(cfg, old json.RawMessage) (json.RawMessage, error) {
	var top map[string]json.RawMessage
	if len(cfg) == 0 || json.Unmarshal(cfg, &top) != nil || top == nil {
		top = map[string]json.RawMessage{}
	}
	delete(top, "protection")
	var prev map[string]json.RawMessage
	if len(old) > 0 && json.Unmarshal(old, &prev) == nil {
		if p, ok := prev["protection"]; ok {
			top["protection"] = p
		}
	}
	if len(top) == 0 && len(cfg) == 0 {
		return cfg, nil
	}
	return json.Marshal(top)
}

// accessKey returns the access key a caller sent: the header on API calls, or
// a "key.<hex>" subprotocol on a WebSocket.
func accessKey(r *http.Request) string {
	if k := r.Header.Get(protect.Header); k != "" {
		return k
	}
	for _, p := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
		if p = strings.TrimSpace(p); strings.HasPrefix(p, protect.WSProtocolPrefix) {
			return strings.TrimPrefix(p, protect.WSProtocolPrefix)
		}
	}
	return ""
}

// unlocked reports whether r may see and change ep: always for an endpoint
// without protection, and with the right access key for one with it.
func unlocked(r *http.Request, ep *db.Endpoint) bool {
	p := protectionOf(ep)
	return p == nil || protect.CheckAccessKey(accessKey(r), p.KeyHash)
}

// requireUnlocked writes a 403 and returns false when r may not use ep. 403,
// not 401: the server's AUTH_TOKEN may be fine, and 401 is how clients learn
// that it isn't.
func requireUnlocked(w http.ResponseWriter, r *http.Request, ep *db.Endpoint) bool {
	if unlocked(r, ep) {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]any{"error": errProtected, "protected": true})
	return false
}

// lockedView is a protected endpoint as shown without its access key: what a
// client needs to ask for the password and derive the key, nothing more.
func lockedView(ep db.Endpoint) db.Endpoint {
	p := protectionOf(&ep)
	view := map[string]any{"protection": map[string]any{
		"version":    p.Version,
		"salt":       p.Salt,
		"iterations": p.Iterations,
	}}
	ep.Config, _ = json.Marshal(view)
	return ep
}

// sealedRequest is a captured request of a protected endpoint as stored and
// served: Sealed holds the request (headers, body, signature result and so
// on) as JSON, sealed with the endpoint's public key. ForwardResult and
// ResponseInfo are {"sealed": "..."} objects when present.
type sealedRequest struct {
	ID            string          `json:"id"`
	EndpointID    string          `json:"endpoint_id"`
	Size          int             `json:"size"`
	CreatedAt     time.Time       `json:"created_at"`
	Sealed        string          `json:"sealed"`
	ForwardResult json.RawMessage `json:"forward_result,omitempty"`
	ResponseInfo  json.RawMessage `json:"response_info,omitempty"`
}

// sealedView is a stored request of a protected endpoint as served. The
// sealed request is kept in the body column.
func sealedView(req *db.CapturedRequest) sealedRequest {
	return sealedRequest{
		ID:            req.ID,
		EndpointID:    req.EndpointID,
		Size:          req.Size,
		CreatedAt:     req.CreatedAt,
		Sealed:        string(req.Body),
		ForwardResult: req.ForwardResult,
		ResponseInfo:  req.ResponseInfo,
	}
}

// sealer seals what a protected endpoint captures. A nil sealer is an
// endpoint without protection, and passes everything through.
type sealer struct {
	pub *ecdh.PublicKey
}

// sealerFor returns the sealer for cfg, nil when it has no protection.
func sealerFor(cfg config.EndpointConfig) (*sealer, error) {
	p := cfg.Protection
	if p == nil || p.KeyHash == "" {
		return nil, nil
	}
	pub, err := protect.ParsePublicKey(p.PublicKey)
	if err != nil {
		return nil, err
	}
	return &sealer{pub: pub}, nil
}

// json seals v's JSON encoding.
func (s *sealer) json(v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return protect.Seal(s.pub, data)
}

// sealedObject is {"sealed": ...} for v, plus its request_id when given, so
// a client can tell which request a sealed event belongs to.
func (s *sealer) sealedObject(requestID string, v any) (json.RawMessage, error) {
	sealed, err := s.json(v)
	if err != nil {
		return nil, err
	}
	out := map[string]string{"sealed": sealed}
	if requestID != "" {
		out["request_id"] = requestID
	}
	return json.Marshal(out)
}

// storedRequest is what to store for req: req itself without protection, or
// a copy holding only the sealed request otherwise. req must already carry
// its signature result; Size stays the body's real size, for storage budgets.
func (s *sealer) storedRequest(req *db.CapturedRequest) (*db.CapturedRequest, error) {
	if s == nil {
		return req, nil
	}
	sealed, err := s.json(req)
	if err != nil {
		return nil, err
	}
	return &db.CapturedRequest{
		ID:          req.ID,
		EndpointID:  req.EndpointID,
		Method:      "",
		Path:        "",
		Headers:     json.RawMessage(`{}`),
		Body:        []byte(sealed),
		ContentType: "",
		Size:        req.Size,
		CreatedAt:   req.CreatedAt,
	}, nil
}

// requestEvent is the "request" event data for req: req as shown, or, sealed,
// the same shape the API serves.
func (s *sealer) requestEvent(req *db.CapturedRequest) (json.RawMessage, error) {
	if s == nil {
		return json.Marshal(req)
	}
	sealed, err := s.json(req)
	if err != nil {
		return nil, err
	}
	return json.Marshal(sealedRequest{ID: req.ID, EndpointID: req.EndpointID, Size: req.Size, CreatedAt: req.CreatedAt, Sealed: sealed})
}

// errSealing is logged when sealing fails; nothing is stored or sent in the clear instead.
var errSealing = errors.New("can't seal for a protected endpoint")
