// Package oauth implements a small, self-contained OAuth 2.1 authorization
// server for the HTTP MCP transport. It uses only the standard library and
// issues stateless HMAC-SHA256 signed compact JWTs (header.payload.signature).
package oauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// MinSigningKeyBytes is the minimum accepted HMAC signing key length.
const MinSigningKeyBytes = 32

// Token type values stored in the "type" claim.
const (
	TypeClient  = "client"
	TypeRequest = "request"
	TypeCode    = "code"
	TypeAccess  = "access"
	TypeRefresh = "refresh"
)

// Claims is the payload of all tokens issued and verified by this package.
// The "type" claim distinguishes token kinds so one token can never be used
// as another (for example a refresh token cannot be used as an access token).
type Claims struct {
	Iss                 string   `json:"iss,omitempty"`
	Aud                 string   `json:"aud,omitempty"`
	Sub                 string   `json:"sub,omitempty"`
	Exp                 int64    `json:"exp,omitempty"`
	Iat                 int64    `json:"iat,omitempty"`
	Jti                 string   `json:"jti,omitempty"`
	Type                string   `json:"type,omitempty"`
	ClientID            string   `json:"client_id,omitempty"`
	RedirectURI         string   `json:"redirect_uri,omitempty"`
	RedirectURIs        []string `json:"redirect_uris,omitempty"`
	ClientName          string   `json:"client_name,omitempty"`
	Scope               string   `json:"scope,omitempty"`
	State               string   `json:"state,omitempty"`
	Resource            string   `json:"resource,omitempty"`
	ResponseType        string   `json:"response_type,omitempty"`
	CodeChallenge       string   `json:"code_challenge,omitempty"`
	CodeChallengeMethod string   `json:"code_challenge_method,omitempty"`
	Nonce               string   `json:"nonce,omitempty"`
}

// Signer signs and verifies HS256 compact JWTs.
type Signer struct {
	key []byte
	now func() time.Time
}

// NewSigner constructs a signer from an HMAC-SHA256 secret of at least
// MinSigningKeyBytes bytes.
func NewSigner(key []byte) (*Signer, error) {
	return NewSignerWithClock(key, time.Now)
}

// NewSignerWithClock is like NewSigner but uses now for expiration checks.
func NewSignerWithClock(key []byte, now func() time.Time) (*Signer, error) {
	if len(key) < MinSigningKeyBytes {
		return nil, fmt.Errorf("OAuth signing key must be at least %d bytes", MinSigningKeyBytes)
	}
	if now == nil {
		now = time.Now
	}
	k := make([]byte, len(key))
	copy(k, key)
	return &Signer{key: k, now: now}, nil
}

// Now returns the signer's current time.
func (s *Signer) Now() time.Time { return s.now() }

// Sign encodes claims as a compact HS256 JWT.
func (s *Signer) Sign(c Claims) (string, error) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payloadBytes, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(payloadBytes)
	input := header + "." + payload
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(input))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return input + "." + sig, nil
}

var (
	errMalformedToken = errors.New("malformed token")
	errBadAlgorithm   = errors.New("unsupported token algorithm")
	errBadSignature   = errors.New("invalid token signature")
)

// Verify checks the token format, algorithm, signature, expiration, issue
// time, and presence of a type claim. It does not check issuer, audience, or
// token type semantics; callers do that per token kind.
func (s *Signer) Verify(token string) (*Claims, error) {
	if token == "" || len(token) > 64*1024 {
		return nil, errMalformedToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return nil, errMalformedToken
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errMalformedToken
	}
	var header struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
	}
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, errMalformedToken
	}
	if header.Alg != "HS256" {
		return nil, errBadAlgorithm
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errMalformedToken
	}
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(sigBytes, mac.Sum(nil)) {
		return nil, errBadSignature
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errMalformedToken
	}
	var claims Claims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, errMalformedToken
	}
	now := s.now().Unix()
	if claims.Type == "" {
		return nil, errors.New("token missing type")
	}
	if claims.Exp <= 0 || now >= claims.Exp {
		return nil, errors.New("token expired")
	}
	if claims.Iat <= 0 {
		return nil, errors.New("token missing iat")
	}
	if claims.Iat > now+60 {
		return nil, errors.New("token issued in the future")
	}
	return &claims, nil
}
