/*
 * Odea — outils.js: metadata for each supported AI coding tool displayed by the UI.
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
  "opencode": {"famille": "opencode", "nom": "OpenCode", "icone": "opencode", "compte": "openrouter", "fournisseur": "openrouter", "releve_auto": true},
  "pi": {"famille": "pi", "nom": "Pi", "icone": "pi", "compte": "openrouter", "fournisseur": "openrouter", "releve_auto": true},
  "dsh": {"famille": "dsh", "nom": "DeepSeek Harness", "icone": "dsh", "compte": "openrouter", "fournisseur": "openrouter", "releve_auto": true},
  "vibe": {"famille": "vibe", "nom": "Mistral Vibe", "icone": "vibe", "compte": "mistral", "fournisseur": "mistral", "releve_auto": true},
  "grok": {"famille": "grok", "nom": "Grok Build", "icone": "grok", "compte": "xai", "fournisseur": "xai", "releve_auto": true},
  "application": {"nom": "application", "nom_libre": true},
  "zcode": {"famille": "zcode", "nom": "ZCode", "icone": "zcode", "fournisseur": "zai", "releve_auto": true}
};

/** The tools Odea connects, by the name people know (those a provider runs), each once. */
export function connectableTools() {
  return [...new Set(Object.values(OUTILS).filter((f) => f.fournisseur).map((f) => f.nom.replace(/ \(.*\)$/, '')))];
}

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
  "opencode": {"compte": "openrouter"},
  "pi": {"compte": "openrouter"},
  "dsh": {"compte": "openrouter"},
  "vibe": {"compte": "mistral"},
  "grok": {"compte": "xai"},
  "autre": {"compte": "autre"}
};

export const COMPTES = {
  "claude": "Claude",
  "glm": "GLM",
  "groupe": "Cursor",
  "openai": "OpenAI",
  "google": "Google",
  "openrouter": "OpenRouter",
  "opencode": "OpenCode Zen",
  "mistral": "Mistral",
  "xai": "xAI",
  "autre": "autre compte"
};

const PROVIDERS = {
  "anthropic": "Claude",
  "google": "Google",
  "zai": "GLM",
  "openai": "OpenAI",
  "cursor": "Cursor",
  "openrouter": "OpenRouter",
  "opencode": "OpenCode Zen",
  "kilo": "Kilo Gateway",
  "requesty": "Requesty",
  "mistral": "Mistral",
  "xai": "xAI",
  "deepseek": "DeepSeek",
  "groq": "Groq",
  "local": "Local",
  "ollama": "Ollama",
  "lmstudio": "LM Studio",
  "vllm": "vLLM"
};

/** The name of a provider, as the filters and the charts write it. */
export function providerName(provider) {
  return PROVIDERS[provider] || String(provider || '');
}

/** Display name of a CLI tool identifier ("claude-code" -> "Claude Code"). */
export function toolDisplayName(tool) {
  const key = String(tool || '').trim();
  if (!key) return '';
  return (Object.hasOwn(OUTILS, key) && OUTILS[key].nom) || key;
}

/**
 * Formats a `subscription · tool` pair cleanly, avoiding duplication when both sides share
 * the exact same display name (e.g. Cursor).
 */
export function subscriptionToolPair(subscription, tool) {
  const sub = String(subscription || '').trim();
  const tl = toolDisplayName(tool);
  if (sub && tl) {
    return sub.toLowerCase() === tl.toLowerCase() ? sub : `${sub} · ${tl}`;
  }
  return sub || tl || '';
}
