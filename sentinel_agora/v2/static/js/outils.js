/*
 * Agora v2 — outils.js: the sheet of each tool, what the interface displays of it. DERIVED
 * from `sentinel_agora/v2/domain/tools.py` (the only source, where the meaning of each
 * field and what only the server reads also live): do not edit by hand, but edit the sheet,
 * then
 *   python -m sentinel_agora.v2.domain.tools --ecrire
 */

export const OUTILS = {
  "claude-code": {"famille": "claude", "nom": "Claude Code", "icone": "claude", "fournisseur": "anthropic", "releve_auto": true},
  "codex": {"famille": "codex", "nom": "Codex", "icone": "codex", "fournisseur": "openai"},
  "claude-desktop": {"famille": "claude", "nom": "Claude (application)", "icone": "claude"},
  "cursor": {"nom": "Cursor", "icone": "cursor"},
  "cursor-ide": {"famille": "cursor", "nom": "Cursor (IDE)", "icone": "cursor", "fournisseur": "cursor"},
  "cursor-agent": {"famille": "cursor", "nom": "Cursor", "icone": "cursor", "fournisseur": "cursor"},
  "copilot": {"nom": "Copilot"},
  "gemini": {"famille": "gemini", "nom": "Gemini", "icone": "gemini", "fournisseur": "google", "releve_auto": true},
  "opencode": {"famille": "opencode", "nom": "OpenCode", "icone": "autre", "compte": "openrouter", "fournisseur": "openrouter", "releve_auto": true},
  "vibe": {"famille": "vibe", "nom": "Mistral Vibe", "icone": "autre", "compte": "mistral", "fournisseur": "mistral", "releve_auto": true},
  "grok": {"famille": "grok", "nom": "Grok Build", "icone": "autre", "compte": "xai", "fournisseur": "xai", "releve_auto": true},
  "application": {"nom": "application", "nom_libre": true},
  "zcode": {"famille": "zcode", "nom": "ZCode", "icone": "zcode", "fournisseur": "zai", "releve_auto": true}
};

export const FAMILLES = {
  "claude": {"outil_effort": "claude-code"},
  "codex": {"outil_effort": "codex"},
  "vibe": {"outil_effort": "vibe"}
};

export const ICONES = {
  "claude": {"compte": "claude"},
  "cursor": {"compte": "groupe"},
  "zcode": {"compte": "glm"},
  "codex": {"compte": "openai"},
  "gemini": {"compte": "google"},
  "autre": {"compte": "autre"}
};

export const COMPTES = {
  "claude": "Claude",
  "glm": "GLM",
  "groupe": "Cursor",
  "openai": "OpenAI",
  "google": "Google",
  "openrouter": "OpenRouter",
  "mistral": "Mistral",
  "xai": "xAI",
  "autre": "autre compte"
};
