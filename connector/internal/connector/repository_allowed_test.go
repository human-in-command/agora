package connector

import "testing"

// The list of ZCode repositories, carried by the connector.
func TestRepositoryAllowed(t *testing.T) {
	d := t.TempDir()
	c := &Connector{states: map[string]string{}, repos: map[string]repos{}}
	if _, known := c.RepositoryAllowed("zcode", "x", d); known {
		t.Error("sans liste : inconnu")
	}
	c.repos["zcode"] = repos{paths: map[string]string{"x": d}}
	if p, known := c.RepositoryAllowed("zcode", "x", d+"/sous"); !p || !known {
		t.Error("dépôt de la liste refusé")
	}
	if p, _ := c.RepositoryAllowed("zcode", "y", d); p {
		t.Error("dépôt hors liste permis")
	}
	if p, _ := c.RepositoryAllowed("zcode", "x", "/ailleurs"); p {
		t.Error("même nom, autre dossier : permis")
	}
	c.states["zcode"] = "exclu"
	if p, known := c.RepositoryAllowed("zcode", "x", d); p || !known {
		t.Error("outil exclu : permis")
	}
}
