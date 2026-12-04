package installation

// `~/.agora/config.json` (formerly `poste.json`): Agora's address and the
// local settings. The installation writes the address there, and the
// excluded environments in `decouverte.exclusions` (absolute paths:
// discovery no longer goes down into them, `machine.IsExcluded`).

import (
	"errors"
	"os"

	"agora/connector/internal/config"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

func readConf(path string) (*pyjson.Object, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return pyjson.New(), nil
	}
	if err != nil {
		return nil, err
	}
	v, err := pyjson.Load(b)
	if err != nil || pyjson.Obj(v) == nil {
		return nil, errors.New("objet JSON attendu")
	}
	return config.Internal(pyjson.Obj(v)), nil
}

func writeConf(path string, conf *pyjson.Object) error {
	return machine.WriteAtomic(path, config.Encode(conf), 0o600)
}

// AddExclusions: `decouverte.exclusions` completed with the given paths
// (the default exclusions kept if the configuration had none). Returns true
// if the configuration changed.
func AddExclusions(conf *pyjson.Object, paths []string) bool {
	if len(paths) == 0 {
		return false
	}
	d := pyjson.Obj(conf.Get("decouverte"))
	if b, ok := conf.Get("decouverte").(bool); ok && !b {
		return false // discovery turned off: nothing to exclude
	}
	if d == nil {
		d = pyjson.New()
	}
	var current []any
	if l := pyjson.List(d.Get("exclusions")); d.Get("exclusions") != nil {
		current = append(current, l...)
	} else {
		for _, e := range machine.Exclusions {
			current = append(current, e)
		}
	}
	change := false
	for _, c := range paths {
		already := false
		for _, a := range current {
			if s, _ := a.(string); s == c {
				already = true
			}
		}
		if !already {
			current = append(current, c)
			change = true
		}
	}
	if change {
		d.Set("exclusions", current)
		conf.Set("decouverte", d)
	}
	return change
}

// home: the machine's home directory (machine.PersonalFolder).
func home() string { return machine.PersonalFolder() }

// LocalService: pointer 1 (a single implementation, in `machine`).
func LocalService(m contract.Machine) contract.Service { return m.Service() }

// WithoutActivation: AGORA_SANS_SYSTEMCTL=1 (machine.WithoutActivation).
func WithoutActivation() bool { return machine.WithoutActivation() }
