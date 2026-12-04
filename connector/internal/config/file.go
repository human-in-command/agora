package config

// config.json is written with English keys. The code keeps working with the
// keys of the former form (Internal): this file is the only place where the
// two meet. A file of either form is read; an English key wins over the former
// one. The file is only rewritten when its content changes, so that a machine
// rolled back to a previous binary finds it as it left it.

import "agora/connector/internal/pyjson"

// shape: how an object of config.json translates.
type shape struct {
	keys     map[string]string // key in the file → key in the code
	children map[string]*shape // by key in the code
	each     *shape            // the values of a map whose keys are names, or the items of a list
}

var toolShape = &shape{
	keys: map[string]string{"binary": "binaire", "repositories": "depots", "models": "modeles",
		"dead_after_min": "morte_apres_min"},
	children: map[string]*shape{"modeles": {each: &shape{keys: map[string]string{"label": "libelle",
		"default": "defaut", "window": "fenetre"}}}},
}

var accountShape = &shape{keys: map[string]string{"binary": "binaire", "label": "libelle", "tools": "outils",
	"credentials": "identifiants", "zcode_credentials": "identifiants_zcode"}}

var fileShape = &shape{
	keys: map[string]string{"tools": "outils", "accounts": "comptes", "delivery": "livraison",
		"discovery": "decouverte", "metrics": "mesures", "publication_key": "cle_publication",
		"publication_keys": "cles_publication", "quotas_every_s": "quotas_toutes_les_s"},
	children: map[string]*shape{
		"outils":     {each: toolShape},
		"comptes":    {each: accountShape},
		"decouverte": {keys: map[string]string{"roots": "racines", "depth": "profondeur"}},
		"mesures":    {keys: map[string]string{"every_s": "toutes_les_s"}},
	},
}

// Internal: the configuration read from the file, as the code reads it.
func Internal(file *pyjson.Object) *pyjson.Object {
	o, _ := translate(file, fileShape, true).(*pyjson.Object)
	return o
}

// FileForm: the configuration of the code, as it is written.
func FileForm(conf *pyjson.Object) *pyjson.Object {
	o, _ := translate(conf, fileShape, false).(*pyjson.Object)
	return o
}

// Encode: the content of config.json.
func Encode(conf *pyjson.Object) []byte {
	return []byte(pyjson.Dumps(FileForm(conf), 1) + "\n")
}

func translate(v any, s *shape, reading bool) any {
	if s == nil {
		return v
	}
	if l, ok := v.([]any); ok {
		out := make([]any, len(l))
		for i, x := range l {
			out[i] = translate(x, s.each, reading)
		}
		return out
	}
	o, ok := v.(*pyjson.Object)
	if !ok || o == nil {
		return v
	}
	names := s.keys
	if !reading {
		names = make(map[string]string, len(s.keys))
		for file, code := range s.keys {
			names[code] = file
		}
	}
	out := pyjson.New()
	for _, k := range o.Keys() {
		name, renamed := names[k]
		if !renamed {
			name = k
			// reading: a former key whose English one is there too is dropped.
			if reading && shadowed(o, s, k) {
				continue
			}
		}
		code := name
		if !reading {
			code = k
		}
		child := s.children[code]
		if child == nil {
			child = s.each
		}
		out.Set(name, translate(o.Get(k), child, reading))
	}
	return out
}

func shadowed(o *pyjson.Object, s *shape, former string) bool {
	for file, code := range s.keys {
		if code == former && o.Has(file) {
			return true
		}
	}
	return false
}
