package zcodevault

// Completion of the OAuth vault.
//
// Measured on a Windows machine: the vault of an OAuth sign-in done by the
// desktop app (3.16.3, createSharedZCodeCredentialStore) carries the
// `oauth:zai:*` entries but NOT the identity entry
// `account-provider:<pid>:identity` that engine 0.17.0 requires to judge a
// provider `entitled` (njn) — hence the symptom "Select a model before
// continuing", before any auth callback. So the connector completes the
// vault: the identity (the `user_id` of the decrypted `user_info`, the very
// value the app writes at sign-in — L15466) and `auth-source` = "oauth" (the
// value the engine sets itself at the first callback; we set it in advance).
//
// Safeguards: idempotent, NEVER overwrite an existing entry, copy of the
// vault before the first write, values never go into a log (the function
// returns the NAMES written).

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// The families of Zhipu accounts and their entries (table `lv` of zcode.cjs,
// measured) — shared with the zcode tool package.
const (
	ZaiFamily      = "zai"
	BigmodelFamily = "bigmodel"

	bigmodelAccessTokenEntry = "oauth:bigmodel:access_token"
	bigmodelUserInfoEntry    = "oauth:bigmodel:user_info"
)

// CompleteIdentity: completes the vault `chemin` for an OAuth account —
// `account-provider:<pid>:identity` (the user_id of the user_info) and
// `account-provider:<pid>:auth-source` = "oauth", when the family's
// access_token is present and the entry is missing. The pid is THAT OF THE
// CATALOGUE (planProviderID of the built-in, zcode tool side): the engine
// only reads `account-provider:<catalogue providerId>:identity` (found in
// acceptance testing: `oauth:active_provider` carries the family "zai", not
// the pid — it only serves here to decide between families, never to name a
// key). Empty pid: fallback on the measured form of the family. Returns the
// NAMES of the entries written (never their values); nothing to do: empty
// list. Error when the vault is unreadable or the identity cannot be deduced
// — in both cases the vault stays intact.
func CompleteIdentity(path, providerID string) ([]string, error) {
	vault, err := readVault(path)
	if err != nil {
		return nil, err
	}
	family, err := oauthFamily(vault)
	if err != nil {
		if errors.Is(err, ErrNoEntry) {
			return nil, nil // vault of another form (plan key): nothing to complete
		}
		return nil, err
	}
	pid := strings.TrimSpace(providerID)
	if pid == "" {
		pid = "account:zai-individual-coding-plan"
		if family == BigmodelFamily {
			pid = "account:bigmodel-coding-plan"
		}
	}
	// the identity entries: the exact form of the pid (the engine's), never
	// a variant — we write what the engine's vault expects.
	identityName := "account-provider:" + pid + ":identity"
	sourceName := "account-provider:" + pid + ":auth-source"
	toWrite := map[string]string{}
	if _, exists := vault[identityName]; !exists {
		identity, err := identityFromUserInfo(vault, family)
		if err != nil {
			return nil, err
		}
		toWrite[identityName] = identity
	}
	if v, exists := vault[sourceName]; !exists || strings.TrimSpace(v) == "" {
		toWrite[sourceName] = OAuthSourceFamily
	}
	if len(toWrite) == 0 {
		return nil, nil
	}
	// the safety copy, BEFORE the first write (the name carries the second,
	// a rerun within the same second does not overwrite it).
	backup := path + ".avant-completion-" + time.Now().Format("20060102T150405")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(backup, raw, 0o600); err != nil {
		return nil, fmt.Errorf("backup before completion: %w", err)
	}
	for name, plain := range toWrite {
		encrypted, err := encryptFresh(plain)
		if err != nil {
			return nil, err
		}
		vault[name] = encrypted
	}
	b, err := json.Marshal(vault)
	if err != nil {
		return nil, err
	}
	// writing goes through a neighbouring file + rename: a crash in the
	// middle leaves no truncated vault (and the backup exists).
	temporary := path + ".completion-" + fmt.Sprintf("%d", os.Getpid())
	if err := os.WriteFile(temporary, b, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(temporary, path); err != nil {
		os.Remove(temporary)
		return nil, err
	}
	names := make([]string, 0, len(toWrite))
	for name := range toWrite {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

// OAuthSourceFamily: the value of `auth-source` of an OAuth account.
const OAuthSourceFamily = "oauth"

// oauthFamily: the family of the vault's OAuth account — by the
// access_tokens present (zai by default); `oauth:active_provider` only
// decides the case of both families being present (its value is a FAMILY,
// "zai"/"bigmodel", never a pid — found in acceptance testing).
func oauthFamily(vault map[string]string) (string, error) {
	_, zai := vault[ZaiAccessTokenEntry]
	_, bigmodel := vault[bigmodelAccessTokenEntry]
	if !zai && !bigmodel {
		return "", ErrNoEntry
	}
	if zai && bigmodel {
		if v, ok := vault[ActiveProviderEntry]; ok {
			if plain, err := DecryptVault(v); err == nil &&
				strings.TrimSpace(plain) == BigmodelFamily {
				return BigmodelFamily, nil
			}
		}
	}
	if bigmodel && !zai {
		return BigmodelFamily, nil
	}
	return ZaiFamily, nil
}

// identityFromUserInfo: the account identity in the decrypted user_info — the
// `user_id` (the very value the app puts in the identity entry, L15466),
// with its tolerated variants.
func identityFromUserInfo(vault map[string]string, family string) (string, error) {
	name := ZaiUserInfoEntry
	if family == BigmodelFamily {
		name = bigmodelUserInfoEntry
	}
	v, ok := vault[name]
	if !ok {
		return "", fmt.Errorf("%w: %s (account identity is derived from it)", ErrNoEntry, name)
	}
	plain, err := DecryptVault(v)
	if err != nil {
		return "", fmt.Errorf("unreadable user_info: %w", err)
	}
	var object map[string]any
	if json.Unmarshal([]byte(plain), &object) != nil {
		return "", errors.New("user_info: unreadable JSON")
	}
	for _, path := range [][]string{{"user_id"}, {"user", "user_id"}, {"id"}} {
		if v := deepText(object, path); v != "" {
			return v, nil
		}
	}
	return "", errors.New("user_info: missing user_id (identity not derived)")
}

// deepText: the text value of a path of keys in a JSON object.
func deepText(object map[string]any, path []string) string {
	var v any = object
	for _, key := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return ""
		}
		v = m[key]
	}
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

// encryptFresh: the encryption of a vault entry, RANDOM IV (AES-256-GCM,
// `enc:v1:<iv>.<tag>.<text>`, same derivation as reading). The machine only
// writes the vault for the completion — EncryptVault remains the
// deterministic vector of the tests.
func encryptFresh(plain string) (string, error) {
	key := sha256.Sum256([]byte(vaultSecret()))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, iv, []byte(plain), nil)
	n := len(sealed) - gcm.Overhead()
	b64 := base64.RawURLEncoding.EncodeToString
	return "enc:v1:" + b64(iv) + "." + b64(sealed[n:]) + "." + b64(sealed[:n]), nil
}
