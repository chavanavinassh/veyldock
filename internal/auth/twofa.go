package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

const totpPeriodSeconds = 30

// GenerateTOTPSecret generates a 20-byte random base32 secret compatible with Authenticator apps.
func GenerateTOTPSecret() (string, error) {
	buf := make([]byte, 20)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf), nil
}

// BuildOtpAuthURI builds a standard otpauth://totp/ URI for QR code scanning.
func BuildOtpAuthURI(issuer, username, secret string) string {
	if strings.TrimSpace(issuer) == "" {
		issuer = "VeylDock"
	}
	label := url.PathEscape(issuer) + ":" + url.PathEscape(username)
	q := url.Values{}
	q.Set("secret", strings.ToUpper(strings.TrimSpace(secret)))
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return fmt.Sprintf("otpauth://totp/%s?%s", label, q.Encode())
}

// VerifyTOTPCode validates a 6-digit RFC 6238 TOTP code allowing ±1 time step (30s drift).
func VerifyTOTPCode(secret, code string, now time.Time) bool {
	cleanCode := stripCodeChars(code)
	if len(cleanCode) != 6 {
		return false
	}
	normSecret := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(normSecret)
	if err != nil {
		// Try standard padded base32 fallback
		key, err = base32.StdEncoding.DecodeString(normSecret)
		if err != nil || len(key) == 0 {
			return false
		}
	}

	counter := now.UTC().Unix() / totpPeriodSeconds
	for offset := int64(-1); offset <= 1; offset++ {
		expected := hotpCode(key, uint64(counter+offset))
		if subtle.ConstantTimeCompare([]byte(cleanCode), []byte(expected)) == 1 {
			return true
		}
	}
	return false
}

func hotpCode(key []byte, counter uint64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	bin := (int(sum[off])&0x7f)<<24 |
		(int(sum[off+1])&0xff)<<16 |
		(int(sum[off+2])&0xff)<<8 |
		(int(sum[off+3]) & 0xff)
	return fmt.Sprintf("%06d", bin%1000000)
}

// GenerateRecoveryCodes returns count human-readable backup codes plus their SHA-256 hex hashes.
func GenerateRecoveryCodes(count int) (plain []string, hashes []string, err error) {
	if count <= 0 {
		count = 8
	}
	const charset = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	plain = make([]string, 0, count)
	hashes = make([]string, 0, count)
	buf := make([]byte, 8)
	for i := 0; i < count; i++ {
		if _, rErr := rand.Read(buf); rErr != nil {
			return nil, nil, rErr
		}
		var sb strings.Builder
		for j, b := range buf {
			if j == 4 {
				sb.WriteByte('-')
			}
			sb.WriteByte(charset[int(b)%len(charset)])
		}
		code := sb.String()
		plain = append(plain, code)
		hashes = append(hashes, HashSecretToken(normalizeRecoveryCode(code)))
	}
	return plain, hashes, nil
}

// ConsumeRecoveryCode checks code against stored SHA-256 hashes and returns remaining hashes on match.
func ConsumeRecoveryCode(code string, hashes []string) (matched bool, remaining []string) {
	norm := normalizeRecoveryCode(code)
	if norm == "" {
		return false, hashes
	}
	targetHash := HashSecretToken(norm)
	remaining = make([]string, 0, len(hashes))
	for _, h := range hashes {
		if !matched && subtle.ConstantTimeCompare([]byte(h), []byte(targetHash)) == 1 {
			matched = true
			continue
		}
		remaining = append(remaining, h)
	}
	return matched, remaining
}

// GenerateURLToken returns a high-entropy URL-safe random token and its SHA-256 hash.
func GenerateURLToken(prefix string) (rawToken, tokenPrefix, tokenHash string, err error) {
	buf := make([]byte, 24)
	if _, err = rand.Read(buf); err != nil {
		return "", "", "", err
	}
	rawToken = prefix + base64.RawURLEncoding.EncodeToString(buf)
	if len(rawToken) >= 12 {
		tokenPrefix = rawToken[:12]
	} else {
		tokenPrefix = rawToken
	}
	tokenHash = HashSecretToken(rawToken)
	return rawToken, tokenPrefix, tokenHash, nil
}

// HashSecretToken returns lowercase hex SHA-256 digest of token.
func HashSecretToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

type mfaPendingPayload struct {
	UID string `json:"uid"`
	Ver int    `json:"ver"`
	Exp int64  `json:"exp"`
}

// IssueMFAToken issues a 5-minute HMAC-signed MFA challenge token after password auth succeeds.
func (m *Manager) IssueMFAToken(userID string, tokenVer int) (string, error) {
	p := mfaPendingPayload{
		UID: userID,
		Ver: tokenVer,
		Exp: time.Now().UTC().Add(5 * time.Minute).Unix(),
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding.EncodeToString(raw)
	return enc + "." + m.sign("mfa:"+enc), nil
}

// VerifyMFAToken validates a pending MFA token and returns its bound userID and token version.
func (m *Manager) VerifyMFAToken(token string) (string, int, error) {
	parts := strings.SplitN(strings.TrimSpace(token), ".", 2)
	if len(parts) != 2 {
		return "", 0, errors.New("invalid MFA token format")
	}
	if !hmac.Equal([]byte(m.sign("mfa:"+parts[0])), []byte(parts[1])) {
		return "", 0, errors.New("invalid MFA token signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", 0, errors.New("malformed MFA token")
	}
	var p mfaPendingPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", 0, errors.New("corrupted MFA token")
	}
	if time.Now().UTC().Unix() > p.Exp {
		return "", 0, errors.New("2FA challenge expired — please sign in again")
	}
	return p.UID, p.Ver, nil
}

func stripCodeChars(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func normalizeRecoveryCode(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, " ", "")
	return s
}
