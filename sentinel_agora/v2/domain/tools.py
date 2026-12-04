"""The sheet of each tool: the only place that describes it.

Adding a tool, server and interface side: its sheet here (and its adapter on
the host side, `connector/`), then
`python -m sentinel_agora.v2.domain.tools --ecrire`, which derives
`static/js/outils.js` (what the interface displays, nothing else; a test
compares the committed file with the sheet). The per-tool tables of other
modules (`integration.FAMILLES`, `consommation.MOTEURS`,
`reconnexion.HOTES`...) are derived from here: same names, same values.

`OUTILS`, by agent type. Order matters: that of the types allowed by default, of
the declaration doc and of the served lists. An absent field has the neutral
value (false, none, the type as is):

- `admis_par_defaut`: allowed without `agent_types` in agora.yaml;
- `famille`: the tools of one vendor (`cursor`: cursor-agent and cursor-ide);
  absent: its own family (`integration.famille`);
- `deprecie`: never chosen by default, usable if named;
- `nom`: the tool in plain words, its only displayed name, the same on every
  screen: identity line of a session's sheet, interface lists (`toolName`),
  activity, card sentences ("Claude Code est deconnecte sur…"), Network view;
  absent: the type as is;
- `nom_dans_le_nom`: the tool in the derived name `<repo>-<tool>` (naming);
- `nom_libre`: the type with a free, mandatory name (an application);
- `icone`: the icon of the Network view (a key of ICONES); absent: other;
- `compte`: the account that pays (Network view, a key of COMPTES); absent:
  that of the icon;
- `fournisseur`: the plan tile; absent: nothing to count;
- `moteur`: the "of which Claude / GLM" share of consumption;
- `adaptateurs`: other wake-up adapters of the same tool (same engine);
- `nature_mesure`: the default nature of its context measure when the connector
  does not state it (`cumul`); absent: fill level;
- `releve_auto`: can be handed off automatically (its measure is a fill level);
- `confiance_depot`: its connector itself sets trust in a repository (a box per
  repository);
- `reconnexion`: `hotes` (allowed sign-in addresses, exact host or subdomain;
  absent: no Reconnect button) and `consigne` (the manual action on the host);
- `permission`: where to answer a permission (`attente`, `demande`); absent:
  "in the session's tool".

`FAMILLES`: what belongs to the family: `efforts` (levels at spawn; `libre`:
any well-formed level, the tool checks; absent: none), `effort_chaud` (changes
the effort of a live session), `isolation` (`--isolation worktree`),
`outil_effort` (the name said in "the effort of an X session is set at spawn").

`ICONES`: the default account of each icon of the Network view; `COMPTES`: the
displayed name of each account. The drawing of each icon lives in
`static/js/reseau-icones.js`.

Pure: no database, no network; imports no Agora module. Only `--ecrire` touches
a file.
"""

from __future__ import annotations

import json
import sys
from pathlib import Path
from typing import Any, Mapping, Optional

TOOLS: Mapping[str, Mapping[str, Any]] = {
    "claude-code": {
        "admis_par_defaut": True, "famille": "claude",
        "nom": "Claude Code",
        "nom_dans_le_nom": "claude",
        "icone": "claude", "fournisseur": "anthropic", "moteur": "claude",
        "releve_auto": True, "confiance_depot": True,
        "reconnexion": {
            "hotes": ("claude.com", "claude.ai", "anthropic.com"),
            "consigne": ("« claude auth login ». Les messages retenus partent d'eux-mêmes au "
                         "retour de la connexion."),
        },
        "permission": {
            "attente": ("Réponds dans la session : son terminal, ou pour une session de fond "
                        "« claude attach <nom> » puis le choix."),
            "demande": ("Le terminal de la session reste utilisable : la première réponse fait "
                        "foi. Autoriser vaut pour cette commande seulement."),
        },
    },
    # Nature "cumul" out of caution, no automatic handoff until the measure is
    # confirmed.
    "codex": {
        "admis_par_defaut": True, "famille": "codex",
        "nom": "Codex",
        "icone": "codex", "fournisseur": "openai", "moteur": "gpt", "nature_mesure": "cumul",
    },
    # The Claude Desktop app, only detected.
    "claude-desktop": {
        "admis_par_defaut": True, "famille": "claude", "deprecie": True,
        "nom": "Claude (application)", "icone": "claude",
    },
    # The family name, given as tool at spawn.
    "cursor": {
        "admis_par_defaut": True,
        "nom": "Cursor", "icone": "cursor",
    },
    # The Cursor IDE, through its hooks.
    "cursor-ide": {
        "admis_par_defaut": True, "famille": "cursor", "deprecie": True,
        "nom": "Cursor (IDE)",
        "icone": "cursor", "fournisseur": "cursor", "moteur": "cursor",
    },
    # The CLI, spawned by the connector. Its measure is a cumulative total.
    "cursor-agent": {
        "admis_par_defaut": True, "famille": "cursor",
        "nom": "Cursor",
        "icone": "cursor", "fournisseur": "cursor", "moteur": "cursor", "nature_mesure": "cumul",
        "confiance_depot": True,
        "reconnexion": {"hotes": ("cursor.com",), "consigne": "« cursor-agent login »."},
    },
    "copilot": {"admis_par_defaut": True, "nom": "Copilot"},
    # Antigravity CLI (`agy acp` / `agy -p`), spawned by the connector with the
    # owner's Google AI Ultra subscription. Its measure is a real fill level (updated
    # after any compaction by agy): Agora's automatic handoff applies above the set
    # threshold (e.g. 500 k).
    "gemini": {
        "admis_par_defaut": True, "famille": "gemini",
        "nom": "Gemini",
        "icone": "gemini", "fournisseur": "google", "moteur": "gemini",
        "releve_auto": True, "confiance_depot": True,
    },
    # OpenCode (`opencode run`), spawned by the connector on the owner's OpenRouter key
    # capped at $0 (`:free` models only). Its measure is a real fill level (the total of
    # the last model call): automatic handoff applies.
    "opencode": {
        "admis_par_defaut": True, "famille": "opencode",
        "nom": "OpenCode",
        "icone": "autre", "compte": "openrouter", "fournisseur": "openrouter", "moteur": "openrouter",
        "releve_auto": True, "confiance_depot": True,
    },
    # Mistral Vibe (`vibe --prompt`), spawned by the connector on the owner's
    # Mistral account. Its measure is a real fill level (`stats.context_tokens`
    # of the last model call): automatic handoff applies.
    "vibe": {
        "admis_par_defaut": True, "famille": "vibe",
        "nom": "Mistral Vibe",
        "icone": "autre", "compte": "mistral", "fournisseur": "mistral", "moteur": "mistral",
        "releve_auto": True, "confiance_depot": True,
    },
    # Grok Build (`grok --output-format streaming-json`), spawned by the connector
    # on the owner's xAI account. Its measure is the fill level of the last
    # `usage` event: automatic handoff applies.
    "grok": {
        "admis_par_defaut": True, "famille": "grok",
        "nom": "Grok Build",
        "icone": "autre", "compte": "xai", "fournisseur": "xai", "moteur": "xai",
        "releve_auto": True, "confiance_depot": True,
        "reconnexion": {
            "hotes": ("auth.x.ai", "x.ai", "grok.com"),
            "consigne": "« grok login --device-auth ».",
        },
    },
    # A systemd unit, a script: not a coding tool.
    "application": {"admis_par_defaut": True, "nom": "application", "nom_libre": True},
    # Allowed through agora.yaml, not by default.
    "zcode": {
        "famille": "zcode",
        "nom": "ZCode",
        "icone": "zcode", "fournisseur": "zai", "moteur": "glm",
        "adaptateurs": ("zcode-boite", "zcode-injection"),
        "releve_auto": True,
        "reconnexion": {"hotes": ("z.ai",),
                        "consigne": "« zcode login », ou se reconnecter dans l'app ZCode."},
    },
}

# claude: those of `claude --effort`; zcode: any well-formed level (the tool
# checks against the model), also live; codex: those `model/list` of Codex 0.167
# serves; cursor: the level goes with the model.
FAMILIES: Mapping[str, Mapping[str, Any]] = {
    "claude": {"efforts": ("low", "medium", "high", "xhigh", "max"), "isolation": True,
               "outil_effort": "claude-code"},
    "zcode": {"efforts": "libre", "effort_chaud": True},
    "codex": {"efforts": ("low", "medium", "high", "xhigh", "max", "ultra"),
              "outil_effort": "codex"},
    "cursor": {},
    "gemini": {},
    "opencode": {},
    "vibe": {"efforts": ("off", "low", "medium", "high", "xhigh", "max"), "outil_effort": "vibe"},
    "grok": {},
}

# The icon says the tool, the ring the paying account. A session carries its
# tool's name (`nom`), not that of its icon.
ICONS: Mapping[str, Mapping[str, str]] = {
    "claude": {"compte": "claude"},
    "cursor": {"compte": "groupe"},
    "zcode": {"compte": "glm"},
    "codex": {"compte": "openai"},
    "gemini": {"compte": "google"},
    "autre": {"compte": "autre"},
}
TOOL_ACCOUNTS: Mapping[str, str] = {"claude": "Claude", "glm": "GLM", "groupe": "Cursor",
                              "openai": "OpenAI", "google": "Google", "openrouter": "OpenRouter",
                              "mistral": "Mistral", "xai": "xAI", "autre": "autre compte"}


def welcome_sheet(tool: Optional[str]) -> Mapping[str, Any]:
    """A tool's sheet; empty for an unknown tool."""
    return TOOLS.get(tool or "", {})


def famille(tool: Optional[str]) -> Mapping[str, Any]:
    """What the tool's family knows (FAMILLES); empty if nothing."""
    f = welcome_sheet(tool).get("famille", tool)
    return FAMILIES.get(f or "", {})


def name_value(tool: Optional[str]) -> str:
    """A tool's only displayed name; the type as is if it has none (tool
    unknown to the sheet)."""
    return welcome_sheet(tool).get("nom") or (tool or "")


def with_(field_name: str) -> tuple[str, ...]:
    """The tools whose field is true, in sheet order."""
    return tuple(t for t, f in TOOLS.items() if f.get(field_name))


def table(field_name: str) -> dict[str, Any]:
    """`{tool: value}` of the tools that have this field, in sheet order."""
    return {t: f[field_name] for t, f in TOOLS.items() if field_name in f}


# -- the interface module (static/js/outils.js) --------------------------------
#
# What the interface displays, nothing else: neither reconnection hosts, trust,
# engines nor instructions (server safeguards and texts).
UI_FIELDS = ("famille", "nom", "nom_libre", "icone", "compte",
                    "fournisseur", "releve_auto")
UI_FAMILY_FIELDS = ("outil_effort",)
MODULE_JS = Path(__file__).resolve().parent.parent / "static" / "js" / "outils.js"
COMMAND = "python -m sentinel_agora.v2.domain.tools --ecrire"


def _object(table: Mapping[str, Any]) -> str:
    """A JS object, one entry per line (JSON: a subset of JS)."""
    lines = [f"  {json.dumps(k)}: {json.dumps(v, ensure_ascii=False)}" for k, v in table.items()]
    return "{\n" + ",\n".join(lines) + "\n}"


def _keep(table: Mapping[str, Mapping[str, Any]], fields: tuple[str, ...]) -> dict:
    return {k: {c: v[c] for c in fields if c in v} for k, v in table.items()
            if any(c in v for c in fields)}


def module_js() -> str:
    """The text of `static/js/outils.js`, derived from the sheet."""
    return (
        "/*\n"
        " * Agora v2 — outils.js: the sheet of each tool, what the interface displays of it. DERIVED\n"
        " * from `sentinel_agora/v2/domain/tools.py` (the only source, where the meaning of each\n"
        " * field and what only the server reads also live): do not edit by hand, but edit the sheet,\n"
        " * then\n"
        f" *   {COMMAND}\n"
        " */\n\n"
        f"export const OUTILS = {_object(_keep(TOOLS, UI_FIELDS))};\n\n"
        f"export const FAMILLES = {_object(_keep(FAMILIES, UI_FAMILY_FIELDS))};\n\n"
        f"export const ICONES = {_object(ICONS)};\n\n"
        f"export const COMPTES = {_object(TOOL_ACCOUNTS)};\n")


if __name__ == "__main__":
    if sys.argv[1:] != ["--ecrire"]:
        sys.exit(f"usage : {COMMAND}")
    MODULE_JS.write_text(module_js(), encoding="utf-8")
    print(f"écrit : {MODULE_JS}")
