package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// A token is one action on one target, signed, short-lived and usable once:
// base64url( {"a","t","n","e"} ) "." base64url( HMAC-SHA256 of the first part ).
// Anyone who sees a token can only do that one thing, once, for 30 minutes.
type claim struct {
	Action string `json:"a"` // restart, cordon, uncordon, silence
	Target string `json:"t"` // namespace/deployment, a node, alertname[/namespace]
	Nonce  string `json:"n"`
	Exp    int64  `json:"e"`
}

const tokenTTL = 30 * time.Minute

var b64 = base64.RawURLEncoding

func newNonce() string {
	b := make([]byte, 9)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func sign(key []byte, c claim) string {
	body, _ := json.Marshal(c)
	p := b64.EncodeToString(body)
	m := hmac.New(sha256.New, key)
	m.Write([]byte(p))
	return p + "." + b64.EncodeToString(m.Sum(nil))
}

func verify(key []byte, tok string, now time.Time) (claim, error) {
	var c claim
	p, sig, ok := strings.Cut(tok, ".")
	if !ok {
		return c, errors.New("malformed token")
	}
	got, err := b64.DecodeString(sig)
	if err != nil {
		return c, errors.New("malformed token")
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(p))
	if !hmac.Equal(got, m.Sum(nil)) {
		return c, errors.New("bad signature")
	}
	body, err := b64.DecodeString(p)
	if err != nil || json.Unmarshal(body, &c) != nil {
		return c, errors.New("malformed token")
	}
	if now.Unix() > c.Exp {
		return c, errors.New("expired")
	}
	return c, nil
}
