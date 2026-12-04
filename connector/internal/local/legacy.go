package local

// Everything that knows the first version of the local protocol, whose
// envelope, signal names and payloads were French. Two situations mix the two:
//   - a newer binary reaches an older service still running (between the swap
//     of the binary and the restart, or to ask it to stop): the request is
//     translated and sent again, the response is translated back;
//   - an older process still in memory (the updater verifying the restarted
//     service, an idle watch) reaches a newer service.

import (
	"encoding/json"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

const legacyVersion = 1

// legacySignals: older name → name now.
var legacySignals = map[string]string{
	"demarrer": contract.SignalStart, "attendre": contract.SignalWait, "arreter": contract.SignalStop,
	"tours_en_vol": contract.SignalTurnsInFlight, "suspendre_livraison": contract.SignalSuspendDelivery,
	"lever_livraison": contract.SignalLiftDelivery, "outils": contract.SignalTools,
	"zcode_depot": contract.SignalZCodeRepository, "gemini_cale": contract.SignalGeminiShim,
}

// legacyMoments: older moment of the gemini shim → now.
var legacyMoments = map[string]string{
	"avant-outil": contract.GeminiBeforeTool, "apres-invocation": contract.GeminiAfterInvocation,
}

// legacyPayload: keys of the signal payloads, older → now.
var legacyPayload = merge(contract.LegacySignalKeys, map[string]string{
	"demande_id": "request_id", "nom_outil": "tool_name", "entree": "input",
	"entree_coupee": "input_truncated", "entree_sha256": "input_sha256", "depuis": "since",
	"expire_le": "expires_on", "indices": "hints", "maj": "update", "raison": "reason", "pour": "for",
})

// legacyResponse: keys of the responses, older → now.
var legacyResponse = map[string]string{
	"sortie": "output", "connecteur": "connector", "signaux": "signals", "tours": "turns",
	"refus": "refusal", "servie": "served", "livraison": "delivery", "detachement": "detachment",
	"outils": "tools", "perimes": "stale", "autorise": "allowed", "raison": "reason", "motif": "reason",
	"sous_agent": "subagent", "entree_sha256": "input_sha256", "etat": "state",
}

// legacyViews: keys inside the views of the tools and of the stale files.
var legacyViews = map[string]string{
	"outil": "tool", "etat": "state", "installe": "installed", "binaire": "binary",
	"binaire_configure": "configured_binary", "lancer": "launch", "terminer": "terminate",
	"oui": "yes", "raison": "reason", "genre": "kind", "chemin": "path", "lignes": "lines",
	"motifs": "reasons", "outils": "tools",
}

// legacyValues: by key (name now), older value → now.
var legacyValues = map[string]map[string]string{
	"decision": {"autoriser": "allow", "refuser": "deny"},
	"state": {"detecte": "detected", "confirme": "confirmed", "exclu": "excluded", "ouverte": "open",
		"autorisee": "allowed", "refusee": "denied", "expiree": "expired", "retiree": "withdrawn",
		"repondue_ailleurs": "answered_elsewhere"},
}

func merge(a, b map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range []map[string]string{a, b} {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func inverse(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[v] = k
	}
	return out
}

// translated: the word for v, v itself if the table does not list it.
func translated(v any, table map[string]string) any {
	if s, ok := v.(string); ok {
		if w, ok := table[s]; ok {
			return w
		}
	}
	return v
}

func translatedList(v any, table map[string]string) any {
	l, ok := v.([]any)
	if !ok {
		return v
	}
	out := make([]any, len(l))
	for i, x := range l {
		out[i] = translated(x, table)
	}
	return out
}

// olderRequest: a ping or a signal in the words of the first version. false:
// an agent's command, which has no translation (its arguments changed).
func olderRequest(req map[string]any, version int64) (map[string]any, bool) {
	name, _ := req["command"].(string)
	signal, present := req["signal"]
	if name != "ping" && !present {
		return nil, false
	}
	name = translated(name, inverse(legacySignals)).(string)
	out := map[string]any{"v": version, "commande": name}
	if present {
		out["signal"] = signal
		if m, ok := signal.(map[string]any); ok && m != nil {
			s := contract.Renamed(m, inverse(legacyPayload))
			if a, ok := s["acces"].(string); ok {
				s["acces"] = contract.AccessFromWire(a)
			}
			if name == "gemini_cale" {
				s["nom"] = translated(s["nom"], inverse(legacyMoments))
			}
			out["signal"] = s
		}
	}
	return out, true
}

// fromOlderResponse translates the response of an older service; a response
// already in the words of now is returned as it is.
func fromOlderResponse(r map[string]any) map[string]any {
	if _, ok := r["output"]; ok {
		return r
	}
	if _, ok := r["sortie"]; !ok {
		return r
	}
	out := contract.Renamed(r, legacyResponse)
	for _, k := range []string{"tools", "stale"} {
		if v, ok := out[k]; ok {
			out[k] = renameView(v)
		}
	}
	for k, values := range legacyValues {
		if v, ok := out[k]; ok {
			out[k] = translated(v, values)
		}
	}
	if v, ok := out["signals"]; ok {
		out["signals"] = translatedList(v, legacySignals)
	}
	return out
}

func renameView(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, y := range x {
			out[i] = renameView(y)
		}
		return out
	case map[string]any:
		out := contract.Renamed(x, legacyViews)
		for k, y := range out {
			out[k] = renameView(y)
		}
		if s, ok := out["state"]; ok {
			out["state"] = translated(s, legacyValues["state"])
		}
		return out
	}
	return v
}

// olderVersion: is the response the version refusal of a service speaking an
// older protocol than `current`, and which one?
func olderVersion(rep Response, current int64) (int64, bool) {
	n, ok := rep["v"].(json.Number)
	if !ok || rep.Code(0) == 0 || !strings.HasPrefix(rep.Output(), "refus version") {
		return 0, false
	}
	v, err := n.Int64()
	return v, err == nil && v > 0 && v < current
}

// SendCompat is Send for a ping or a signal: a service speaking an older
// protocol is asked again in its own words.
func SendCompat(m contract.Machine, address string, req map[string]any, lim Limits) (Response, error) {
	return askAgain(req, func(query map[string]any) (Response, error) { return Send(m, address, query, lim) })
}

// askAgain: SendCompat over any exchange.
func askAgain(req map[string]any, exchange func(map[string]any) (Response, error)) (Response, error) {
	rep, err := exchange(req)
	if err != nil {
		return rep, err
	}
	current, _ := pyjson.Int(req["v"])
	if v, ok := olderVersion(rep, current); ok {
		if older, ok := olderRequest(req, v); ok {
			return exchange(older)
		}
	}
	return rep, nil
}

// newerRequest: a request of an older caller, as the service reads it. Only
// the ping and the idle watch are served (accepted as the current version);
// anything else keeps its version and is refused for it. false: not an older
// request, returned as it is.
func newerRequest(req map[string]any, current int) (map[string]any, bool) {
	name, ok := req["commande"].(string)
	if _, now := req["command"]; now || !ok {
		return req, false
	}
	name = translated(name, legacySignals).(string)
	out := map[string]any{"v": req["v"], "command": name}
	if s, ok := req["signal"].(map[string]any); ok {
		out["signal"] = contract.Renamed(s, legacyPayload)
	}
	if pyjson.Equal(req["v"], int64(legacyVersion)) && (name == "ping" || name == contract.SignalWait) {
		out["v"] = json.Number(pyjson.Str(current))
	}
	return out, true
}

// toOlderResponse: the response to an older caller, in its words.
func toOlderResponse(rep *pyjson.Object) *pyjson.Object {
	back := map[string]string{"output": "sortie", "connector": "connecteur", "signals": "signaux"}
	out := pyjson.New()
	for _, k := range rep.Keys() {
		v := rep.Get(k)
		if k == "signals" {
			v = translatedList(v, inverse(legacySignals))
		}
		out.Set(translated(k, back).(string), v)
	}
	return out
}
