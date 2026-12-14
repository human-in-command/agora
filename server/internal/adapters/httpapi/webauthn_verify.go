package httpapi

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// --- Pure Go WebAuthn CBOR / COSE Verifier ---

type webauthnCredential struct {
	ID       string `json:"id"`
	RawID    string `json:"rawId"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    string   `json:"clientDataJSON"`
		AttestationObject string   `json:"attestationObject"`
		AuthenticatorData string   `json:"authenticatorData"`
		Signature         string   `json:"signature"`
		UserHandle        string   `json:"userHandle"`
		Transports        []string `json:"transports"`
	} `json:"response"`
}

type passkeyStoredData struct {
	PublicKeyCOSE string   `json:"public_key"`
	SignCount     uint32   `json:"sign_count"`
	AAGUID        string   `json:"aaguid"`
	BackedUp      bool     `json:"backed_up"`
	Transports    []string `json:"transports,omitempty"`
}

type webauthnClientData struct {
	Type      string `json:"type"`
	Challenge string `json:"challenge"`
	Origin    string `json:"origin"`
}

type verifiedRegistration struct {
	CredentialID  []byte
	PublicKeyCOSE []byte
	SignCount     uint32
	AAGUID        string
	BackedUp      bool
}

func verifyClientData(b64 string, expectedType string, expectedChallenge []byte, expectedOrigin string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("decode clientDataJSON: %w", err)
	}
	var cd webauthnClientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return nil, fmt.Errorf("unmarshal clientDataJSON: %w", err)
	}
	if cd.Type != expectedType {
		return nil, fmt.Errorf("unexpected clientData type %q", cd.Type)
	}
	gotChallenge, err := base64.RawURLEncoding.DecodeString(cd.Challenge)
	if err != nil || subtle.ConstantTimeCompare(gotChallenge, expectedChallenge) != 1 {
		return nil, errors.New("challenge mismatch")
	}
	if expectedOrigin != "" && !strings.EqualFold(strings.TrimRight(cd.Origin, "/"), strings.TrimRight(expectedOrigin, "/")) {
		return nil, fmt.Errorf("origin mismatch: got %q want %q", cd.Origin, expectedOrigin)
	}
	return raw, nil
}

func verifyWebAuthnRegistration(cred webauthnCredential, challenge []byte, rpID, origin string) (verifiedRegistration, error) {
	if _, err := verifyClientData(cred.Response.ClientDataJSON, "webauthn.create", challenge, origin); err != nil {
		return verifiedRegistration{}, err
	}
	attBytes, err := base64.RawURLEncoding.DecodeString(cred.Response.AttestationObject)
	if err != nil {
		return verifiedRegistration{}, fmt.Errorf("decode attestationObject: %w", err)
	}
	dec := &cborDecoder{data: attBytes}
	topVal, err := dec.decode()
	if err != nil {
		return verifiedRegistration{}, fmt.Errorf("decode attestation CBOR: %w", err)
	}
	topMap, ok := topVal.(map[any]any)
	if !ok {
		return verifiedRegistration{}, errors.New("attestationObject is not a CBOR map")
	}
	authData, ok := topMap["authData"].([]byte)
	if !ok || len(authData) < 37 {
		return verifiedRegistration{}, errors.New("missing or short authData")
	}

	expectedRP := sha256.Sum256([]byte(rpID))
	if subtle.ConstantTimeCompare(authData[:32], expectedRP[:]) != 1 {
		return verifiedRegistration{}, errors.New("rpIdHash mismatch")
	}
	flags := authData[32]
	if flags&0x01 == 0 {
		return verifiedRegistration{}, errors.New("user present flag not set")
	}
	if flags&0x04 == 0 {
		return verifiedRegistration{}, errors.New("user verified flag not set")
	}
	if flags&0x40 == 0 {
		return verifiedRegistration{}, errors.New("attested credential data flag not set")
	}
	backedUp := (flags & 0x10) != 0
	signCount := binary.BigEndian.Uint32(authData[33:37])

	if len(authData) < 55 {
		return verifiedRegistration{}, errors.New("truncated attested credential data")
	}
	aaguid := hex.EncodeToString(authData[37:53])
	credIDLen := int(binary.BigEndian.Uint16(authData[53:55]))
	if len(authData) < 55+credIDLen+1 {
		return verifiedRegistration{}, errors.New("truncated credential ID or public key")
	}
	credID := append([]byte(nil), authData[55:55+credIDLen]...)
	pubKeyCOSE := append([]byte(nil), authData[55+credIDLen:]...)

	// Ensure the COSE public key parses cleanly into a supported crypto.PublicKey.
	if _, _, err := parseCOSEPublicKey(pubKeyCOSE); err != nil {
		return verifiedRegistration{}, fmt.Errorf("invalid COSE public key: %w", err)
	}

	return verifiedRegistration{
		CredentialID:  credID,
		PublicKeyCOSE: pubKeyCOSE,
		SignCount:     signCount,
		AAGUID:        aaguid,
		BackedUp:      backedUp,
	}, nil
}

func verifyWebAuthnAssertion(cred webauthnCredential, challenge []byte, rpID, origin, pubKeyCOSEB64 string, prevSignCount uint32) (uint32, bool, error) {
	clientDataRaw, err := verifyClientData(cred.Response.ClientDataJSON, "webauthn.get", challenge, origin)
	if err != nil {
		return 0, false, err
	}
	authData, err := base64.RawURLEncoding.DecodeString(cred.Response.AuthenticatorData)
	if err != nil || len(authData) < 37 {
		return 0, false, errors.New("invalid authenticatorData")
	}
	sig, err := base64.RawURLEncoding.DecodeString(cred.Response.Signature)
	if err != nil || len(sig) == 0 {
		return 0, false, errors.New("invalid signature")
	}

	expectedRP := sha256.Sum256([]byte(rpID))
	if subtle.ConstantTimeCompare(authData[:32], expectedRP[:]) != 1 {
		return 0, false, errors.New("rpIdHash mismatch")
	}
	flags := authData[32]
	if flags&0x01 == 0 || flags&0x04 == 0 {
		return 0, false, errors.New("UP/UV flags required")
	}
	backedUp := (flags & 0x10) != 0
	signCount := binary.BigEndian.Uint32(authData[33:37])
	if (prevSignCount > 0 || signCount > 0) && signCount <= prevSignCount {
		return 0, false, errors.New("sign count did not advance")
	}

	pubKeyCOSE, err := base64.RawURLEncoding.DecodeString(pubKeyCOSEB64)
	if err != nil {
		return 0, false, errors.New("decode stored COSE key")
	}
	pubKey, alg, err := parseCOSEPublicKey(pubKeyCOSE)
	if err != nil {
		return 0, false, err
	}

	clientHash := sha256.Sum256(clientDataRaw)
	signed := make([]byte, 0, len(authData)+len(clientHash))
	signed = append(signed, authData...)
	signed = append(signed, clientHash[:]...)

	if err := verifyCOSEAssertionSignature(alg, pubKey, signed, sig); err != nil {
		return 0, false, err
	}

	return signCount, backedUp, nil
}

func verifyCOSEAssertionSignature(alg int64, pubKey crypto.PublicKey, signed, sig []byte) error {
	switch alg {
	case -7: // ES256
		ecPub, ok := pubKey.(*ecdsa.PublicKey)
		if !ok {
			return errors.New("expected ECDSA public key")
		}
		digest := sha256.Sum256(signed)
		if !ecdsa.VerifyASN1(ecPub, digest[:], sig) {
			return errors.New("ES256 signature verification failed")
		}
	case -8: // EdDSA
		edPub, ok := pubKey.(ed25519.PublicKey)
		if !ok {
			return errors.New("expected Ed25519 public key")
		}
		if !ed25519.Verify(edPub, signed, sig) {
			return errors.New("EdDSA signature verification failed")
		}
	case -257: // RS256
		rsaPub, ok := pubKey.(*rsa.PublicKey)
		if !ok {
			return errors.New("expected RSA public key")
		}
		digest := sha256.Sum256(signed)
		if err := rsa.VerifyPKCS1v15(rsaPub, crypto.SHA256, digest[:], sig); err != nil {
			return errors.New("RS256 signature verification failed")
		}
	default:
		return fmt.Errorf("unsupported COSE algorithm %d", alg)
	}
	return nil
}

func parseCOSEPublicKey(raw []byte) (crypto.PublicKey, int64, error) {
	dec := &cborDecoder{data: raw}
	val, err := dec.decode()
	if err != nil {
		return nil, 0, err
	}
	m, ok := val.(map[any]any)
	if !ok {
		return nil, 0, errors.New("COSE key is not a map")
	}
	kty, ok := cborInt(m[int64(1)])
	if !ok {
		return nil, 0, errors.New("missing COSE kty")
	}
	alg, ok := cborInt(m[int64(3)])
	if !ok {
		return nil, 0, errors.New("missing COSE alg")
	}

	switch kty {
	case 2: // EC2
		crv, _ := cborInt(m[int64(-1)])
		x, xok := m[int64(-2)].([]byte)
		y, yok := m[int64(-3)].([]byte)
		if crv != 1 || !xok || !yok || len(x) == 0 || len(x) > 32 || len(y) == 0 || len(y) > 32 {
			return nil, 0, errors.New("unsupported EC2 key parameters")
		}
		var uncompressed [1 + 32 + 32]byte
		uncompressed[0] = 0x04
		copy(uncompressed[1+32-len(x):1+32], x)
		copy(uncompressed[1+64-len(y):1+64], y)
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), uncompressed[:])
		if err != nil {
			return nil, 0, fmt.Errorf("invalid EC2 public key: %w", err)
		}
		return pub, alg, nil
	case 1: // OKP (Ed25519)
		crv, _ := cborInt(m[int64(-1)])
		x, xok := m[int64(-2)].([]byte)
		if crv != 6 || !xok || len(x) != ed25519.PublicKeySize {
			return nil, 0, errors.New("unsupported OKP key parameters")
		}
		return ed25519.PublicKey(x), alg, nil
	case 3: // RSA
		n, nok := m[int64(-1)].([]byte)
		e, eok := m[int64(-2)].([]byte)
		if !nok || !eok {
			return nil, 0, errors.New("unsupported RSA key parameters")
		}
		return &rsa.PublicKey{
			N: new(big.Int).SetBytes(n),
			E: int(new(big.Int).SetBytes(e).Int64()),
		}, alg, nil
	default:
		return nil, 0, fmt.Errorf("unsupported COSE kty %d", kty)
	}
}

func cborInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case uint64:
		return int64(n), true
	default:
		return 0, false
	}
}

// Minimal RFC 8949 CBOR decoder covering all WebAuthn attestationObject and COSE structures.
type cborDecoder struct {
	data []byte
	pos  int
}

func (d *cborDecoder) readByte() (byte, error) {
	if d.pos >= len(d.data) {
		return 0, errors.New("unexpected end of CBOR input")
	}
	b := d.data[d.pos]
	d.pos++
	return b, nil
}

func (d *cborDecoder) readUint(ai byte) (uint64, error) {
	if ai < 24 {
		return uint64(ai), nil
	}
	var n int
	switch ai {
	case 24:
		n = 1
	case 25:
		n = 2
	case 26:
		n = 4
	case 27:
		n = 8
	default:
		return 0, fmt.Errorf("unsupported CBOR additional info %d", ai)
	}
	if d.pos+n > len(d.data) {
		return 0, errors.New("truncated CBOR integer")
	}
	var out uint64
	for i := 0; i < n; i++ {
		out = (out << 8) | uint64(d.data[d.pos+i])
	}
	d.pos += n
	return out, nil
}

func (d *cborDecoder) decodeArray(ai byte) ([]any, error) {
	l, err := d.readUint(ai)
	if err != nil || l > 10000 {
		return nil, errors.New("invalid CBOR array length")
	}
	arr := make([]any, 0, int(l))
	for i := uint64(0); i < l; i++ {
		v, err := d.decode()
		if err != nil {
			return nil, err
		}
		arr = append(arr, v)
	}
	return arr, nil
}

func (d *cborDecoder) decodeMap(ai byte) (map[any]any, error) {
	l, err := d.readUint(ai)
	if err != nil || l > 10000 {
		return nil, errors.New("invalid CBOR map length")
	}
	m := make(map[any]any, int(l))
	for i := uint64(0); i < l; i++ {
		k, err := d.decode()
		if err != nil {
			return nil, err
		}
		v, err := d.decode()
		if err != nil {
			return nil, err
		}
		m[k] = v
	}
	return m, nil
}

func (d *cborDecoder) decode() (any, error) {
	ib, err := d.readByte()
	if err != nil {
		return nil, err
	}
	major := ib >> 5
	ai := ib & 0x1f

	switch major {
	case 0: // unsigned integer
		u, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		return int64(u), nil
	case 1: // negative integer
		u, err := d.readUint(ai)
		if err != nil {
			return nil, err
		}
		return -1 - int64(u), nil
	case 2: // byte string
		l, err := d.readUint(ai)
		if err != nil || d.pos+int(l) > len(d.data) {
			return nil, errors.New("truncated CBOR byte string")
		}
		out := append([]byte(nil), d.data[d.pos:d.pos+int(l)]...)
		d.pos += int(l)
		return out, nil
	case 3: // text string
		l, err := d.readUint(ai)
		if err != nil || d.pos+int(l) > len(d.data) {
			return nil, errors.New("truncated CBOR text string")
		}
		out := string(d.data[d.pos : d.pos+int(l)])
		d.pos += int(l)
		return out, nil
	case 4: // array
		return d.decodeArray(ai)
	case 5: // map
		return d.decodeMap(ai)
	case 6: // tag
		if _, err := d.readUint(ai); err != nil {
			return nil, err
		}
		return d.decode()
	case 7: // simple / float
		switch ai {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22, 23:
			return nil, nil
		default:
			return nil, fmt.Errorf("unsupported CBOR simple value %d", ai)
		}
	default:
		return nil, fmt.Errorf("unsupported CBOR major type %d", major)
	}
}
