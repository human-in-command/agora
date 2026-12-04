package httpapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestSetInterfaceCookie_HTTPSAndHTTP(t *testing.T) {
	exp := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)

	// HTTP request sets agora_interface without Secure.
	recHTTP := httptest.NewRecorder()
	reqHTTP := httptest.NewRequest(http.MethodPost, "http://192.168.1.10:8080/api/v3/ui/login", nil)
	setInterfaceCookie(recHTTP, reqHTTP, "tok-http", exp)
	cookiesHTTP := recHTTP.Result().Cookies()
	if len(cookiesHTTP) != 1 || cookiesHTTP[0].Name != "agora_interface" || cookiesHTTP[0].Secure {
		t.Fatalf("unexpected HTTP cookies: %+v", cookiesHTTP)
	}

	// HTTPS (via X-Forwarded-Proto) sets __Host-agora_interface with Secure=true.
	recHTTPS := httptest.NewRecorder()
	reqHTTPS := httptest.NewRequest(http.MethodPost, "http://agora.example.com/api/v3/ui/login", nil)
	reqHTTPS.Header.Set("X-Forwarded-Proto", "https")
	setInterfaceCookie(recHTTPS, reqHTTPS, "tok-https", exp)
	cookiesHTTPS := recHTTPS.Result().Cookies()
	if len(cookiesHTTPS) != 1 || cookiesHTTPS[0].Name != "__Host-agora_interface" || !cookiesHTTPS[0].Secure || cookiesHTTPS[0].Path != "/" {
		t.Fatalf("unexpected HTTPS cookies: %+v", cookiesHTTPS)
	}
}

func TestHandleUILogout_CSRFAndSecureHostCookieClear(t *testing.T) {
	rt := &Router{deps: Dependencies{Clock: ports.RealClock{}}}

	// Missing X-Agora-Interface header must be rejected with 403.
	recNoHdr := httptest.NewRecorder()
	reqNoHdr := httptest.NewRequest(http.MethodPost, "https://agora.example.com/api/v3/ui/logout", nil)
	rt.handleUILogout(recNoHdr, reqNoHdr)
	if recNoHdr.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without X-Agora-Interface header, got %d", recNoHdr.Code)
	}

	// With X-Agora-Interface: 1, __Host-agora_interface must be cleared with Secure=true.
	recOK := httptest.NewRecorder()
	reqOK := httptest.NewRequest(http.MethodPost, "https://agora.example.com/api/v3/ui/logout", nil)
	reqOK.Header.Set("X-Agora-Interface", "1")
	rt.handleUILogout(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 on logout, got %d", recOK.Code)
	}
	var hostCookie, plainCookie *http.Cookie
	for _, c := range recOK.Result().Cookies() {
		switch c.Name {
		case "__Host-agora_interface":
			hostCookie = c
		case "agora_interface":
			plainCookie = c
		}
	}
	if hostCookie == nil || !hostCookie.Secure || hostCookie.MaxAge >= 0 {
		t.Fatalf("expected __Host-agora_interface clear cookie with Secure=true and MaxAge<0, got %+v", hostCookie)
	}
	if plainCookie == nil || plainCookie.Secure || plainCookie.MaxAge >= 0 {
		t.Fatalf("expected agora_interface clear cookie with Secure=false and MaxAge<0, got %+v", plainCookie)
	}
}

func TestPasskeysAvailable_StrictHTTPSAndRPIDMatch(t *testing.T) {
	rt := &Router{deps: Dependencies{PasskeyRPID: "agora.example.com"}}

	cases := []struct {
		name  string
		host  string
		https bool
		want  bool
	}{
		{"http lan ip", "192.168.1.10:8080", false, false},
		{"http matching host", "agora.example.com", false, false},
		{"https wrong host", "other.example.com", true, false},
		{"https exact rp", "agora.example.com", true, true},
		{"https subdomain", "app.agora.example.com", true, true},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "http://"+tc.host+"/api/v3/ui/session", nil)
		req.Host = tc.host
		if tc.https {
			req.Header.Set("X-Forwarded-Proto", "https")
		}
		if got := rt.passkeysAvailable(req); got != tc.want {
			t.Errorf("%s: passkeysAvailable = %v, want %v", tc.name, got, tc.want)
		}
	}

	rtLocal := &Router{deps: Dependencies{}}
	reqLocal := httptest.NewRequest(http.MethodGet, "http://localhost:8080/api/v3/ui/session", nil)
	reqLocal.Host = "localhost:8080"
	if !rtLocal.passkeysAvailable(reqLocal) {
		t.Errorf("expected localhost without PasskeyRPID to allow passkeys")
	}
	reqLAN := httptest.NewRequest(http.MethodGet, "http://192.168.1.20:8080/api/v3/ui/session", nil)
	reqLAN.Host = "192.168.1.20:8080"
	if rtLocal.passkeysAvailable(reqLAN) {
		t.Errorf("expected HTTP LAN IP without PasskeyRPID to disallow passkeys")
	}
}

func TestPasskeyRegisterOptions_UserHandleFormat(t *testing.T) {
	rt := &Router{
		deps:     Dependencies{Clock: ports.RealClock{}},
		passkeys: newPasskeyCeremonyStore(nil),
	}
	req := httptest.NewRequest(http.MethodPost, "http://localhost:8080/api/v3/ui/passkeys/options", bytes.NewBufferString(`{"label":"Test"}`))
	req.Host = "localhost:8080"
	ctx := context.WithValue(req.Context(), actorContextKey{}, domain.Actor{
		Kind:      domain.ActorOperator,
		UserID:    42,
		UserLogin: "alice",
	})
	rec := httptest.NewRecorder()
	rt.handlePasskeyRegisterOptions(rec, req.WithContext(ctx))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Options struct {
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"options"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	gotBytes, err := base64.RawURLEncoding.DecodeString(payload.Options.User.ID)
	if err != nil {
		t.Fatalf("decode user.id: %v", err)
	}
	if string(gotBytes) != "agora-user-42" {
		t.Fatalf("user.id = %q, want %q", string(gotBytes), "agora-user-42")
	}
}

func TestVerifyWebAuthnAssertion_SignCountRollbackToZeroRejected(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	xBytes := priv.PublicKey.X.FillBytes(make([]byte, 32))
	yBytes := priv.PublicKey.Y.FillBytes(make([]byte, 32))

	// Minimal CBOR COSE ES256 key map: {1: 2, 3: -7, -1: 1, -2: x, -3: y}
	var cose bytes.Buffer
	cose.WriteByte(0xa5)
	cose.Write([]byte{0x01, 0x02}) // 1: 2 (EC2)
	cose.Write([]byte{0x03, 0x26}) // 3: -7 (ES256)
	cose.Write([]byte{0x20, 0x01}) // -1: 1 (P-256)
	cose.WriteByte(0x21)
	cose.Write(append([]byte{0x58, byte(len(xBytes))}, xBytes...))
	cose.WriteByte(0x22)
	cose.Write(append([]byte{0x58, byte(len(yBytes))}, yBytes...))
	pubKeyB64 := base64.RawURLEncoding.EncodeToString(cose.Bytes())

	challenge := []byte("0123456789abcdef0123456789abcdef")
	rpID := "agora.example.com"
	origin := "https://agora.example.com"

	makeCred := func(signCount uint32) webauthnCredential {
		cdJSON, _ := json.Marshal(map[string]any{
			"type":      "webauthn.get",
			"challenge": base64.RawURLEncoding.EncodeToString(challenge),
			"origin":    origin,
		})
		rpHash := sha256.Sum256([]byte(rpID))
		var authData bytes.Buffer
		authData.Write(rpHash[:])
		authData.WriteByte(0x05) // UP + UV
		var sc [4]byte
		binary.BigEndian.PutUint32(sc[:], signCount)
		authData.Write(sc[:])

		cdHash := sha256.Sum256(cdJSON)
		signed := append(append([]byte(nil), authData.Bytes()...), cdHash[:]...)
		digest := sha256.Sum256(signed)
		sig, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
		if err != nil {
			t.Fatalf("sign assertion: %v", err)
		}
		var cred webauthnCredential
		cred.Response.ClientDataJSON = base64.RawURLEncoding.EncodeToString(cdJSON)
		cred.Response.AuthenticatorData = base64.RawURLEncoding.EncodeToString(authData.Bytes())
		cred.Response.Signature = base64.RawURLEncoding.EncodeToString(sig)
		return cred
	}

	// Synced passkey (0 -> 0) must succeed.
	if _, _, err := verifyWebAuthnAssertion(makeCred(0), challenge, rpID, origin, pubKeyB64, 0); err != nil {
		t.Fatalf("expected 0->0 synced passkey to succeed, got %v", err)
	}
	// Advancing counter (5 -> 6) must succeed.
	if sc, _, err := verifyWebAuthnAssertion(makeCred(6), challenge, rpID, origin, pubKeyB64, 5); err != nil || sc != 6 {
		t.Fatalf("expected 5->6 to succeed, got sc=%d err=%v", sc, err)
	}
	// Rollback to zero (5 -> 0) MUST fail.
	if _, _, err := verifyWebAuthnAssertion(makeCred(0), challenge, rpID, origin, pubKeyB64, 5); err == nil {
		t.Fatalf("expected signCount rollback 5->0 to be rejected")
	}
	// Non-advancing counter (5 -> 5) MUST fail.
	if _, _, err := verifyWebAuthnAssertion(makeCred(5), challenge, rpID, origin, pubKeyB64, 5); err == nil {
		t.Fatalf("expected non-advancing signCount 5->5 to be rejected")
	}
}

type stubEphemeralKVStore struct {
	ports.EphemeralStore
	kv map[string][]byte
}

func (s *stubEphemeralKVStore) SetKV(_ context.Context, key string, value []byte, _ time.Duration) error {
	if s.kv == nil {
		s.kv = make(map[string][]byte)
	}
	s.kv[key] = append([]byte(nil), value...)
	return nil
}

func (s *stubEphemeralKVStore) GetAndDeleteKV(_ context.Context, key string) ([]byte, bool, error) {
	v, ok := s.kv[key]
	if !ok {
		return nil, false, nil
	}
	delete(s.kv, key)
	return v, true, nil
}

func TestPasskeyCeremonyStore_SharedEphemeralCluster(t *testing.T) {
	shared := &stubEphemeralKVStore{}
	nodeA := newPasskeyCeremonyStore(shared)
	nodeB := newPasskeyCeremonyStore(shared)
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

	id, challenge, err := nodeA.open(context.Background(), ceremonyRegistration, now, 7, "Work Laptop")
	if err != nil {
		t.Fatalf("nodeA.open: %v", err)
	}
	if _, ok := shared.kv[passkeyCeremonyKeyPrefix+id]; !ok {
		t.Fatalf("expected ceremony stored under %s%s in EphemeralStore", passkeyCeremonyKeyPrefix, id)
	}

	// Node B consumes the ceremony opened on Node A (cluster-ready).
	got, ok := nodeB.take(context.Background(), id, ceremonyRegistration, now.Add(time.Minute))
	if !ok {
		t.Fatalf("expected nodeB.take to succeed")
	}
	if got.UserID != 7 || got.Label != "Work Laptop" || !bytes.Equal(got.Challenge, challenge) {
		t.Fatalf("unexpected ceremony payload: %+v", got)
	}

	// Single-use: a second take must fail.
	if _, ok := nodeA.take(context.Background(), id, ceremonyRegistration, now.Add(time.Minute)); ok {
		t.Fatalf("expected replay take to fail")
	}

	// Expired ceremony must be rejected even if present in store.
	idExp, _, err := nodeA.open(context.Background(), ceremonyAuthentication, now, 0, "")
	if err != nil {
		t.Fatalf("nodeA.open expired: %v", err)
	}
	if _, ok := nodeB.take(context.Background(), idExp, ceremonyAuthentication, now.Add(passkeyCeremonyTTL+time.Second)); ok {
		t.Fatalf("expected expired ceremony to be rejected")
	}
}
