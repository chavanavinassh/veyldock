package auth

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"sync"
	"time"
)

// PasskeyChallengeStore manages short-lived WebAuthn registration/assertion challenges in memory.
type PasskeyChallengeStore struct {
	mu    sync.Mutex
	items map[string]passkeyChallenge
}

type passkeyChallenge struct {
	Challenge string
	UserID    string
	Purpose   string // "register" | "login" | "mfa"
	ExpiresAt time.Time
}

func NewPasskeyChallengeStore() *PasskeyChallengeStore {
	return &PasskeyChallengeStore{
		items: make(map[string]passkeyChallenge),
	}
}

// CreateChallenge mints a random 32-byte base64url challenge bound to userID & purpose.
func (s *PasskeyChallengeStore) CreateChallenge(userID, purpose string) (challengeID, challengeB64 string, err error) {
	buf := make([]byte, 32)
	if _, err = rand.Read(buf); err != nil {
		return "", "", err
	}
	idBuf := make([]byte, 16)
	_, _ = rand.Read(idBuf)

	challengeB64 = base64.RawURLEncoding.EncodeToString(buf)
	challengeID = base64.RawURLEncoding.EncodeToString(idBuf)

	s.mu.Lock()
	now := time.Now().UTC()
	for k, v := range s.items {
		if now.After(v.ExpiresAt) {
			delete(s.items, k)
		}
	}
	s.items[challengeID] = passkeyChallenge{
		Challenge: challengeB64,
		UserID:    userID,
		Purpose:   purpose,
		ExpiresAt: now.Add(5 * time.Minute),
	}
	s.mu.Unlock()
	return challengeID, challengeB64, nil
}

// ConsumeChallenge validates and deletes challengeID for the expected purpose.
func (s *PasskeyChallengeStore) ConsumeChallenge(challengeID, expectedPurpose string) (string, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.items[challengeID]
	if !ok {
		return "", "", false
	}
	delete(s.items, challengeID)
	if time.Now().UTC().After(c.ExpiresAt) || c.Purpose != expectedPurpose {
		return "", "", false
	}
	return c.Challenge, c.UserID, true
}

// ParsedAttestation contains verified credential material from navigator.credentials.create().
type ParsedAttestation struct {
	CredentialIDB64 string
	Algorithm       int
	PublicKeyPEM    string
	SignCount       uint32
}

type clientDataJSONPayload struct {
	Type      string `json:"type"`
	Challenge string `json:"challenge"`
	Origin    string `json:"origin"`
}

// VerifyPasskeyRegistration verifies navigator.credentials.create() output using pure Go stdlib + CBOR.
func VerifyPasskeyRegistration(
	expectedChallengeB64 string,
	rpID string,
	expectedOriginHost string,
	clientDataB64 string,
	attestationObjB64 string,
) (*ParsedAttestation, error) {
	clientDataRaw, err := decodeB64URL(clientDataB64)
	if err != nil {
		return nil, errors.New("invalid clientDataJSON encoding")
	}
	var cd clientDataJSONPayload
	if err := json.Unmarshal(clientDataRaw, &cd); err != nil {
		return nil, errors.New("malformed clientDataJSON")
	}
	if cd.Type != "webauthn.create" {
		return nil, errors.New("unexpected WebAuthn ceremony type")
	}
	if cd.Challenge != expectedChallengeB64 {
		return nil, errors.New("WebAuthn challenge mismatch")
	}
	if err := validateOriginHost(cd.Origin, expectedOriginHost); err != nil {
		return nil, err
	}

	attRaw, err := decodeB64URL(attestationObjB64)
	if err != nil {
		return nil, errors.New("invalid attestationObject encoding")
	}
	root, _, err := parseCBOR(attRaw, 0)
	if err != nil {
		return nil, fmt.Errorf("parse attestationObject CBOR: %w", err)
	}
	attMap, ok := root.(map[any]any)
	if !ok {
		return nil, errors.New("attestationObject is not a CBOR map")
	}
	authData, ok := attMap["authData"].([]byte)
	if !ok || len(authData) < 55 {
		return nil, errors.New("missing or truncated authData")
	}

	if err := verifyRPIDHashAndFlags(authData, rpID); err != nil {
		return nil, err
	}
	flags := authData[32]
	if flags&0x40 == 0 {
		return nil, errors.New("authenticator did not include attested credential data")
	}
	signCount := binary.BigEndian.Uint32(authData[33:37])

	// Attested credential data starts at byte 37: aaguid[16] + credIdLen[2] + credId + COSE key
	credLen := int(binary.BigEndian.Uint16(authData[53:55]))
	if credLen <= 0 || 55+credLen >= len(authData) {
		return nil, errors.New("invalid credentialId length")
	}
	credID := authData[55 : 55+credLen]
	coseBytes := authData[55+credLen:]

	coseVal, _, err := parseCBOR(coseBytes, 0)
	if err != nil {
		return nil, fmt.Errorf("parse COSE public key: %w", err)
	}
	coseMap, ok := coseVal.(map[any]any)
	if !ok {
		return nil, errors.New("COSE key is not a map")
	}

	alg, pubKeyPEM, err := coseMapToPublicKeyPEM(coseMap)
	if err != nil {
		return nil, err
	}

	return &ParsedAttestation{
		CredentialIDB64: base64.RawURLEncoding.EncodeToString(credID),
		Algorithm:       alg,
		PublicKeyPEM:    pubKeyPEM,
		SignCount:       signCount,
	}, nil
}

// VerifyPasskeyAssertion validates navigator.credentials.get() signature against stored publicKeyPEM.
func VerifyPasskeyAssertion(
	expectedChallengeB64 string,
	rpID string,
	expectedOriginHost string,
	publicKeyPEM string,
	prevSignCount uint32,
	clientDataB64 string,
	authDataB64 string,
	signatureB64 string,
) (newSignCount uint32, err error) {
	clientDataRaw, err := decodeB64URL(clientDataB64)
	if err != nil {
		return 0, errors.New("invalid clientDataJSON encoding")
	}
	var cd clientDataJSONPayload
	if err := json.Unmarshal(clientDataRaw, &cd); err != nil {
		return 0, errors.New("malformed clientDataJSON")
	}
	if cd.Type != "webauthn.get" {
		return 0, errors.New("unexpected WebAuthn ceremony type")
	}
	if cd.Challenge != expectedChallengeB64 {
		return 0, errors.New("WebAuthn challenge mismatch")
	}
	if err := validateOriginHost(cd.Origin, expectedOriginHost); err != nil {
		return 0, err
	}

	authData, err := decodeB64URL(authDataB64)
	if err != nil || len(authData) < 37 {
		return 0, errors.New("invalid authenticatorData")
	}
	if err := verifyRPIDHashAndFlags(authData, rpID); err != nil {
		return 0, err
	}

	signCount := binary.BigEndian.Uint32(authData[33:37])
	if signCount > 0 && prevSignCount > 0 && signCount <= prevSignCount {
		return 0, errors.New("passkey signature counter replay detected")
	}

	sigBytes, err := decodeB64URL(signatureB64)
	if err != nil {
		return 0, errors.New("invalid signature encoding")
	}

	clientHash := sha256.Sum256(clientDataRaw)
	signedPayload := make([]byte, len(authData)+len(clientHash))
	copy(signedPayload, authData)
	copy(signedPayload[len(authData):], clientHash[:])
	digest := sha256.Sum256(signedPayload)

	block, _ := pem.Decode([]byte(publicKeyPEM))
	if block == nil {
		return 0, errors.New("stored passkey public key corrupt")
	}
	pubAny, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return 0, fmt.Errorf("parse stored passkey: %w", err)
	}

	switch k := pubAny.(type) {
	case *ecdsa.PublicKey:
		if !ecdsa.VerifyASN1(k, digest[:], sigBytes) {
			return 0, errors.New("passkey ECDSA signature verification failed")
		}
	case *rsa.PublicKey:
		if err := rsa.VerifyPKCS1v15(k, crypto.SHA256, digest[:], sigBytes); err != nil {
			return 0, errors.New("passkey RSA signature verification failed")
		}
	default:
		return 0, errors.New("unsupported passkey public key type")
	}
	return signCount, nil
}

func verifyRPIDHashAndFlags(authData []byte, rpID string) error {
	expectedHash := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(rpID))))
	if !bytesEqualConst(authData[:32], expectedHash[:]) {
		return errors.New("WebAuthn RP ID hash mismatch")
	}
	flags := authData[32]
	if flags&0x01 == 0 {
		return errors.New("WebAuthn user-present check failed")
	}
	return nil
}

func validateOriginHost(originStr, expectedHost string) error {
	u, err := url.Parse(strings.TrimSpace(originStr))
	if err != nil {
		return errors.New("malformed clientDataJSON origin")
	}
	if u.Scheme != "https" && u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" {
		return errors.New("WebAuthn requires HTTPS or localhost origin")
	}
	if expectedHost != "" {
		expHostOnly := strings.Split(expectedHost, ":")[0]
		if !strings.EqualFold(u.Hostname(), expHostOnly) && u.Hostname() != "localhost" && expHostOnly != "localhost" {
			return errors.New("WebAuthn origin mismatch")
		}
	}
	return nil
}

func coseMapToPublicKeyPEM(m map[any]any) (int, string, error) {
	kty, _ := toInt64(m[int64(1)])
	alg, _ := toInt64(m[int64(3)])

	switch kty {
	case 2: // EC2
		crv, _ := toInt64(m[int64(-1)])
		if crv != 1 {
			return 0, "", fmt.Errorf("unsupported EC curve %d (P-256 supported)", crv)
		}
		xBytes, okX := m[int64(-2)].([]byte)
		yBytes, okY := m[int64(-3)].([]byte)
		if !okX || !okY || len(xBytes) == 0 || len(yBytes) == 0 {
			return 0, "", errors.New("missing EC2 P-256 coordinates")
		}
		pub := &ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(xBytes),
			Y:     new(big.Int).SetBytes(yBytes),
		}
		if !pub.Curve.IsOnCurve(pub.X, pub.Y) {
			return 0, "", errors.New("EC2 point is not on P-256 curve")
		}
		der, err := x509.MarshalPKIXPublicKey(pub)
		if err != nil {
			return 0, "", err
		}
		return int(alg), string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), nil

	case 3: // RSA
		nBytes, okN := m[int64(-1)].([]byte)
		eBytes, okE := m[int64(-2)].([]byte)
		if !okN || !okE || len(nBytes) == 0 || len(eBytes) == 0 {
			return 0, "", errors.New("missing RSA modulus or exponent")
		}
		eVal := 0
		for _, b := range eBytes {
			eVal = (eVal << 8) | int(b)
		}
		pub := &rsa.PublicKey{
			N: new(big.Int).SetBytes(nBytes),
			E: eVal,
		}
		der, err := x509.MarshalPKIXPublicKey(pub)
		if err != nil {
			return 0, "", err
		}
		return int(alg), string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), nil

	default:
		return 0, "", fmt.Errorf("unsupported COSE key type %d", kty)
	}
}

// ── Minimal Strict CBOR Decoder (RFC 8949 subset for WebAuthn) ────────────────

func parseCBOR(data []byte, pos int) (any, int, error) {
	if pos >= len(data) {
		return nil, pos, errors.New("unexpected end of CBOR data")
	}
	ib := data[pos]
	pos++
	major := ib >> 5
	info := ib & 0x1f

	readLen := func() (uint64, int, error) {
		switch {
		case info < 24:
			return uint64(info), pos, nil
		case info == 24:
			if pos+1 > len(data) {
				return 0, pos, errors.New("truncated cbor uint8")
			}
			return uint64(data[pos]), pos + 1, nil
		case info == 25:
			if pos+2 > len(data) {
				return 0, pos, errors.New("truncated cbor uint16")
			}
			return uint64(binary.BigEndian.Uint16(data[pos : pos+2])), pos + 2, nil
		case info == 26:
			if pos+4 > len(data) {
				return 0, pos, errors.New("truncated cbor uint32")
			}
			return uint64(binary.BigEndian.Uint32(data[pos : pos+4])), pos + 4, nil
		case info == 27:
			if pos+8 > len(data) {
				return 0, pos, errors.New("truncated cbor uint64")
			}
			return binary.BigEndian.Uint64(data[pos : pos+8]), pos + 8, nil
		default:
			return 0, pos, fmt.Errorf("unsupported cbor additional info %d", info)
		}
	}

	val, nextPos, err := readLen()
	if err != nil {
		return nil, pos, err
	}
	pos = nextPos

	switch major {
	case 0: // unsigned int
		return int64(val), pos, nil
	case 1: // negative int (-1 - val)
		return int64(-1) - int64(val), pos, nil
	case 2: // byte string
		n := int(val)
		if n < 0 || pos+n > len(data) {
			return nil, pos, errors.New("truncated cbor byte string")
		}
		b := make([]byte, n)
		copy(b, data[pos:pos+n])
		return b, pos + n, nil
	case 3: // text string
		n := int(val)
		if n < 0 || pos+n > len(data) {
			return nil, pos, errors.New("truncated cbor text string")
		}
		return string(data[pos : pos+n]), pos + n, nil
	case 4: // array
		n := int(val)
		if n < 0 || n > 4096 {
			return nil, pos, errors.New("invalid cbor array size")
		}
		arr := make([]any, 0, n)
		for i := 0; i < n; i++ {
			elem, p2, err := parseCBOR(data, pos)
			if err != nil {
				return nil, pos, err
			}
			pos = p2
			arr = append(arr, elem)
		}
		return arr, pos, nil
	case 5: // map
		n := int(val)
		if n < 0 || n > 4096 {
			return nil, pos, errors.New("invalid cbor map size")
		}
		mp := make(map[any]any, n)
		for i := 0; i < n; i++ {
			k, p2, err := parseCBOR(data, pos)
			if err != nil {
				return nil, pos, err
			}
			v, p3, err := parseCBOR(data, p2)
			if err != nil {
				return nil, p2, err
			}
			pos = p3
			mp[k] = v
		}
		return mp, pos, nil
	case 7: // simple / bool / null
		switch info {
		case 20:
			return false, pos, nil
		case 21:
			return true, pos, nil
		case 22, 23:
			return nil, pos, nil
		default:
			return int64(info), pos, nil
		}
	default:
		return nil, pos, fmt.Errorf("unsupported cbor major type %d", major)
	}
}

func decodeB64URL(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimRight(s, "=")
	return base64.RawURLEncoding.DecodeString(s)
}

func toInt64(v any) (int64, bool) {
	n, ok := v.(int64)
	return n, ok
}

func bytesEqualConst(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	var diff byte
	for i := range a {
		diff |= a[i] ^ b[i]
	}
	return diff == 0
}
