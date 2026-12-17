package protect

import (
	"encoding/base64"
	"errors"
	"testing"
)

func TestSetupSealOpen(t *testing.T) {
	setup, err := NewSetup("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ParsePublicKey(setup.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := Seal(pub, []byte(`{"body":"secret"}`))
	if err != nil {
		t.Fatal(err)
	}

	keys, err := DeriveKeys("correct horse battery staple", setup.Salt, setup.Iterations)
	if err != nil {
		t.Fatal(err)
	}
	if keys.AccessHex() != setup.AccessKey {
		t.Fatalf("access key from password = %s, setup said %s", keys.AccessHex(), setup.AccessKey)
	}
	priv, err := Unwrap(keys, setup.WrappedKey)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := Open(priv, sealed)
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != `{"body":"secret"}` {
		t.Fatalf("opened %q", plain)
	}

	// Each seal uses a fresh key: the same plaintext never seals the same way.
	again, _ := Seal(pub, []byte(`{"body":"secret"}`))
	if again == sealed {
		t.Fatal("two seals of the same value are identical")
	}
}

func TestWrongPassword(t *testing.T) {
	setup, err := NewSetup("right")
	if err != nil {
		t.Fatal(err)
	}
	keys, err := DeriveKeys("wrong", setup.Salt, setup.Iterations)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Unwrap(keys, setup.WrappedKey); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("Unwrap with the wrong password: %v, want ErrWrongPassword", err)
	}
	hash, _ := HashAccessKey(setup.AccessKey)
	if CheckAccessKey(keys.AccessHex(), hash) {
		t.Fatal("wrong password's access key was accepted")
	}
	if !CheckAccessKey(setup.AccessKey, hash) {
		t.Fatal("right access key was refused")
	}
}

func TestOpenRejectsTampering(t *testing.T) {
	setup, _ := NewSetup("pw")
	pub, _ := ParsePublicKey(setup.PublicKey)
	keys, _ := DeriveKeys("pw", setup.Salt, setup.Iterations)
	priv, _ := Unwrap(keys, setup.WrappedKey)

	sealed, _ := Seal(pub, []byte("hello"))
	raw, _ := base64.StdEncoding.DecodeString(sealed)
	raw[len(raw)-1] ^= 1
	if _, err := Open(priv, base64.StdEncoding.EncodeToString(raw)); err == nil {
		t.Fatal("opened a tampered value")
	}

	other, _ := NewSetup("pw")
	otherKeys, _ := DeriveKeys("pw", other.Salt, other.Iterations)
	otherPriv, _ := Unwrap(otherKeys, other.WrappedKey)
	if _, err := Open(otherPriv, sealed); err == nil {
		t.Fatal("another endpoint's key opened the value")
	}
}

func TestValidation(t *testing.T) {
	if _, err := ParsePublicKey("bm90IGEga2V5"); err == nil {
		t.Error("ParsePublicKey accepted a short value")
	}
	if _, err := DeriveKeys("pw", "c2hvcnQ=", DefaultIterations); err == nil {
		t.Error("DeriveKeys accepted a short salt")
	}
	salt := base64.StdEncoding.EncodeToString(make([]byte, 16))
	if _, err := DeriveKeys("pw", salt, 1000); err == nil {
		t.Error("DeriveKeys accepted too few iterations")
	}
	if CheckAccessKey("", "") {
		t.Error("an empty key matched an empty hash")
	}
}
