package zcodevault

// The ZCode credential vault.
//
// On disk, ~/.zcode/v2/credentials.json encrypts its sensitive values in the
// format `enc:v1:<iv>.<tag>.<text>` (AES-256-GCM, base64url without
// padding). The encryption key is the SHA-256 of the environment secret
// `ZCODE_CREDENTIAL_SECRET` or, failing that, of the public string
// `zcode-credential-fallback:<platform>:<home>:<system user>` — obfuscation,
// not protection (expert advice).
//
// Ported from services/glm-agents/glm_quota.py (the quota reader), so that
// the machine answers the engine's
// `interaction/requestProviderRuntimeHeaders` callback without depending on
// Python. Safeguards: the decrypted key lives only in memory — never
// written, never logged — and is read again at each callback. It was taken
// out of the ZCode adapter so that the Z.ai provider reads the quota itself
// (glm-agents is retired) without importing the adapter and its SQLite
// dependency.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"runtime"
	"sort"
	"strings"
)

// ErrNoPlanKey: the vault carries NO `…:api-key` entry of the plan — to
// be told apart from a decryption failure (with 0.17.0 in OAuth, this is the
// normal state of a vault, not a breakdown).
var ErrNoPlanKey = errors.New("no Z.ai plan key in vault")

// AccountKey: the API key of the Z.ai plan, read from the vault `chemin` and
// decrypted — in memory only, never logged. A vault without a plan entry
// (ZCode account in OAuth) returns ErrNoPlanKey.
func AccountKey(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var vault map[string]string
	if err := json.Unmarshal(raw, &vault); err != nil {
		return "", err
	}
	keys := []string{}
	for k := range vault {
		if strings.HasPrefix(k, "account-provider:coding-plan:account:zai-") && strings.HasSuffix(k, ":api-key") {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return "", ErrNoPlanKey
	}
	sort.Strings(keys)
	return DecryptVault(vault[keys[0]])
}

// The OAuth entries of the vault (measured in zcode.cjs 0.17.0 on a Windows
// machine): set at sign-in by `saveZaiLoginCredentials`.
const (
	ActiveProviderEntry = "oauth:active_provider"
	ZaiAccessTokenEntry = "oauth:zai:access_token"
	ZaiUserInfoEntry    = "oauth:zai:user_info"
	JWTEntry            = "zcodejwttoken"
)

// Entry: the decrypted value of an exact entry of the vault — same
// decryption and derivation mechanics as the rest. In memory only, never
// logged. ErrNoEntry if the name is not there.
func Entry(path, name string) (string, error) {
	vault, err := readVault(path)
	if err != nil {
		return "", err
	}
	v, ok := vault[name]
	if !ok {
		return "", fmt.Errorf("%w : %s", ErrNoEntry, name)
	}
	return DecryptVault(v)
}

// ErrNoEntry: the requested name is not in the vault (typed, like
// ErrNoPlanKey, so that the caller tells absence from breakdown).
var ErrNoEntry = errors.New("entry not found in vault")

// Names: the names of the vault entries, WITHOUT reading the values — the
// presence tests (push, account identifier) decrypt nothing.
func Names(path string) ([]string, error) {
	vault, err := readVault(path)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(vault))
	for k := range vault {
		names = append(names, k)
	}
	sort.Strings(names)
	return names, nil
}

// readVault: the raw vault, its entries in clear or encrypted.
func readVault(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var vault map[string]string
	if err := json.Unmarshal(raw, &vault); err != nil {
		return nil, err
	}
	return vault, nil
}

// OAuthIdentity: the value of the account identity of provider `providerID`
// — `account-provider:<providerId>:identity` in zcode.cjs, the entry that
// REPLACES `…:api-key` when the account is in OAuth. The providerId of the
// callback and that of the vault can differ by an `account:` prefix: both
// forms are tried. In memory only.
func OAuthIdentity(path, providerID string) (string, error) {
	vault, err := readVault(path)
	if err != nil {
		return "", err
	}
	for _, shape := range IdentityShapes(providerID) {
		if v, ok := vault[shape]; ok {
			return DecryptVault(v)
		}
	}
	return "", fmt.Errorf("%w : account-provider:%s:identity", ErrNoEntry, providerID)
}

// IdentityShapes: the possible names of a provider's identity key — exact,
// without its `account:` prefix, with the prefix put back. Shared with the
// presence tests by NAME (account push, account identifier).
func IdentityShapes(providerID string) []string {
	bare := providerID
	if i := strings.IndexByte(providerID, ':'); i >= 0 {
		bare = providerID[i+1:]
	}
	return []string{
		"account-provider:" + providerID + ":identity",
		"account-provider:" + bare + ":identity",
		"account-provider:account:" + bare + ":identity",
	}
}

// DecryptVault returns the value as is if it is not encrypted; otherwise
// it decrypts `enc:v1:<iv>.<tag>.<text>` with the key derived from the
// environment. The clear text must never be logged by the caller.
func DecryptVault(value string) (string, error) {
	const prefix = "enc:v1:"
	if !strings.HasPrefix(value, prefix) {
		return value, nil
	}
	parts := strings.Split(value[len(prefix):], ".")
	if len(parts) != 3 {
		return "", errors.New("coffre : format enc:v1 inattendu (3 parties attendues)")
	}
	var raw [3][]byte
	for i, p := range parts {
		b, err := base64.RawURLEncoding.DecodeString(p)
		if err != nil {
			return "", errors.New("vault: invalid base64: " + err.Error())
		}
		raw[i] = b
	}
	iv, tag, encrypted := raw[0], raw[1], raw[2]
	if len(iv) == 0 || len(tag) == 0 || len(encrypted) == 0 {
		return "", errors.New("coffre : partie vide dans enc:v1")
	}

	key := sha256.Sum256([]byte(vaultSecret()))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
	if err != nil {
		return "", err
	}
	// Go's GCM wants the ciphertext followed by the authentication tag.
	sealed := append(append([]byte{}, encrypted...), tag...)
	plain, err := gcm.Open(nil, iv, sealed, nil)
	if err != nil {
		return "", errors.New("coffre : jeton authentique GCM incorrect")
	}
	return string(plain), nil
}

// vaultSecret: the material of the derivation secret, never the secret
// itself in logs. `ZCODE_CREDENTIAL_SECRET` first, otherwise ZCode's public
// fallback. The platform is NODE's (`os.platform()`: "win32" on Windows),
// and the user name is Node's too (`os.userInfo()`: the name alone) — Go
// returns the SAM form "DOMAIN\name" (GetUserName NameSamCompatible),
// measured on Windows: node "clara", whoami "alien\clara".
func vaultSecret() string {
	if s := os.Getenv("ZCODE_CREDENTIAL_SECRET"); s != "" {
		return s
	}
	home, _ := os.UserHomeDir()
	name := ""
	if u, err := user.Current(); err == nil {
		name = bareName(u.Username)
	}
	return "zcode-credential-fallback:" + nodePlatform(runtime.GOOS) + ":" + home + ":" + name
}

// bareName: the name without its domain ("DOMAIN\name" → "name"), Node's
// form; without a backslash, the name as is.
func bareName(name string) string {
	if i := strings.LastIndexByte(name, '\\'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// nodePlatform: Node's platform name (os.platform()), that of ZCode's
// fallback: "win32" on Windows, not "windows".
func nodePlatform(goos string) string {
	switch goos {
	case "windows":
		return "win32"
	case "darwin":
		return "darwin"
	}
	return "linux"
}

// EncryptVault: the reverse direction, FOR TESTS ONLY (making dummy
// vectors, deterministic IV) — the only real writing of the vault is the
// OAuth completion (encryptFresh, random IV).
func EncryptVault(plain, secret string) string {
	key := sha256.Sum256([]byte(secret))
	block, _ := aes.NewCipher(key[:])
	gcm, _ := cipher.NewGCM(block)
	iv := make([]byte, gcm.NonceSize())
	binary.BigEndian.PutUint64(iv, 1) // deterministic, test only
	sealed := gcm.Seal(nil, iv, []byte(plain), nil)
	n := len(sealed) - gcm.Overhead()
	b64 := base64.RawURLEncoding.EncodeToString
	return "enc:v1:" + b64(iv) + "." + b64(sealed[n:]) + "." + b64(sealed[:n])
}
