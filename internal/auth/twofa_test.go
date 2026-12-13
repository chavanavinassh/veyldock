package auth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"encoding/base32"
)

func TestTOTP_SetupVerifyAndDrift(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatalf("GenerateTOTPSecret: %v", err)
	}
	if len(secret) < 20 {
		t.Fatalf("unexpected short secret: %q", secret)
	}

	uri := BuildOtpAuthURI("VeylDock", "alice", secret)
	if !strings.HasPrefix(uri, "otpauth://totp/VeylDock:alice?") || !strings.Contains(uri, "secret="+secret) {
		t.Fatalf("unexpected otpauth URI: %s", uri)
	}

	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatalf("decode base32: %v", err)
	}

	now := time.Unix(1760000100, 0).UTC()
	step := now.Unix() / totpPeriodSeconds

	if code := hotpCode(key, uint64(step)); !VerifyTOTPCode(secret, code, now) {
		t.Fatal("expected exact TOTP step to verify")
	}
	if prev := hotpCode(key, uint64(step-1)); !VerifyTOTPCode(secret, prev, now) {
		t.Fatal("expected -1 drift step to verify")
	}
	if next := hotpCode(key, uint64(step+1)); !VerifyTOTPCode(secret, next, now) {
		t.Fatal("expected +1 drift step to verify")
	}
	if far := hotpCode(key, uint64(step+3)); VerifyTOTPCode(secret, far, now) {
		t.Fatal("expected +3 drift step to be rejected")
	}
	if VerifyTOTPCode(secret, "00000", now) {
		t.Fatal("expected invalid length code to fail")
	}
}

func TestRecoveryCodes_GenerateAndConsume(t *testing.T) {
	plain, hashes, err := GenerateRecoveryCodes(8)
	if err != nil {
		t.Fatalf("GenerateRecoveryCodes: %v", err)
	}
	if len(plain) != 8 || len(hashes) != 8 {
		t.Fatalf("expected 8 codes/hashes, got %d / %d", len(plain), len(hashes))
	}

	// Lowercase and strip hyphen to verify forgiving input normalization
	candidate := strings.ToLower(strings.ReplaceAll(plain[2], "-", " "))
	matched, rem := ConsumeRecoveryCode(candidate, hashes)
	if !matched || len(rem) != 7 {
		t.Fatalf("expected recovery code match and 7 remaining, got matched=%v len=%d", matched, len(rem))
	}

	// Reusing the same code must fail
	if replay, _ := ConsumeRecoveryCode(plain[2], rem); replay {
		t.Fatal("expected consumed recovery code not to match twice")
	}
}

func TestMFAToken_IssueAndVerify(t *testing.T) {
	mgr, _ := openAuthTestEnv(t, nil)

	tok, err := mgr.IssueMFAToken("user-42", 3)
	if err != nil {
		t.Fatalf("IssueMFAToken: %v", err)
	}
	uid, ver, err := mgr.VerifyMFAToken(tok)
	if err != nil || uid != "user-42" || ver != 3 {
		t.Fatalf("VerifyMFAToken got uid=%q ver=%d err=%v", uid, ver, err)
	}
	if _, _, err := mgr.VerifyMFAToken(tok + "tamper"); err == nil {
		t.Fatal("expected tampered MFA token to fail verification")
	}
}

func TestWebAuthn_CBOR_ES256_RoundTrip(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	xBytes := make([]byte, 32)
	yBytes := make([]byte, 32)
	priv.PublicKey.X.FillBytes(xBytes)
	priv.PublicKey.Y.FillBytes(yBytes)

	// COSE EC2 P-256 public key map: {1: 2, 3: -7, -1: 1, -2: x32, -3: y32}
	var cose []byte
	cose = append(cose, 0xa5)
	cose = append(cose, 0x01, 0x02) // kty: EC2
	cose = append(cose, 0x03, 0x26) // alg: -7 (ES256)
	cose = append(cose, 0x20, 0x01) // crv: 1 (P-256)
	cose = append(cose, 0x21, 0x58, 0x20)
	cose = append(cose, xBytes...)
	cose = append(cose, 0x22, 0x58, 0x20)
	cose = append(cose, yBytes...)

	rpID := "mail.example.com"
	rpHash := sha256.Sum256([]byte(rpID))
	credID := []byte("cred-id-es256-001")

	var authData []byte
	authData = append(authData, rpHash[:]...)
	authData = append(authData, 0x45) // UP (0x01) | UV (0x04) | AT (0x40)
	var cntBuf [4]byte
	binary.BigEndian.PutUint32(cntBuf[:], 1)
	authData = append(authData, cntBuf[:]...)
	authData = append(authData, make([]byte, 16)...) // aaguid
	var cidLen [2]byte
	binary.BigEndian.PutUint16(cidLen[:], uint16(len(credID)))
	authData = append(authData, cidLen[:]...)
	authData = append(authData, credID...)
	authData = append(authData, cose...)

	// attestationObject map: {"authData": authData}
	var attObj []byte
	attObj = append(attObj, 0xa1, 0x68)
	attObj = append(attObj, []byte("authData")...)
	if len(authData) < 256 {
		attObj = append(attObj, 0x58, byte(len(authData)))
	} else {
		attObj = append(attObj, 0x59, byte(len(authData)>>8), byte(len(authData)))
	}
	attObj = append(attObj, authData...)

	store := NewPasskeyChallengeStore()
	chalID, chalB64, err := store.CreateChallenge("user-1", "register")
	if err != nil {
		t.Fatalf("CreateChallenge: %v", err)
	}
	regClientJSON, _ := json.Marshal(map[string]string{
		"type":      "webauthn.create",
		"challenge": chalB64,
		"origin":    "https://mail.example.com",
	})

	chalGot, uidGot, ok := store.ConsumeChallenge(chalID, "register")
	if !ok || uidGot != "user-1" {
		t.Fatal("expected registration challenge to verify cleanly")
	}

	att, err := VerifyPasskeyRegistration(
		chalGot,
		rpID,
		"mail.example.com",
		base64.RawURLEncoding.EncodeToString(regClientJSON),
		base64.RawURLEncoding.EncodeToString(attObj),
	)
	if err != nil {
		t.Fatalf("VerifyPasskeyRegistration: %v", err)
	}
	if att.Algorithm != -7 || att.PublicKeyPEM == "" {
		t.Fatalf("unexpected parsed attestation: %+v", att)
	}

	// Verify Assertion + SignCount progression
	loginChalID, loginChalB64, err := store.CreateChallenge("user-1", "login")
	if err != nil {
		t.Fatalf("CreateChallenge login: %v", err)
	}
	assertClientJSON, _ := json.Marshal(map[string]string{
		"type":      "webauthn.get",
		"challenge": loginChalB64,
		"origin":    "https://mail.example.com",
	})
	var assertAuthData []byte
	assertAuthData = append(assertAuthData, rpHash[:]...)
	assertAuthData = append(assertAuthData, 0x05) // UP | UV
	var newCnt [4]byte
	binary.BigEndian.PutUint32(newCnt[:], 2)
	assertAuthData = append(assertAuthData, newCnt[:]...)

	cHash := sha256.Sum256(assertClientJSON)
	signedPayload := append(append([]byte(nil), assertAuthData...), cHash[:]...)
	digest := sha256.Sum256(signedPayload)
	sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		t.Fatalf("SignASN1: %v", err)
	}

	gotChal, _, ok := store.ConsumeChallenge(loginChalID, "login")
	if !ok {
		t.Fatal("expected login challenge present")
	}
	nextCount, err := VerifyPasskeyAssertion(
		gotChal,
		rpID,
		"mail.example.com",
		att.PublicKeyPEM,
		att.SignCount,
		base64.RawURLEncoding.EncodeToString(assertClientJSON),
		base64.RawURLEncoding.EncodeToString(assertAuthData),
		base64.RawURLEncoding.EncodeToString(sig),
	)
	if err != nil {
		t.Fatalf("VerifyPasskeyAssertion: %v", err)
	}
	if nextCount != 2 {
		t.Fatalf("expected updated signCount=2, got %d", nextCount)
	}

	// Replay with old signCount <= prevSignCount must fail
	if _, err := VerifyPasskeyAssertion(
		gotChal,
		rpID,
		"mail.example.com",
		att.PublicKeyPEM,
		5,
		base64.RawURLEncoding.EncodeToString(assertClientJSON),
		base64.RawURLEncoding.EncodeToString(assertAuthData),
		base64.RawURLEncoding.EncodeToString(sig),
	); err == nil {
		t.Fatal("expected signature counter replay check to reject stale signCount")
	}
}
