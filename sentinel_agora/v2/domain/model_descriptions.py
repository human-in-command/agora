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
        "description": "Ultra-fast, economical helper: triage, extraction, routing, and lightweight checks.",
    },
    "claude-sonnet-5-5": {
        "rang": 20, "cout": "€€", "media": "👁 📄", "repere": None,
        "description": "Balanced workhorse: routine development, document analysis, and reliable execution.",
    },
    "claude-opus-5-5": {
        "rang": 30, "cout": "€€€", "media": "👁 📄", "repere": None,
        "description": "Daily heavy hitter: complex engineering, multi-file refactoring, and long sessions.",
    },
    "claude-fable-5-2": {
        "rang": 50, "cout": "€€€€", "media": "👁 📄", "repere": "~€4 / pass",
        "description": "Anthropic flagship: deep reasoning, critical thinking, fine synthesis, and strong UI/visual taste — demanding trade-offs.",
    },
    "claude-fable-5-1": {
        "rang": 51, "cout": "€€€€", "media": "👁 📄", "repere": "very expensive",
        "description": "Anthropic flagship (v5.1): deep reasoning, fine synthesis, and critique; prefer Fable 5.2.",
    },
    "claude-fable-5": {
        "rang": 52, "cout": "€€€€", "media": "👁 📄", "repere": "very expensive",
        "description": "Anthropic flagship (v5): deep reasoning and fine synthesis; prefer Fable 5.2.",
    },

    # -- Google Gemini --
    "gemini-4-hydrogen": {
        "rang": 10, "cout": "€", "media": "👁 📄 🎬 🎨", "repere": "≈ Haiku",
        "description": "Fast daily helper (successor to Flash): routine low-latency execution.",
    },
    "gemini-4-neon": {
        "rang": 20, "cout": "€€", "media": "👁 📄 🎬 🎨", "repere": "≈ Sonnet",
        "description": "Gemini 4 workhorse (2× faster and leaner than Carbon): medium for agent (20), high for coordinator (30), xhigh for expert (40).",
    },
    "gemini-4-neon-high": {
        "rang": 30, "cout": "€€", "media": "👁 📄 🎬 🎨", "repere": "coordinator · ≈ Opus",
        "description": "Gemini 4 coordinator (AA Coding 58.6, 2× faster and 25–32% cheaper than Carbon): orchestration and multi-file engineering.",
    },
    "gemini-4-neon-xhigh": {
        "rang": 40, "cout": "€€€", "media": "👁 📄 🎬 🎨", "repere": "Google expert",
        "description": "Gemini 4 expert (AA Intelligence 61–62, Terminal-Bench 65.2%): peak reasoning (reserve for hard trade-offs, heavy on 5h quota).",
    },
    "gemini-4-carbon": {
        "rang": 32, "cout": "€€€", "media": "👁 📄 🎬 🎨", "repere": "manual · heavy arch",
        "description": "Heavy foundation model outside auto arbitration ($4/$20 from 01/12, ~55 tok/s): kept for manual selection on highly ambiguous architecture; prefer Neon (high/xhigh).",
    },
    "gemini-pro-orchestrator-neon": {
        "rang": 34, "cout": "€€", "media": "👁 📄 🎬 🎨", "repere": "Neon hybrid",
        "description": "Dual-model mode pairing a Neon planner with Hydrogen execution to save quota (experimental).",
    },
    "gemini-pro-orchestrator": {
        "rang": 35, "cout": "€€", "media": "👁 📄 🎬 🎨", "repere": "Carbon hybrid",
        "description": "Dual-model mode pairing a Carbon planner with Hydrogen execution to save quota (experimental).",
    },
    "gpt-oss-120b": {
        "rang": 105, "cout": "€", "media": "text", "repere": "open · 128k",
        "description": "OpenAI open-weights MoE (117B / 5.1B active): reasoning on short context (128k, text only).",
    },

    # -- ZCode (Z.ai) --
    "glm-5.3-flash": {
        "rang": 10, "cout": "€", "media": "👁 🎬", "repere": "light multimodal",
        "description": "Lightweight natively multimodal MoE: reads screenshots/images directly at very low cost, limited reasoning.",
    },
    "glm-5.4": {
        "rang": 32, "cout": "€", "media": "👁 📄 🎬", "repere": "manual · code + vision",
        "description": "Economical code executor (Loop Transformer, 1M): solid multi-file editing and native vision. Outside auto arbitration by owner choice (high credit burn): launch by name.",
    },
    "glm-5.3": {
        "rang": 20, "cout": "€", "media": "text (👁 MCP)", "repere": "≈ Sonnet",
        "description": "Previous GLM generation, Sonnet-class; no native vision (images via MCP).",
    },
    # `glm-5.3-high` is the arbitration identity of GLM 5.3 asked for at
    # effort `high`: the launch resolves it to the plain model id and requests
    # that effort.
    "glm-5.3-high": {
        "rang": 29, "cout": "€", "media": "text (👁 MCP)", "repere": "coordinator · one notch below primaries",
        "description": "GLM 5.3 at high reasoning: second-choice coordinator, tried only when primaries (rank 30) hit their wall or preventive threshold.",
    },

    # -- Cursor Agent (in-house families) --
    "auto": {
        "rang": 95, "cout": "auto", "media": "variable", "repere": "Cursor routing",
        "description": "Cursor automatic routing based on the request.",
    },
    "composer-2.5": {
        "rang": 12, "cout": "€", "media": "code", "repere": "fast",
        "description": "Cursor in-house agentic model (Kimi K2.5 base): fast, inexpensive multi-file editing.",
    },
    "composer-2": {
        "rang": 13, "cout": "€", "media": "code", "repere": "fast",
        "description": "Cursor in-house agentic model: fast multi-file editing.",
    },
    "gpt-5.6-luna": {
        "rang": 15, "cout": "€", "media": "👁", "repere": "light",
        "description": "Entry-level OpenAI GPT-5.6: lightweight and fast for simple tasks.",
    },
    "gpt-5.6-terra": {
        "rang": 25, "cout": "€€", "media": "👁", "repere": "mid-tier",
        "description": "Mid-tier OpenAI GPT-5.6: versatile daily driver.",
    },
    "gpt-5.6-sol": {
        "rang": 35, "cout": "€€€", "media": "👁", "repere": "heavy",
        "description": "High-end OpenAI GPT-5.6: heavy reasoning and complex code.",
    },

    # -- xAI Grok Build --
    "grok-build": {
        "rang": 20, "cout": "€€", "media": "👁", "repere": "code",
        "description": "Default Grok Build (xAI) agentic model: multi-file editing and terminal work.",
    },
}

_REASON_PREFIXES: tuple[tuple[str, dict], ...] = (
    ("deepseek-v41-flash", {
        "rang": 14, "cout": "€", "media": "👁", "repere": "fast",
        "description": "Very fast DeepSeek MoE (~6×) with native vision at very low cost.",
    }),
    ("deepseek-v4", {
        "rang": 22, "cout": "€", "media": "👁", "repere": "economical",
        "description": "Versatile DeepSeek model at very low cost.",
    }),
    ("gpt-5.3-codex", {
        "rang": 26, "cout": "€€", "media": "terminal", "repere": "code",
        "description": "Specialized in software engineering, auditing, and multi-step terminal workflows.",
    }),
    ("gpt-5.4", {
        "rang": 27, "cout": "€€", "media": "👁", "repere": "code",
        "description": "Versatile OpenAI GPT-5.4 generation for code and analysis.",
    }),
    ("gpt-5.5", {
        "rang": 28, "cout": "€€", "media": "👁", "repere": "code",
        "description": "OpenAI GPT-5.5 generation for development and reasoning.",
    }),
    ("grok-build", _EXACT_SHEETS["grok-build"]),
    ("grok-4.7", {
        "rang": 30, "cout": "€€", "media": "👁", "repere": "code",
        "description": "xAI model focused on code, terminal, and long-horizon tool use.",
    }),
    ("grok-4.", {
        "rang": 108, "cout": "€€", "media": "👁", "repere": "legacy",
        "description": "Previous xAI generation; prefer Grok 4.7.",
    }),
    ("kimi-k2.7-code", {
        "rang": 24, "cout": "€€", "media": "code", "repere": "code",
        "description": "Moonshot Kimi K2.7 Code: repository navigation and testing.",
    }),
    ("kimi-k3", {
        "rang": 34, "cout": "€€€", "media": "👁 🎬", "repere": "heavy",
        "description": "Moonshot Kimi K3: deep reasoning and native multimodal.",
    }),
    ("muse-spark", {
        "rang": 28, "cout": "€€", "media": "👁 📄 🎬", "repere": "lean",
        "description": "Meta Muse Spark: long-horizon coding with lean tool calls.",
    }),
    ("muse-wonder", {
        "rang": 29, "cout": "€€", "media": "👁 📄 🎬", "repere": "memory",
        "description": "Meta Muse Wonder: active memory and computer use.",
    }),
    ("gemini-3.", {
        "rang": 110, "cout": "€", "media": "👁 📄 🎬", "repere": "legacy",
        "description": "Older Gemini 3 generation superseded by Gemini 4 (Hydrogen / Neon / Carbon).",
    }),
    ("gemini-2.", {
        "rang": 112, "cout": "€", "media": "👁 📄 🎬", "repere": "legacy",
        "description": "Older Gemini 2.5 generation superseded by Gemini 4.",
    }),
    ("claude-sonnet-5", {
        "rang": 109, "cout": "legacy", "media": "👁 📄", "repere": "legacy",
        "description": "Previous Claude generation; prefer Sonnet 5.5.",
    }),
    ("claude-opus-5.5", _EXACT_SHEETS["claude-opus-5-5"]),
    ("claude-opus-5", {
        "rang": 109, "cout": "legacy", "media": "👁 📄", "repere": "legacy",
        "description": "Previous Claude generation; prefer Opus 5.5.",
    }),
    ("claude-", {
        "rang": 111, "cout": "legacy", "media": "👁 📄", "repere": "legacy",
        "description": "Previous Claude generation kept for compatibility; prefer the 5.5 / 5.2 series.",
    }),
    # -- Mistral Vibe --
    ("mistral-large-4", {
        "rang": 30, "cout": "€€€", "media": "👁", "repere": "1M · Mistral flagship",
        "description": "Mistral flagship (1M context): multi-file engineering and advanced reasoning.",
    }),
    ("mistral-large", {
        "rang": 30, "cout": "€€€", "media": "👁", "repere": "Mistral flagship",
        "description": "Mistral flagship: advanced reasoning and complex engineering.",
    }),
    ("mistral-medium", {
        "rang": 20, "cout": "€€", "media": "👁", "repere": "Mistral mid-tier",
        "description": "Mistral mid-tier (256k): routine development, code, and analysis.",
    }),
    ("mistral-vibe-cli", {
        "rang": 20, "cout": "€€", "media": "👁", "repere": "Mistral Vibe agent",
        "description": "Mistral Vibe agentic model: routine development and multi-file engineering.",
    }),
    ("devstral-small", {
        "rang": 10, "cout": "€", "media": "code", "repere": "Mistral helper",
        "description": "Lightweight Mistral code model: fast, economical execution for targeted tasks.",
    }),
    ("devstral", {
        "rang": 20, "cout": "€€", "media": "code", "repere": "Mistral code agent",
        "description": "Mistral code agentic model: multi-file editing and tool use.",
    }),
    ("mistral-small", {
        "rang": 10, "cout": "€", "media": "👁", "repere": "Mistral light",
        "description": "Fast, lightweight Mistral model for simple tasks and routing.",
    }),
    ("codestral", {
        "rang": 15, "cout": "€", "media": "code", "repere": "Mistral code",
        "description": "Specialized Mistral code model: fast completion and editing.",
    }),
)


# A model whose identifier says it is free (OpenRouter's `:free` variants):
# rank of the small hands, whatever its family.
_FREE_SUFFIX = ":free"
_FREE_SHEET: dict = {
    "rang": 10, "cout": "free", "media": "variable", "repere": "free",
    "description": "Free OpenRouter variant: zero-cost helper, rate-limited per day and per model.",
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
