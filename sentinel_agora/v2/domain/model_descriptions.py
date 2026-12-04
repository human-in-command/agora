"""Catalogue of unbiased model descriptions (ordered from the lightest /
fastest to the smartest / heaviest in each family), equivalence landmarks
(Haiku / Sonnet / Opus) and removal of discarded models (`Argon`).

Pure: no database, no network; feeds both the web interface
(`GET /v2/ui/lancement`, `GET /v2/ui/threads/{id}/lancement`) and the command
`agora postes --modeles` (`GET /v2/postes`).
"""

from __future__ import annotations

import re
from typing import Iterable, Mapping, Optional

RE_EFFORT_SUFFIX = re.compile(r"-(?:low|medium|high|xhigh|max|fast|thinking)$", re.IGNORECASE)
GEMINI_FALLBACK_DEFAULT = "gemini-4-neon-medium"


def key_model_without_account(model_id: Optional[str]) -> str:
    """Normalizes a model identifier to lower case without an account prefix
    (`account:.../GLM-5.4` -> `glm-5.4`), KEEPING any effort suffix
    (`gemini-4-neon-high` -> `gemini-4-neon-high`)."""
    s = (model_id or "").strip()
    if "/" in s:
        s = s.rsplit("/", 1)[-1]
    return s.lower()


def key_base_model(model_id: Optional[str]) -> str:
    """Normalizes a model identifier to its lower-case base without account
    prefix (`account:.../GLM-5.3` -> `glm-5.3`) or effort suffix."""
    s = key_model_without_account(model_id)
    while True:
        suiv = RE_EFFORT_SUFFIX.sub("", s)
        if suiv == s or not suiv:
            break
        s = suiv
    return s


def is_removed_model(model_id: Optional[str]) -> bool:
    """Owner decision: Gemini 4 Argon (the first variant of October 2026,
    overtaken by Neon and Carbon) is removed from the offered catalogue."""
    base = key_base_model(model_id)
    return base == "gemini-4-argon" or base == "gemini-pro-orchestrator-argon"


def without_removed(modeles: Iterable[Mapping],
                 fallback_default: str = GEMINI_FALLBACK_DEFAULT) -> list[dict]:
    """Discards removed models (`est_modele_retire`). If the removed entry had
    `defaut=True` (e.g. an old `gemini-4-argon-high` declaration), moves
    `defaut=True` to `defaut_repli` if present, otherwise to the first
    remaining entry. Keeps the exact keys of each entry."""
    inputs = [dict(m) for m in (modeles or ()) if isinstance(m, Mapping)]
    kept_rows = [m for m in inputs if not is_removed_model(m.get("id"))]
    if not kept_rows:
        return []
    had_default = any(m.get("defaut") for m in inputs)
    has_default = any(m.get("defaut") for m in kept_rows)
    if had_default and not has_default:
        cible = next((m for m in kept_rows if m.get("id") == fallback_default), None)
        if cible is None:
            cible = next((m for m in kept_rows
                          if str(m.get("id") or "").startswith("gemini-4-neon")), kept_rows[0])
        cible["defaut"] = True
    return kept_rows


# Table ordered by increasing `rang` (10 = light/fast -> 40 = heavy top,
# 50 = the reserved level nothing else stands in for, 95 = automatic routing,
# 110 = previous generation).
# Automatic arbitration reads the five levels (10/20/30/40/50) and, one notch
# below each, a model rated slightly under that level's members (29 = a
# coordinator tried after the rank-30 ones). Any other rank inside 10-40
# (32, 34, 35) stays out of arbitration: the model is launched only when named.
_EXACT_SHEETS: dict[str, dict] = {
    # -- Anthropic Claude --
    "claude-haiku-5-5": {
        "rang": 10, "cout": "€", "media": "👁 📄", "repere": None,
        "description": "Petite main ultra-rapide et économique : tri, extraction, routage et vérifications légères.",
    },
    "claude-sonnet-5-5": {
        "rang": 20, "cout": "€€", "media": "👁 📄", "repere": None,
        "description": "Le milieu équilibré : développement courant, analyse de documents et exécution fiable.",
    },
    "claude-opus-5-5": {
        "rang": 30, "cout": "€€€", "media": "👁 📄", "repere": None,
        "description": "Gros cerveau quotidien : ingénierie complexe, refactoring multi-fichiers et sessions longues.",
    },
    "claude-fable-5-2": {
        "rang": 50, "cout": "€€€€", "media": "👁 📄", "repere": "~4 € / passe",
        "description": "Sommet Anthropic : raisonnement profond, esprit critique, synthèse fine et très bon goût graphique/UI — arbitrages exigeants.",
    },
    "claude-fable-5-1": {
        "rang": 51, "cout": "€€€€", "media": "👁 📄", "repere": "très cher",
        "description": "Sommet Anthropic (v5.1) : raisonnement profond, synthèse fine et critique ; préférer Fable 5.2.",
    },
    "claude-fable-5": {
        "rang": 52, "cout": "€€€€", "media": "👁 📄", "repere": "très cher",
        "description": "Sommet Anthropic (v5) : raisonnement profond et synthèse fine ; préférer Fable 5.2.",
    },

    # -- Google Gemini --
    "gemini-4-hydrogen": {
        "rang": 10, "cout": "€", "media": "👁 📄 🎬 🎨", "repere": "≈ Haiku",
        "description": "Petit rapide du quotidien (successeur de Flash) : exécution courante à faible latence.",
    },
    "gemini-4-neon": {
        "rang": 20, "cout": "€€", "media": "👁 📄 🎬 🎨", "repere": "≈ Sonnet",
        "description": "Pilier Gemini 4 (2× plus véloce et plus sobre que Carbon) : medium en agent (20), high en coordinateur (30), xhigh en expert (40).",
    },
    "gemini-4-neon-high": {
        "rang": 30, "cout": "€€", "media": "👁 📄 🎬 🎨", "repere": "coordinateur · ≈ Opus",
        "description": "Coordinateur Gemini 4 (AA Coding 58,6, 2× plus rapide et -25 à -32 % moins cher que Carbon) : orchestration et ingénierie multi-fichiers.",
    },
    "gemini-4-neon-xhigh": {
        "rang": 40, "cout": "€€€", "media": "👁 📄 🎬 🎨", "repere": "expert Google",
        "description": "Expert Gemini 4 (AA Intelligence 61–62, Terminal-Bench 65,2 %) : raisonnement maximal (réserver aux vrais arbitrages, gourmand en quota 5h).",
    },
    "gemini-4-carbon": {
        "rang": 32, "cout": "€€€", "media": "👁 📄 🎬 🎨", "repere": "manuel · archi lourde",
        "description": "Fondation lourde hors arbitrage auto ($4/$20 dès le 01/12, ~55 tok/s) : gardé au choix manuel pour architecture très ambiguë ; préférer Neon (high/xhigh).",
    },
    "gemini-pro-orchestrator-neon": {
        "rang": 34, "cout": "€€", "media": "👁 📄 🎬 🎨", "repere": "hybride Neon",
        "description": "Mode bimodèle couplant un planificateur Neon et Hydrogen à l'exécution pour économiser le quota (à éprouver).",
    },
    "gemini-pro-orchestrator": {
        "rang": 35, "cout": "€€", "media": "👁 📄 🎬 🎨", "repere": "hybride Carbon",
        "description": "Mode bimodèle couplant un planificateur Carbon et Hydrogen à l'exécution pour économiser le quota (à éprouver).",
    },
    "gpt-oss-120b": {
        "rang": 105, "cout": "€", "media": "texte", "repere": "ouvert · 128 k",
        "description": "MoE poids ouverts d'OpenAI (117B / 5,1B actifs) : raisonnement sur contexte court (128 k, texte seul).",
    },

    # -- ZCode (Z.ai) --
    "glm-5.3-flash": {
        "rang": 10, "cout": "€", "media": "👁 🎬", "repere": "léger multimodal",
        "description": "MoE léger et nativement multimodal : lit directement les captures/images à très bas coût, raisonnement limité.",
    },
    "glm-5.4": {
        "rang": 32, "cout": "€", "media": "👁 📄 🎬", "repere": "manuel · code + vision",
        "description": "Exécutant code économique (Loop Transformer, 1 M) : solide multi-fichiers et vision native. Hors arbitrage automatique, à la demande du propriétaire (crédits trop consommés) : se lance en le nommant.",
    },
    "glm-5.3": {
        "rang": 20, "cout": "€", "media": "texte (👁 MCP)", "repere": "≈ Sonnet",
        "description": "Génération GLM précédente, du niveau de Sonnet ; sans vision native (images par MCP).",
    },
    # `glm-5.3-high` is the arbitration identity of GLM 5.3 asked for at
    # effort `high`: the launch resolves it to the plain model id and requests
    # that effort.
    "glm-5.3-high": {
        "rang": 29, "cout": "€", "media": "texte (👁 MCP)", "repere": "coordinateur · un cran sous les titulaires",
        "description": "GLM 5.3 en raisonnement high : coordinateur de second choix, essayé seulement quand les titulaires (rang 30) sont au mur ou proches de leur seuil préventif.",
    },

    # -- Cursor Agent (familles propres) --
    "auto": {
        "rang": 95, "cout": "auto", "media": "variable", "repere": "routage Cursor",
        "description": "Routage automatique de Cursor selon la requête.",
    },
    "composer-2.5": {
        "rang": 12, "cout": "€", "media": "code", "repere": "rapide",
        "description": "Modèle agentique maison de Cursor (base Kimi K2.5) : édition multi-fichiers rapide et bon marché.",
    },
    "composer-2": {
        "rang": 13, "cout": "€", "media": "code", "repere": "rapide",
        "description": "Modèle agentique maison de Cursor : édition multi-fichiers rapide.",
    },
    "gpt-5.6-luna": {
        "rang": 15, "cout": "€", "media": "👁", "repere": "léger",
        "description": "Entrée de gamme OpenAI GPT-5.6 : léger et rapide pour tâches simples.",
    },
    "gpt-5.6-terra": {
        "rang": 25, "cout": "€€", "media": "👁", "repere": "milieu",
        "description": "Milieu de gamme OpenAI GPT-5.6 : polyvalent au quotidien.",
    },
    "gpt-5.6-sol": {
        "rang": 35, "cout": "€€€", "media": "👁", "repere": "lourd",
        "description": "Haut de gamme OpenAI GPT-5.6 : raisonnement lourd et code complexe.",
    },

    # -- xAI Grok Build --
    "grok-build": {
        "rang": 20, "cout": "€€", "media": "👁", "repere": "code",
        "description": "Modèle agentique par défaut de Grok Build (xAI) : édition multi-fichiers et terminal.",
    },
}

_REASON_PREFIXES: tuple[tuple[str, dict], ...] = (
    ("deepseek-v41-flash", {
        "rang": 14, "cout": "€", "media": "👁", "repere": "rapide",
        "description": "MoE DeepSeek très rapide (~6×) avec vision native à très bas coût.",
    }),
    ("deepseek-v4", {
        "rang": 22, "cout": "€", "media": "👁", "repere": "économique",
        "description": "Modèle DeepSeek polyvalent à coût très bas.",
    }),
    ("gpt-5.3-codex", {
        "rang": 26, "cout": "€€", "media": "terminal", "repere": "code",
        "description": "Spécialisé génie logiciel, audit et interactions terminal multi-étapes.",
    }),
    ("gpt-5.4", {
        "rang": 27, "cout": "€€", "media": "👁", "repere": "code",
        "description": "Génération OpenAI GPT-5.4 polyvalente pour code et analyse.",
    }),
    ("gpt-5.5", {
        "rang": 28, "cout": "€€", "media": "👁", "repere": "code",
        "description": "Génération OpenAI GPT-5.5 pour développement et raisonnement.",
    }),
    ("grok-build", _EXACT_SHEETS["grok-build"]),
    ("grok-4.7", {
        "rang": 30, "cout": "€€", "media": "👁", "repere": "code",
        "description": "Modèle xAI orienté code, terminal et usage d'outils au long cours.",
    }),
    ("grok-4.", {
        "rang": 108, "cout": "€€", "media": "👁", "repere": "ancien",
        "description": "Génération xAI précédente ; préférer Grok 4.7.",
    }),
    ("kimi-k2.7-code", {
        "rang": 24, "cout": "€€", "media": "code", "repere": "code",
        "description": "Moonshot Kimi K2.7 Code : navigation de dépôts et tests.",
    }),
    ("kimi-k3", {
        "rang": 34, "cout": "€€€", "media": "👁 🎬", "repere": "lourd",
        "description": "Moonshot Kimi K3 : réflexion profonde et multimodal natif.",
    }),
    ("muse-spark", {
        "rang": 28, "cout": "€€", "media": "👁 📄 🎬", "repere": "sobre",
        "description": "Meta Muse Spark : code long-horizon sobre en appels d'outils.",
    }),
    ("muse-wonder", {
        "rang": 29, "cout": "€€", "media": "👁 📄 🎬", "repere": "mémoire",
        "description": "Meta Muse Wonder : mémoire active et usage d'ordinateur.",
    }),
    ("gemini-3.", {
        "rang": 110, "cout": "€", "media": "👁 📄 🎬", "repere": "ancien",
        "description": "Ancienne génération Gemini 3 supplantée par Gemini 4 (Hydrogen / Neon / Carbon).",
    }),
    ("gemini-2.", {
        "rang": 112, "cout": "€", "media": "👁 📄 🎬", "repere": "ancien",
        "description": "Ancienne génération Gemini 2.5 supplantée par Gemini 4.",
    }),
    ("claude-sonnet-5", {
        "rang": 109, "cout": "héritage", "media": "👁 📄", "repere": "ancien",
        "description": "Génération Claude précédente ; préférer Sonnet 5.5.",
    }),
    ("claude-opus-5.5", _EXACT_SHEETS["claude-opus-5-5"]),
    ("claude-opus-5", {
        "rang": 109, "cout": "héritage", "media": "👁 📄", "repere": "ancien",
        "description": "Génération Claude précédente ; préférer Opus 5.5.",
    }),
    ("claude-", {
        "rang": 111, "cout": "héritage", "media": "👁 📄", "repere": "ancien",
        "description": "Génération Claude précédente gardée pour compatibilité ; préférer la série 5.5 / 5.2.",
    }),
    # -- Mistral Vibe --
    ("mistral-large-4", {
        "rang": 30, "cout": "€€€", "media": "👁", "repere": "1 M · haut Mistral",
        "description": "Haut de gamme Mistral (1 M de contexte) : ingénierie multi-fichiers et raisonnement avancé.",
    }),
    ("mistral-large", {
        "rang": 30, "cout": "€€€", "media": "👁", "repere": "haut Mistral",
        "description": "Haut de gamme Mistral : raisonnement avancé et ingénierie complexe.",
    }),
    ("mistral-medium", {
        "rang": 20, "cout": "€€", "media": "👁", "repere": "milieu Mistral",
        "description": "Milieu de gamme Mistral (256 k) : développement courant, code et analyse.",
    }),
    ("mistral-vibe-cli", {
        "rang": 20, "cout": "€€", "media": "👁", "repere": "agent Mistral Vibe",
        "description": "Modèle agentique Mistral Vibe : développement courant et ingénierie multi-fichiers.",
    }),
    ("devstral-small", {
        "rang": 10, "cout": "€", "media": "code", "repere": "petite main Mistral",
        "description": "Modèle code léger de Mistral : exécution rapide et économique pour tâches ciblées.",
    }),
    ("devstral", {
        "rang": 20, "cout": "€€", "media": "code", "repere": "agent code Mistral",
        "description": "Modèle agentique code de Mistral : édition multi-fichiers et usage d'outils.",
    }),
    ("mistral-small", {
        "rang": 10, "cout": "€", "media": "👁", "repere": "léger Mistral",
        "description": "Modèle léger et rapide de Mistral pour tâches simples et routage.",
    }),
    ("codestral", {
        "rang": 15, "cout": "€", "media": "code", "repere": "code Mistral",
        "description": "Modèle spécialisé code de Mistral : complétion et édition rapide.",
    }),
)


# A model whose identifier says it is free (OpenRouter's `:free` variants):
# rank of the small hands, whatever its family.
_FREE_SUFFIX = ":free"
_FREE_SHEET: dict = {
    "rang": 10, "cout": "gratuit", "media": "variable", "repere": "gratuit",
    "description": "Variante gratuite d'OpenRouter : petite main sans coût, débit limité par jour et par modèle.",
}


def describe_model(model_id: Optional[str]) -> Optional[dict]:
    """Returns `{rang, cout, media, repere, description}` for `modele_id`, or
    None if the model is not listed yet. Looks first for the explicit effort
    variant (`gemini-4-neon-high` -> rank 30, `gemini-4-neon-xhigh` -> rank
    40) before falling back to the base (`gemini-4-neon` -> rank 20)."""
    with_effort = key_model_without_account(model_id)
    if not with_effort:
        return None
    if with_effort.endswith(_FREE_SUFFIX):
        return dict(_FREE_SHEET)
    exacte_effort = _EXACT_SHEETS.get(with_effort)
    if exacte_effort is not None:
        return dict(exacte_effort)
    base = key_base_model(model_id)
    if not base:
        return None
    exacte = _EXACT_SHEETS.get(base)
    if exacte is not None:
        return dict(exacte)
    for pref, welcome_sheet in _REASON_PREFIXES:
        if base.startswith(pref):
            return dict(welcome_sheet)
    return None


def all_keys() -> list[str]:
    """The exact keys of the catalogue (arbitration sweeps the known models by
    family)."""
    return list(_EXACT_SHEETS)


def for_catalog(modeles: Iterable[Mapping]) -> dict[str, dict]:
    """Table `{id: {rang, cout, media, repere, description}}` for the known
    entries of a `modeles` catalogue."""
    out: dict[str, dict] = {}
    for m in modeles or ():
        mid = m.get("id") if isinstance(m, Mapping) else None
        if not isinstance(mid, str) or not mid:
            continue
        d = describe_model(mid)
        if d is not None:
            out[mid] = d
    return out
