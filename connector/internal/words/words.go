// Package words is the only place where the French words of the commands and
// of the texts served to agents meet the English values of the server
// contract. Each domain maps the word used here to the value on the wire; a
// word a domain does not list is the same on both sides.
package words

// Domains of values, named after what they describe.
const (
	ThreadState  = "thread state"
	ThreadTier   = "thread tier"
	Access       = "thread access"
	MandateMode  = "mandate mode"
	Presence     = "presence"
	RequestState = "request state"
	RequestList  = "request list"
	WakeupState  = "wake-up state"
	ActionState  = "action state"
	Display      = "display"
	DeckKind     = "deck kind"
	BlockChange  = "block operation"
	MetricState  = "metric state"
	MetricNature = "metric nature"
	LaunchLevel  = "launch level"
	Isolation    = "isolation"
	Inventory    = "inventory state"
	Window       = "quota window"
	Welcome      = "welcome access"
	BlockType    = "block type"

	RepositorySource   = "repository source"
	EndMode            = "end mode"
	EndKey             = "end key"
	PermissionDecision = "permission decision"
	PermissionState    = "permission state"
	ReconnectStep      = "reconnect step"
	BreadcrumbKind     = "breadcrumb kind"
	WakeMode           = "wake mode"
	EndReason          = "session end reason"
	NameState          = "installation name state"
)

var domains = map[string]map[string]string{
	ThreadState:  {"ouvert": "open", "ferme": "closed", "archive": "archived"},
	ThreadTier:   {"frais": "fresh", "tiede": "warm", "froid": "cold", "archive": "archived"},
	Access:       {"libre": "free"},
	MandateMode:  {"flottant": "floating", "fixe": "fixed"},
	Presence:     {"disponible": "available", "occupee": "busy", "absente": "away"},
	RequestState: {"en_attente": "pending", "recu": "received", "en_cours": "in_progress", "fini": "done"},
	RequestList:  {"ouvertes": "open", "toutes": "all"},
	WakeupState:  {"actif": "active", "fini": "done", "retire": "withdrawn", "arrete": "stopped"},
	ActionState: {"demandee": "requested", "refusee": "rejected", "en_cours": "in_progress",
		"faite": "done", "echouee": "failed", "annulee": "cancelled"},
	Display:  {"ligne": "inline", "grand": "large"},
	DeckKind: {"lire": "read", "trancher": "decide"},
	BlockChange: {"ajout": "add", "modification": "edit", "deplacement": "move", "archivage": "archive",
		"statut": "status", "restauration": "restore"},
	MetricState:  {"echec": "failed"},
	MetricNature: {"remplissage": "fill", "cumul": "cumulative"},
	LaunchLevel:  {"petite-main": "helper", "coordinateur": "coordinator"},
	Isolation:    {"aucune": "none"},
	Inventory:    {"detecte": "detected", "confirme": "confirmed", "exclu": "excluded"},
	Window:       {"semaine": "week"},
	Welcome:      {"commande": "command"},
	BlockType:    {"texte": "text", "piece": "attachment"},

	RepositorySource:   {"racine": "root"},
	EndMode:            {"hors_lancement": "outside_launch", "lancement": "launch"},
	EndKey:             {"cle": "key", "lancement": "launch"},
	PermissionDecision: {"autoriser": "allow", "refuser": "deny"},
	PermissionState: {"ouverte": "open", "autorisee": "allowed", "refusee": "denied", "expiree": "expired",
		"retiree": "withdrawn", "repondue_ailleurs": "answered_elsewhere"},
	ReconnectStep: {"demande": "request", "lien": "link", "fait": "done", "echoue": "failed",
		"annule": "cancelled", "expire": "expired"},
	BreadcrumbKind: {"signe": "life_sign", "relance": "restart"},
	WakeMode:       {"poussee": "push", "sondage": "poll"},
	EndReason: {"detachee": "detached", "expiree": "expired", "jeton_revoque": "token_revoked",
		"relancee": "restarted"},
	NameState: {"libre": "free", "existe": "exists", "liee": "linked"},
}

// Wire returns the value to send for a word typed or kept here. Anything that
// is not a listed word is returned as it is.
func Wire(domain string, v any) any {
	if s, ok := v.(string); ok {
		if w, ok := domains[domain][s]; ok {
			return w
		}
	}
	return v
}

// Local returns the word to show or keep for a value read from the server.
// Anything that is not a listed value is returned as it is.
func Local(domain string, v any) any {
	if s, ok := v.(string); ok {
		for word, w := range domains[domain] {
			if w == s {
				return word
			}
		}
	}
	return v
}
