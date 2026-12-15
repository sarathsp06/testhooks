// Package protect locks an endpoint's captured requests with a password.
//
// When a protected endpoint is created, the client (the browser, or the CLI)
// makes a P-256 key pair. The server gets the public key and seals every
// request it captures with it, so it can lock data but never unlock it. The
// private key is wrapped with a key derived from the password and stored
// beside it; only someone who knows the password can unwrap it and open the
// sealed requests. The server never sees the password or the private key.
//
// The same password also derives an access key the client sends with every
// API call and WebSocket connection for the endpoint. The server keeps only
// its SHA-256 hash, and without it refuses to show or change the endpoint, so
// knowing the URL is no longer enough to redirect its traffic or download its
// (sealed) requests.
//
// # Formats
//
// Everything here is reproducible with WebCrypto (see web/src/lib/protect.ts).
//
//   - Password keys: PBKDF2-HMAC-SHA256(password, salt, iterations) gives 64
//     bytes. The first 32 are the AES-256-GCM key that wraps the private key,
//     the last 32 the access key (sent hex-encoded).
//   - Wrapped key: base64(nonce(12) || AES-256-GCM(wrap key, PKCS#8 private key)).
//   - Sealed data: base64(0x01 || ephemeral public key (65, uncompressed) ||
//     nonce(12) || AES-256-GCM(k, plaintext)), where k is HKDF-SHA256 of the
//     ECDH shared secret with no salt and info "testhooks sealed v1" ||
//     ephemeral public key || recipient public key.
package protect

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
)

const (
	// Version is the format version stored with a protected endpoint.
	Version = 1
	// DefaultIterations is the PBKDF2 work factor for new endpoints.
	DefaultIterations = 600_000
	// MinIterations is the lowest work factor the server accepts.
	MinIterations = 100_000
	// MaxIterations keeps a client from making unlocking unbearably slow.
	MaxIterations = 10_000_000

	// Header carries the hex access key on API calls.
	Header = "X-Testhooks-Key"
	// WSProtocolPrefix carries the access key on a WebSocket, which can't
	// set headers: the client offers the subprotocol "key.<hex access key>".
	WSProtocolPrefix = "key."

	sealVersion byte = 0x01
	saltSize         = 16
	keySize          = 32
	pubKeySize       = 65
	nonceSize        = 12
	sealInfo         = "testhooks sealed v1"
)

// ErrWrongPassword is returned when a password doesn't unwrap the private key.
var ErrWrongPassword = errors.New("protect: wrong password")

// Keys are what a password derives for one endpoint.
type Keys struct {
	Wrap   []byte // unwraps the private key
	Access []byte // proves the password to the server
}

// AccessHex is the access key as sent in the Header.
func (k Keys) AccessHex() string { return hex.EncodeToString(k.Access) }

// DeriveKeys derives the wrap and access keys for password with the
// endpoint's salt (base64) and iteration count.
func DeriveKeys(password, salt string, iterations int) (Keys, error) {
	s, err := base64.StdEncoding.DecodeString(salt)
	if err != nil || len(s) < saltSize {
		return Keys{}, errors.New("protect: salt must be at least 16 bytes of base64")
	}
	if iterations < MinIterations || iterations > MaxIterations {
		return Keys{}, fmt.Errorf("protect: iterations must be between %d and %d", MinIterations, MaxIterations)
	}
	out, err := pbkdf2.Key(sha256.New, password, s, iterations, 2*keySize)
	if err != nil {
		return Keys{}, fmt.Errorf("protect: derive keys: %w", err)
	}
	return Keys{Wrap: out[:keySize], Access: out[keySize:]}, nil
}

// Setup is what a client sends to create a protected endpoint.
type Setup struct {
	PublicKey  string // base64 uncompressed P-256 point
	Salt       string // base64
	Iterations int
	WrappedKey string // base64
	AccessKey  string // hex
}

// NewSetup makes a key pair and locks it with password, as the browser does
// when it creates a protected endpoint.
func NewSetup(password string) (Setup, error) {
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return Setup{}, fmt.Errorf("protect: generate key: %w", err)
	}
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return Setup{}, err
	}
	saltB64 := base64.StdEncoding.EncodeToString(salt)
	keys, err := DeriveKeys(password, saltB64, DefaultIterations)
	if err != nil {
		return Setup{}, err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return Setup{}, fmt.Errorf("protect: encode key: %w", err)
	}
	wrapped, err := seal(keys.Wrap, pkcs8, nil)
	if err != nil {
		return Setup{}, err
	}
	return Setup{
		PublicKey:  base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
		Salt:       saltB64,
		Iterations: DefaultIterations,
		WrappedKey: base64.StdEncoding.EncodeToString(wrapped),
		AccessKey:  keys.AccessHex(),
	}, nil
}

// Unwrap opens the wrapped private key (base64) with the wrap key.
func Unwrap(keys Keys, wrappedKey string) (*ecdh.PrivateKey, error) {
	wrapped, err := base64.StdEncoding.DecodeString(wrappedKey)
	if err != nil {
		return nil, errors.New("protect: wrapped key is not base64")
	}
	pkcs8, err := open(keys.Wrap, wrapped, nil)
	if err != nil {
		return nil, ErrWrongPassword
	}
	parsed, err := x509.ParsePKCS8PrivateKey(pkcs8)
	if err != nil {
		return nil, fmt.Errorf("protect: parse private key: %w", err)
	}
	switch k := parsed.(type) {
	case *ecdh.PrivateKey:
		return k, nil
	case interface {
		ECDH() (*ecdh.PrivateKey, error)
	}:
		return k.ECDH()
	default:
		return nil, fmt.Errorf("protect: private key is %T, want P-256", parsed)
	}
}

// ParsePublicKey decodes a base64 uncompressed P-256 public key.
func ParsePublicKey(b64 string) (*ecdh.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) != pubKeySize {
		return nil, errors.New("protect: public_key must be a base64 uncompressed P-256 point (65 bytes)")
	}
	pub, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, fmt.Errorf("protect: public_key: %w", err)
	}
	return pub, nil
}

// Seal encrypts plaintext so only the holder of pub's private key can read
// it, and returns it base64-encoded.
func Seal(pub *ecdh.PublicKey, plaintext []byte) (string, error) {
	eph, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return "", fmt.Errorf("protect: generate ephemeral key: %w", err)
	}
	ephPub := eph.PublicKey().Bytes()
	key, err := sealKey(eph, pub, ephPub, pub.Bytes())
	if err != nil {
		return "", err
	}
	body, err := seal(key, plaintext, nil)
	if err != nil {
		return "", err
	}
	out := make([]byte, 0, 1+len(ephPub)+len(body))
	out = append(out, sealVersion)
	out = append(out, ephPub...)
	out = append(out, body...)
	return base64.StdEncoding.EncodeToString(out), nil
}

// Open decrypts a value from Seal with the recipient's private key.
func Open(priv *ecdh.PrivateKey, sealed string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return nil, errors.New("protect: sealed value is not base64")
	}
	if len(raw) < 1+pubKeySize+nonceSize+16 || raw[0] != sealVersion {
		return nil, errors.New("protect: not a sealed value")
	}
	ephPub, err := ecdh.P256().NewPublicKey(raw[1 : 1+pubKeySize])
	if err != nil {
		return nil, fmt.Errorf("protect: ephemeral key: %w", err)
	}
	key, err := sealKey(priv, ephPub, raw[1:1+pubKeySize], priv.PublicKey().Bytes())
	if err != nil {
		return nil, err
	}
	plain, err := open(key, raw[1+pubKeySize:], nil)
	if err != nil {
		return nil, errors.New("protect: sealed value doesn't open with this key")
	}
	return plain, nil
}

// sealKey derives the AES key for one sealed value from an ECDH exchange
// between own and peer, bound to both public keys.
func sealKey(own *ecdh.PrivateKey, peer *ecdh.PublicKey, ephPub, recipient []byte) ([]byte, error) {
	shared, err := own.ECDH(peer)
	if err != nil {
		return nil, fmt.Errorf("protect: key agreement: %w", err)
	}
	info := make([]byte, 0, len(sealInfo)+2*pubKeySize)
	info = append(info, sealInfo...)
	info = append(info, ephPub...)
	info = append(info, recipient...)
	return hkdf.Key(sha256.New, shared, nil, string(info), keySize)
}

// HashAccessKey returns the stored form of a hex access key.
func HashAccessKey(accessHex string) (string, error) {
	raw, err := hex.DecodeString(accessHex)
	if err != nil || len(raw) != keySize {
		return "", errors.New("protect: access key must be 64 hex characters")
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// CheckAccessKey reports whether accessHex hashes to hash.
func CheckAccessKey(accessHex, hash string) bool {
	got, err := HashAccessKey(accessHex)
	if err != nil || hash == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(hash)) == 1
}

// ValidSalt reports whether salt is base64 of at least 16 bytes.
func ValidSalt(salt string) bool {
	s, err := base64.StdEncoding.DecodeString(salt)
	return err == nil && len(s) >= saltSize
}

// ValidWrappedKey reports whether wrapped is base64 long enough to hold a
// nonce, a key and a tag.
func ValidWrappedKey(wrapped string) bool {
	w, err := base64.StdEncoding.DecodeString(wrapped)
	return err == nil && len(w) > nonceSize+16+keySize
}

func seal(key, plaintext, ad []byte) ([]byte, error) {
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plaintext, ad), nil
}

func open(key, data, ad []byte) ([]byte, error) {
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(data) < nonceSize+aead.Overhead() {
		return nil, errors.New("protect: ciphertext too short")
	}
	return aead.Open(nil, data[:nonceSize], data[nonceSize:], ad)
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
