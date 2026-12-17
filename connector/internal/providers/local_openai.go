package providers

// Generic provider for any local OpenAI-compatible inference server configured
// on the machine.
//
// Configuration (`comptes.local` in config.json — either a single object or an
// array of endpoint objects, or `{endpoints: [...]}`):
//   - base_url          (required): base URL of the local server
//   - status_url        (optional): defaults to `<base_url>/status`
//   - token_file        (optional): path to a file containing a bearer token
//   - env_var           (optional): environment variable name holding a bearer token
//   - label             (optional): display name for the account
//   - provider_id       (optional): provider identifier (default "local")
//   - tools             (optional): tools bound to this endpoint (default ["opencode"])
//   - account_key       (optional): explicit stable account key override
//   - cold_start_margin_s (optional): extra startup margin in seconds when warm == false
//
// Polling uses `GET <status_url>` exclusively (zero inference calls) and reads:
//
//	{available, status: "ready"|"busy"|"offline", warm, max_slots, used_slots,
//	 available_slots, models: [{id, context_window, tools, streaming, modalities}]}
//
// Transient 502/503 responses honor `Retry-After` using a short backoff
// (TransientBackoff), completely distinct from 429 daily quota pauses.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/shared/apiv3"
)

const (
	// DefaultLocalProviderID is used when an endpoint does not specify provider_id.
	DefaultLocalProviderID = "local"
	// DefaultColdStartMargin is the extra startup margin applied when warm == false.
	DefaultColdStartMargin = 60 * time.Second
	localMaxTokenLen       = 512
	localStatusTimeout     = 10 * time.Second
)

var reLocalProviderID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

// LocalEndpointConfig describes one configured local OpenAI-compatible server.
type LocalEndpointConfig struct {
	BaseURL         string
	StatusURL       string
	TokenFile       string
	EnvVar          string
	Label           string
	ProviderID      string
	Tools           []string
	AccountKey      string
	ColdStartMargin time.Duration
}

// LocalModel describes one model advertised by a local server's /status endpoint.
type LocalModel struct {
	ID            string   `json:"id"`
	ContextWindow int      `json:"context_window"`
	Tools         bool     `json:"tools"`
	Streaming     bool     `json:"streaming"`
	Modalities    []string `json:"modalities"`
}

// UnmarshalJSON accepts either a canonical model object
// `{id, context_window, tools, streaming, modalities}` or a bare model ID string.
func (m *LocalModel) UnmarshalJSON(data []byte) error {
	var bare string
	if err := json.Unmarshal(data, &bare); err == nil {
		m.ID = strings.TrimSpace(bare)
		return nil
	}
	type localModelAlias LocalModel
	var obj localModelAlias
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	*m = LocalModel(obj)
	return nil
}

// LocalEndpointStatus is the parsed payload of `GET <status_url>`.
type LocalEndpointStatus struct {
	Available      bool         `json:"available"`
	Status         string       `json:"status"` // "ready", "busy", "offline"
	Warm           *bool        `json:"warm,omitempty"`
	MaxSlots       *int         `json:"max_slots,omitempty"`
	UsedSlots      *int         `json:"used_slots,omitempty"`
	AvailableSlots *int         `json:"available_slots,omitempty"`
	Models         []LocalModel `json:"models,omitempty"`
}

// ColdStartMargin returns the extra startup margin to apply when warm == false.
// Returns 0 when warm is nil or true.
func ColdStartMargin(warm *bool, configured time.Duration) time.Duration {
	if warm == nil || *warm {
		return 0
	}
	if configured > 0 {
		return configured
	}
	return DefaultColdStartMargin
}

// StartupDeadline returns baseTimeout extended by the cold-start margin when
// warm == false.
func StartupDeadline(baseTimeout time.Duration, warm *bool, margin time.Duration) time.Duration {
	return baseTimeout + ColdStartMargin(warm, margin)
}

// ParseLocalStatus (pure) validates and normalizes the JSON response from
// `GET <status_url>` without triggering any inference.
func ParseLocalStatus(body []byte) (*LocalEndpointStatus, error) {
	var raw struct {
		Available      *bool        `json:"available"`
		Status         string       `json:"status"`
		Warm           *bool        `json:"warm,omitempty"`
		MaxSlots       *int         `json:"max_slots,omitempty"`
		UsedSlots      *int         `json:"used_slots,omitempty"`
		AvailableSlots *int         `json:"available_slots,omitempty"`
		Models         []LocalModel `json:"models,omitempty"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, errors.New("local status: unreadable JSON")
	}
	st := LocalEndpointStatus{
		Status:         strings.ToLower(strings.TrimSpace(raw.Status)),
		Warm:           raw.Warm,
		MaxSlots:       raw.MaxSlots,
		UsedSlots:      raw.UsedSlots,
		AvailableSlots: raw.AvailableSlots,
		Models:         raw.Models,
	}
	switch st.Status {
	case "ready", "busy", "offline":
	case "":
		if raw.Available != nil && *raw.Available {
			st.Status = "ready"
		} else {
			st.Status = "offline"
		}
	default:
		return nil, fmt.Errorf("local status: unsupported status %q", st.Status)
	}
	if raw.Available != nil {
		st.Available = *raw.Available
	} else {
		st.Available = st.Status == "ready" || st.Status == "busy"
	}
	if st.MaxSlots != nil && *st.MaxSlots <= 0 {
		st.MaxSlots = nil
	}
	if st.UsedSlots != nil && *st.UsedSlots < 0 {
		zero := 0
		st.UsedSlots = &zero
	}
	if st.AvailableSlots == nil && st.MaxSlots != nil && st.UsedSlots != nil {
		avail := *st.MaxSlots - *st.UsedSlots
		if avail < 0 {
			avail = 0
		}
		st.AvailableSlots = &avail
	}
	if st.AvailableSlots != nil && *st.AvailableSlots < 0 {
		zero := 0
		st.AvailableSlots = &zero
	}
	cleanModels := make([]LocalModel, 0, len(st.Models))
	for _, m := range st.Models {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		m.ID = id
		if m.ContextWindow < 0 || m.ContextWindow > contract.MaxModelWindow {
			m.ContextWindow = 0
		}
		cleanModels = append(cleanModels, m)
	}
	st.Models = cleanModels
	return &st, nil
}

// LocalCatalogModels (pure) converts models advertised by `GET <status_url>`
// into connector CatalogModel entries prefixed with `<provider_id>/`.
func LocalCatalogModels(providerID string, models []LocalModel) []contract.CatalogModel {
	prov := normalizeLocalProviderID(providerID)
	out := make([]contract.CatalogModel, 0, len(models))
	seen := make(map[string]bool, len(models))
	for _, m := range models {
		rawID := strings.TrimSpace(m.ID)
		if rawID == "" {
			continue
		}
		fullID := rawID
		if !strings.HasPrefix(fullID, prov+"/") {
			fullID = prov + "/" + fullID
		}
		fullID = contract.Truncate(fullID, 100)
		if seen[fullID] {
			continue
		}
		seen[fullID] = true
		w := m.ContextWindow
		if w < 0 || w > contract.MaxModelWindow {
			w = 0
		}
		out = append(out, contract.CatalogModel{
			ID:     fullID,
			Window: w,
		})
		if len(out) >= contract.MaxModels {
			break
		}
	}
	if len(out) > 0 {
		out[0].Default = true
	}
	return out
}

func normalizeLocalProviderID(id string) string {
	s := strings.ToLower(strings.TrimSpace(id))
	if reLocalProviderID.MatchString(s) {
		return s
	}
	return DefaultLocalProviderID
}

// ParseLocalEndpoints parses `comptes.local` configuration (a single object, an
// array of objects, or `{endpoints: [...]}`) into LocalEndpointConfig entries.
func ParseLocalEndpoints(raw any) []LocalEndpointConfig {
	if raw == nil {
		return nil
	}
	var objs []*pyjson.Object
	switch v := raw.(type) {
	case *pyjson.Object:
		if v == nil {
			return nil
		}
		if list := pyjson.List(v.Get("endpoints")); len(list) > 0 {
			for _, item := range list {
				if o := pyjson.Obj(item); o != nil {
					objs = append(objs, o)
				}
			}
		} else {
			objs = append(objs, v)
		}
	case []any:
		for _, item := range v {
			if o := pyjson.Obj(item); o != nil {
				objs = append(objs, o)
			}
		}
	}

	var out []LocalEndpointConfig
	for _, o := range objs {
		baseURL := strings.TrimRight(objStr(o, "base_url"), "/")
		if baseURL == "" {
			continue
		}
		statusURL := objStr(o, "status_url")
		if statusURL == "" {
			statusURL = baseURL + "/status"
		}
		provID := normalizeLocalProviderID(objStr(o, "provider_id"))
		label := objStr(o, "label")
		if label == "" {
			if provID == DefaultLocalProviderID {
				label = "Local OpenAI"
			} else {
				label = "Local (" + provID + ")"
			}
		}
		tools := texts(o.Get("tools"))
		if len(tools) == 0 {
			tools = []string{"opencode", "pi", "dsh"}
		}
		var margin time.Duration
		if sec, ok := pyjson.Number(o.Get("cold_start_margin_s")); ok && sec > 0 {
			margin = time.Duration(sec * float64(time.Second))
		}
		out = append(out, LocalEndpointConfig{
			BaseURL:         baseURL,
			StatusURL:       statusURL,
			TokenFile:       objStr(o, "token_file"),
			EnvVar:          objStr(o, "env_var"),
			Label:           contract.Truncate(label, 100),
			ProviderID:      provID,
			Tools:           tools,
			AccountKey:      objStr(o, "account_key"),
			ColdStartMargin: margin,
		})
	}
	return out
}

func objStr(o *pyjson.Object, key string) string {
	v := o.Get(key)
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

// LocalOpenAI is the generic provider for local OpenAI-compatible servers.
type LocalOpenAI struct {
	endpoints []LocalEndpointConfig
	client    *http.Client
	now       func() time.Time

	mu       sync.Mutex
	backoffs map[string]*TransientBackoff
}

func newLocalOpenAI(raw any) *LocalOpenAI {
	return &LocalOpenAI{
		endpoints: ParseLocalEndpoints(raw),
		client:    &http.Client{Timeout: localStatusTimeout},
		now:       time.Now,
		backoffs:  map[string]*TransientBackoff{},
	}
}

// NewLocalOpenAI constructs a LocalOpenAI provider from explicit endpoint
// configurations (used by tests and programmatic wiring).
func NewLocalOpenAI(endpoints []LocalEndpointConfig, client *http.Client) *LocalOpenAI {
	if client == nil {
		client = &http.Client{Timeout: localStatusTimeout}
	}
	return &LocalOpenAI{
		endpoints: append([]LocalEndpointConfig(nil), endpoints...),
		client:    client,
		now:       time.Now,
		backoffs:  map[string]*TransientBackoff{},
	}
}

func (*LocalOpenAI) Name() string              { return DefaultLocalProviderID }
func (*LocalOpenAI) Label() string             { return "Local OpenAI" }
func (*LocalOpenAI) WhyNot() map[string]string { return nil }

func (l *LocalOpenAI) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

func (l *LocalOpenAI) backoffFor(key string) *TransientBackoff {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.backoffs == nil {
		l.backoffs = map[string]*TransientBackoff{}
	}
	b := l.backoffs[key]
	if b == nil {
		b = &TransientBackoff{}
		l.backoffs[key] = b
	}
	return b
}

// endpointKey derives a stable, secret-free, IP-free account identifier for an
// endpoint.
func endpointKey(ep LocalEndpointConfig) string {
	if ep.AccountKey != "" {
		if !strings.Contains(ep.AccountKey, ":") {
			return ep.ProviderID + ":" + ep.AccountKey
		}
		return ep.AccountKey
	}
	sum := sha256.Sum256([]byte(ep.ProviderID + "\x00" + ep.BaseURL))
	return "local:" + ep.ProviderID + ":" + hex.EncodeToString(sum[:8])
}

func readEndpointToken(ep LocalEndpointConfig) string {
	if ep.TokenFile != "" {
		if b, err := os.ReadFile(machine.Expand(ep.TokenFile)); err == nil {
			if k := cleanSecret(string(b), localMaxTokenLen); k != "" {
				return k
			}
		}
	}
	if ep.EnvVar != "" {
		if k := cleanSecret(os.Getenv(ep.EnvVar), localMaxTokenLen); k != "" {
			return k
		}
	}
	return ""
}

// PollEndpoint queries `GET <status_url>` without triggering inference.
// On HTTP 502/503, records a short transient backoff honoring Retry-After and
// returns an error without treating it as a 429 daily pause.
func (l *LocalOpenAI) PollEndpoint(ep LocalEndpointConfig) (*LocalEndpointStatus, error) {
	key := endpointKey(ep)
	bo := l.backoffFor(key)
	now := l.clock()
	if wait := bo.Waiting(now); wait > 0 {
		return nil, &contract.Failure{Reason: Reason503, RetryAfter: wait, Code: apiv3.QuotaReadReadFailed}
	}

	req, err := http.NewRequest(http.MethodGet, ep.StatusURL, nil)
	if err != nil {
		return nil, &contract.Failure{Reason: "local status: invalid status_url", Code: apiv3.QuotaReadReadFailed}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", Agent)
	if tok := readEndpointToken(ep); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	client := l.client
	if client == nil {
		client = &http.Client{Timeout: localStatusTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, &contract.Failure{Reason: "local status: server unreachable", Code: apiv3.QuotaReadReadFailed}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))

	if IsTransientHTTPStatus(resp.StatusCode) {
		retryAfter := ReadRetryAfter(resp.Header.Get("Retry-After"), now)
		delay := bo.FailureTransient(now, resp.StatusCode, retryAfter)
		reason := Reason503
		if resp.StatusCode == http.StatusBadGateway {
			reason = Reason502
		}
		return nil, &contract.Failure{Reason: reason, RetryAfter: delay, Code: apiv3.QuotaReadReadFailed}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, &contract.Failure{Reason: fmt.Sprintf("local status: credentials refused (%d)", resp.StatusCode), Code: apiv3.QuotaReadAuthFailed}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &contract.Failure{Reason: fmt.Sprintf("local status: HTTP %d", resp.StatusCode), Code: apiv3.QuotaReadReadFailed}
	}

	st, err := ParseLocalStatus(body)
	if err != nil {
		return nil, &contract.Failure{Reason: err.Error(), Code: apiv3.QuotaReadReadFailed}
	}
	bo.Success()
	return st, nil
}

// MachineAccounts polls each configured local endpoint's status_url (zero
// inference) and returns a LocalAccount of type "local" with live slot/warm
// metadata and model catalog. Unreachable endpoints are still reported with
// status "offline" and available=false.
func (l *LocalOpenAI) MachineAccounts() ([]contract.LocalAccount, error) {
	if len(l.endpoints) == 0 {
		return nil, nil
	}
	out := make([]contract.LocalAccount, 0, len(l.endpoints))
	for _, ep := range l.endpoints {
		key := endpointKey(ep)
		acc := contract.LocalAccount{
			// The provider of a local account is always "local"; the
			// endpoint's id stays in the account key (endpointKey) and in
			// the models' prefix, never sent as the provider.
			Provider:    DefaultLocalProviderID,
			Label:       ep.Label,
			Type:        "local",
			BillingTier: "local",
			Tools:       append([]string(nil), ep.Tools...),
			Conf:        map[string]any{"key": key},
		}
		st, err := l.PollEndpoint(ep)
		if err != nil {
			acc.LocalStatus = &contract.LocalAccountStatus{
				Available: false,
				Status:    "offline",
			}
			out = append(out, acc)
			continue
		}
		acc.LocalStatus = &contract.LocalAccountStatus{
			Available:      st.Available,
			Status:         st.Status,
			Warm:           st.Warm,
			MaxSlots:       st.MaxSlots,
			UsedSlots:      st.UsedSlots,
			AvailableSlots: st.AvailableSlots,
		}
		acc.Models = LocalCatalogModels(ep.ProviderID, st.Models)
		acc.ColdStartMargin = ColdStartMargin(st.Warm, ep.ColdStartMargin)
		out = append(out, acc)
	}
	return out, nil
}

// Identifier returns the stable, secret-free, IP-free key of the local account.
func (*LocalOpenAI) Identifier(c contract.LocalAccount) string {
	s, _ := c.Conf["key"].(string)
	return s
}

var _ contract.Provider = (*LocalOpenAI)(nil)
