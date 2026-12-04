package state

// The files of ~/.agora/ used to be written with French keys. They are now
// written in English; every reader goes through Unmarshal, which still reads
// the former keys (an English key present in the same object wins).

import (
	"bytes"
	"encoding/json"

	"agora/connector/internal/contract"
)

// legacyKeys: former key → key now, across the state files.
var legacyKeys = map[string]string{
	"a_accuser": "to_acknowledge", "abandonnee": "abandoned", "binaire": "binary", "bloque_depuis": "blocked_since",
	"bloque_par": "blocked_by", "cache_ecrit": "cache_write", "cache_lu": "cache_read", "cle": "key",
	"contexte": "context", "contexte_le": "context_at", "debut": "start", "depot": "repository", "detache": "detached",
	"dossier": "folder", "encours": "ongoing", "entree": "input", "erreurs": "errors", "fin_tour": "turn_end",
	"jusque": "until", "lancee_le": "launched_at", "le": "at", "messages_en_vol": "messages_in_flight",
	"mode_vu": "seen_mode", "modele": "model", "modele_pose": "placed_model", "modele_tour": "turn_model",
	"moteur_debut": "engine_start", "moteur_pid": "engine_pid", "motif_abandon": "abandon_reason", "nom": "name",
	"outil": "tool", "premier": "first", "premier_debut": "first_start", "premier_en_vol": "first_in_flight",
	"premier_pid": "first_pid", "raisonnement": "reasoning", "relais_acp": "acp_relay", "session_acp": "acp_session",
	"sortie": "output", "step_avant": "step_before", "step_fin_tour": "turn_end_step", "tenue": "hold",
	"termine": "terminated", "texte": "text", "tour_depuis": "turn_since", "tour_en_vol": "turn_in_flight",
	"tour_persiste": "persisted_turn", "tours": "turns", "unite": "unit", "vue": "view",
}

// userMaps: keys whose value is a map of the user's own names, never renamed.
var userMaps = map[string]bool{"env": true}

// Unmarshal is json.Unmarshal for a state file, former keys included.
func Unmarshal(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var raw any
	if err := d.Decode(&raw); err != nil || d.More() {
		return json.Unmarshal(data, v) // the error of the plain reading
	}
	b, err := json.Marshal(current(raw))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func current(v any) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = current(x[i])
		}
		return x
	case map[string]any:
		out := contract.Renamed(x, legacyKeys)
		for k, y := range out {
			if !userMaps[k] {
				out[k] = current(y)
			}
		}
		return out
	}
	return v
}
