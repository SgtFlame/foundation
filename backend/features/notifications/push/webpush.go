// Package push sends notifications to people's browsers with Web Push
// (forge 68l-1, documentation/Notifications.md › Built in forge 68l-1):
// RFC 8030 delivery, RFC 8291 message encryption and RFC 8292 VAPID, with
// the deployment's VAPID key kept as a secret setting (in Vault when the
// server has one). A person's browsers subscribe once for every tenant
// they are in; per-space levels and quiet hours decide what reaches them.
package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// b64 is base64url without padding, as Web Push writes keys and tokens.
var b64 = base64.RawURLEncoding

// decodeB64 reads base64url with or without padding (browsers differ).
func decodeB64(s string) ([]byte, error) {
	return b64.DecodeString(strings.TrimRight(s, "="))
}

// Key is the deployment's VAPID key pair (RFC 8292).
type Key struct {
	priv *ecdsa.PrivateKey
}

// NewKey makes a new VAPID key.
func NewKey() (*Key, error) {
	p, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	return &Key{priv: p}, nil
}

// ParseKey reads a private key as base64url of its 32-byte scalar, the
// form VAPID tools write.
func ParseKey(s string) (*Key, error) {
	raw, err := decodeB64(strings.TrimSpace(s))
	if err != nil {
		return nil, fmt.Errorf("the VAPID key is not base64url: %w", err)
	}
	p, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, fmt.Errorf("the VAPID key is not a P-256 key: %w", err)
	}
	return &Key{priv: p}, nil
}

// Private is the key as ParseKey reads it.
func (k *Key) Private() string {
	raw, _ := k.priv.Bytes()
	return b64.EncodeToString(raw)
}

// Public is the public key as browsers take it (applicationServerKey):
// base64url of the uncompressed point.
func (k *Key) Public() string {
	raw, _ := k.priv.PublicKey.Bytes()
	return b64.EncodeToString(raw)
}

// Subscription is one browser's push subscription, as PushManager gives it
// (PushSubscription.toJSON()).
type Subscription struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

// Check says whether s is a subscription that can be pushed to: an
// absolute address and keys of the right sizes.
func (s Subscription) Check() error {
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("the subscription's endpoint is not an address")
	}
	if pub, err := decodeB64(s.Keys.P256dh); err != nil || len(pub) != 65 {
		return errors.New("the subscription's p256dh key is not a P-256 public key")
	}
	if auth, err := decodeB64(s.Keys.Auth); err != nil || len(auth) != 16 {
		return errors.New("the subscription's auth secret is not 16 bytes")
	}
	return nil
}

// Options are a push's headers (RFC 8030).
type Options struct {
	// TTL is how long the push service keeps it for an offline browser.
	TTL time.Duration
	// Urgency is very-low, low, normal or high.
	Urgency string
	// Topic replaces an earlier push of the same topic not yet delivered.
	Topic string
	// Subject is the VAPID contact: a mailto: or https: address.
	Subject string
}

// ErrGone is a push service's 404 or 410: the subscription has ended and
// must be dropped.
var ErrGone = errors.New("the push subscription has ended")

// StatusError is a push service's refusal other than ErrGone.
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("the push service answered %d: %s", e.Code, e.Body)
}

// Retryable says whether sending again later may work (429 and 5xx).
func (e *StatusError) Retryable() bool { return e.Code == http.StatusTooManyRequests || e.Code >= 500 }

// Send encrypts payload for sub (RFC 8291, aes128gcm) and posts it to the
// subscription's push service with a VAPID authorization (RFC 8292).
func Send(ctx context.Context, client *http.Client, key *Key, sub Subscription, payload []byte, o Options) error {
	if err := sub.Check(); err != nil {
		return err
	}
	body, err := Encrypt(sub, payload)
	if err != nil {
		return err
	}
	auth, err := key.Authorization(sub.Endpoint, o.Subject, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	ttl := o.TTL
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	req.Header.Set("TTL", strconv.Itoa(int(ttl/time.Second)))
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", auth)
	if o.Urgency != "" {
		req.Header.Set("Urgency", o.Urgency)
	}
	if o.Topic != "" {
		req.Header.Set("Topic", o.Topic)
	}
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrGone
	case resp.StatusCode >= 300:
		return &StatusError{Code: resp.StatusCode, Body: strings.TrimSpace(string(text))}
	}
	return nil
}

// Authorization is the VAPID header for a push to endpoint: a JWT signed
// with ES256 for the endpoint's origin, valid 12 hours, and the public key.
func (k *Key) Authorization(endpoint, subject string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "", errors.New("the subscription's endpoint is not an address")
	}
	if subject == "" {
		subject = "mailto:webpush@localhost"
	}
	head := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": subject})
	signing := head + "." + b64.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, k.priv, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signing + "." + b64.EncodeToString(sig) + ", k=" + k.Public(), nil
}

// recordSize is the one record's size: payloads must fit in it.
const recordSize = 4096

// MaxPayload is the most a push may carry.
const MaxPayload = recordSize - 16 - 1 - 1

// Encrypt encrypts payload for sub as one aes128gcm record (RFC 8188,
// keyed as RFC 8291 says).
func Encrypt(sub Subscription, payload []byte) ([]byte, error) {
	if len(payload) > MaxPayload {
		return nil, fmt.Errorf("a push carries at most %d bytes", MaxPayload)
	}
	uaPub, err := decodeB64(sub.Keys.P256dh)
	if err != nil {
		return nil, err
	}
	authSecret, err := decodeB64(sub.Keys.Auth)
	if err != nil {
		return nil, err
	}
	curve := ecdh.P256()
	ua, err := curve.NewPublicKey(uaPub)
	if err != nil {
		return nil, fmt.Errorf("the subscription's p256dh key: %w", err)
	}
	as, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	cek, nonce, err := contentKeys(shared, authSecret, uaPub, as.PublicKey().Bytes(), salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// the last (and only) record: the payload and its delimiter 0x02
	plain := append(append([]byte{}, payload...), 2)
	asPub := as.PublicKey().Bytes()
	head := make([]byte, 0, 16+4+1+len(asPub))
	head = append(head, salt...)
	head = binary.BigEndian.AppendUint32(head, recordSize)
	head = append(head, byte(len(asPub)))
	head = append(head, asPub...)
	return gcm.Seal(head, nonce, plain, nil), nil
}

// contentKeys derive the content key and nonce (RFC 8291 § 3.4).
func contentKeys(shared, authSecret, uaPub, asPub, salt []byte) (cek, nonce []byte, err error) {
	info := append(append([]byte("WebPush: info\x00"), uaPub...), asPub...)
	prkKey := hmacOf(authSecret, shared)
	ikm, err := hkdf.Expand(sha256.New, prkKey, string(info), 32)
	if err != nil {
		return nil, nil, err
	}
	prk := hmacOf(salt, ikm)
	if cek, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16); err != nil {
		return nil, nil, err
	}
	nonce, err = hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	return cek, nonce, err
}

func hmacOf(key, data []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(data)
	return m.Sum(nil)
}

// Decrypt is what a browser does with a push (for tests and the stand-in
// push service): the payload, given the browser's private key and auth
// secret.
func Decrypt(uaPriv *ecdh.PrivateKey, authSecret, body []byte) ([]byte, error) {
	if len(body) < 21 {
		return nil, errors.New("too short for an aes128gcm record")
	}
	salt := body[:16]
	idlen := int(body[20])
	if len(body) < 21+idlen {
		return nil, errors.New("too short for its key id")
	}
	asPub := body[21 : 21+idlen]
	as, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		return nil, err
	}
	shared, err := uaPriv.ECDH(as)
	if err != nil {
		return nil, err
	}
	cek, nonce, err := contentKeys(shared, authSecret, uaPriv.PublicKey().Bytes(), asPub, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		return nil, err
	}
	// strip the padding and the delimiter
	i := len(plain) - 1
	for i >= 0 && plain[i] == 0 {
		i--
	}
	if i < 0 || plain[i] != 2 {
		return nil, errors.New("the record has no last-record delimiter")
	}
	return plain[:i], nil
}

// VerifyAuthorization checks a VAPID header (for tests and the stand-in
// push service): the token's ES256 signature by the key it names, its
// audience and expiry. It gives the public key.
func VerifyAuthorization(header, audience string, now time.Time) (string, error) {
	if !strings.HasPrefix(header, "vapid ") {
		return "", errors.New("not a vapid authorization")
	}
	var t, k string
	for _, part := range strings.Split(strings.TrimPrefix(header, "vapid "), ",") {
		part = strings.TrimSpace(part)
		if v, ok := strings.CutPrefix(part, "t="); ok {
			t = v
		} else if v, ok := strings.CutPrefix(part, "k="); ok {
			k = v
		}
	}
	pubRaw, err := decodeB64(k)
	if err != nil {
		return "", errors.New("the key is not base64url")
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pubRaw)
	if err != nil {
		return "", err
	}
	parts := strings.Split(t, ".")
	if len(parts) != 3 {
		return "", errors.New("the token is not a JWT")
	}
	sig, err := decodeB64(parts[2])
	if err != nil || len(sig) != 64 {
		return "", errors.New("the signature is not 64 bytes")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
	if !ecdsa.Verify(pub, sum[:], r, s) {
		return "", errors.New("the signature does not verify")
	}
	raw, err := decodeB64(parts[1])
	if err != nil {
		return "", err
	}
	var c struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return "", err
	}
	if c.Aud != audience {
		return "", fmt.Errorf("the token is for %q, not %q", c.Aud, audience)
	}
	if c.Exp < now.Unix() || c.Exp > now.Add(24*time.Hour).Unix() {
		return "", errors.New("the token's expiry is not within 24 hours")
	}
	if !strings.HasPrefix(c.Sub, "mailto:") && !strings.HasPrefix(c.Sub, "https:") {
		return "", errors.New("the token's sub is not a mailto: or https: address")
	}
	return k, nil
}
