package claude

import (
	"testing"
	"time"
)

func TestReconnectionRequired(t *testing.T) {
	since := time.UnixMilli(1792011350812)
	with := []byte(`{"claudeAiOauth":{"accessToken":"x"}}`)
	without := []byte(`{"claudeAiOauth":{}}`)
	requires := []byte(`{"status":"auth_required","since":1792011350812}`)
	for _, c := range []struct {
		name               string
		status, credential []byte
		modTime            time.Time
		want               bool
	}{
		{"rien d'écrit", nil, nil, time.Time{}, false},
		{"statut ok", []byte(`{"status":"ok"}`), with, since.Add(time.Hour), false},
		{"exigé, identifiants plus vieux : reconnexion", requires, with, since.Add(-time.Hour), true},
		{"exigé, identifiants réécrits après : périmé (cas du 15/10)", requires, with, since.Add(10 * time.Hour), false},
		{"exigé, identifiants absents", requires, nil, time.Time{}, true},
		{"exigé sans date", []byte(`{"status":"auth_required"}`), with, since, true},
		{"jeton absent sans statut (message de l'incident)", nil, without, since, true},
		{"statut illisible : pas de fausse alerte", []byte(`{`), with, since, false},
	} {
		if g := ReconnectionRequired(c.status, c.credential, c.modTime); g != c.want {
			t.Errorf("%s : %v, attendu %v", c.name, g, c.want)
		}
	}
}
