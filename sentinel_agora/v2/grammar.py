"""The grammar of the `agora` command, read by the server.

The grammar lives as DATA in `connector/grammaire.json`: the Go client embeds it
(argument parsing, `agora help`), and the server reads it here to list the
commands in the welcome sheet (`selfdoc.main_commands`): the synopsis and the
summary of the main ones, the same lines as `agora help`.

The names served are the canonical English ones: `en`, `en_drapeaux` and
`en_choix`, written in the grammar only where English differs from French, with
the French field (`nom`, `drapeaux`, `choix`) as the fallback. The French names
stay accepted as aliases (`command_named`, `topic_named` answer to both).
"""

from __future__ import annotations

import json
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Dict, List, Mapping, Optional, Tuple

GRAMMAR_PATH: Path = Path(__file__).resolve().parent.parent.parent / "connector" / "grammaire.json"
KNOWN_FORMAT = 1


def load_grammar(chemin: Optional[Path] = None) -> Dict[str, Any]:
    """The grammar JSON (a dict). Raises `ImportError` if it is missing or not
    in the known format: without grammar, no sheet in commands."""
    chemin = Path(chemin or GRAMMAR_PATH)
    if not chemin.is_file():
        raise ImportError(f"{chemin} not found: the grammar of the agora command lives "
                          "in connector/grammaire.json")
    g = json.loads(chemin.read_text(encoding="utf-8"))
    if g.get("format") != KNOWN_FORMAT:
        raise ImportError(f"{chemin}: format {g.get('format')!r}, this module reads "
                          f"format {KNOWN_FORMAT}")
    return g


GRAMMAR: Dict[str, Any] = load_grammar()


@dataclass(frozen=True)
class Arg:
    """A positional. `reste` (rest): it takes all remaining words."""
    nom: str
    type: str = "texte"            # texte | entier | choix
    choix: Tuple[str, ...] = ()
    facultatif: bool = False
    multiple: bool = False
    reste: bool = False


@dataclass(frozen=True)
class Opt:
    """An option. `drapeau` (flag): without value; `multiple`: repeatable."""
    nom: str
    drapeaux: Tuple[str, ...]
    type: str = "texte"            # texte | entier | choix | drapeau
    valeur: str = ""
    requis: bool = False
    multiple: bool = False


@dataclass(frozen=True)
class Primary:
    """A command that the welcome sheet and the start of `agora help` list;
    `rang`: its place (1, 2, …); `garder`: the options of its short form
    (`synopsis_court`), in addition to the required ones."""
    rang: int
    garder: Tuple[str, ...] = ()


@dataclass(frozen=True)
class Command:
    nom: str
    famille: str
    resume: str
    args: Tuple[Arg, ...] = ()
    opts: Tuple[Opt, ...] = ()
    texte: str = ""                # "" | "requis" | "facultatif" (entree standard)
    texte_nom: str = "text"
    # An alias kept for older agents (`question-louis`), absent from the lists (welcome
    # sheet, `agora help`); its help remains.
    cachee: bool = False
    # None: the command is not a main one.
    principale: Optional[Primary] = None
    # Who can use it, one line drawn from the server guard (`agora help <command>`
    # shows it under the summary); "": nothing more to say.
    qui: str = ""
    # The French name of the command, accepted as an alias ("" when the command
    # has only one name).
    alias: str = ""


def _english(d: Mapping[str, Any], cle: str, cle_en: str) -> Any:
    """The canonical English field, the French one where English does not differ."""
    return d.get(cle_en) or d[cle]


def _arg(d: Mapping[str, Any]) -> Arg:
    return Arg(_english(d, "nom", "en"), d.get("type", "texte"),
               tuple(d.get("en_choix") or d.get("choix", ())),
               bool(d.get("facultatif")), bool(d.get("multiple")), bool(d.get("reste")))


def _opt(d: Mapping[str, Any]) -> Opt:
    return Opt(_english(d, "nom", "en"), tuple(_english(d, "drapeaux", "en_drapeaux")),
               d.get("type", "texte"), d.get("valeur", ""),
               bool(d.get("requis")), bool(d.get("multiple")))


def _main(d: Optional[Mapping[str, Any]]) -> Optional[Primary]:
    return None if d is None else Primary(int(d["rang"]), tuple(d.get("garder", ())))


def _command(d: Mapping[str, Any]) -> Command:
    # The kept options of the short form are named in French in the grammar: they
    # follow their option into English.
    renommees = {o["nom"]: _english(o, "nom", "en") for o in d.get("opts", ())}
    principale = d.get("principale")
    if principale is not None:
        principale = {**principale,
                      "garder": tuple(renommees.get(n, n) for n in principale.get("garder", ()))}
    return Command(_english(d, "nom", "en"), d["famille"], d["resume"],
                   tuple(_arg(to) for to in d.get("args", ())),
                   tuple(_opt(o) for o in d.get("opts", ())),
                   d.get("texte", ""), d.get("texte_nom", "text"), bool(d.get("cachee")),
                   _main(principale), d.get("qui", ""),
                   alias=d["nom"] if d["nom"] != _english(d, "nom", "en") else "")


COMMANDS: Tuple[Command, ...] = tuple(_command(c) for c in GRAMMAR["commandes"])


def command_named(name: str) -> Optional[Command]:
    """The command called `name`, by its canonical English name or by its French
    alias; None if there is none."""
    name = name.removeprefix("agora").strip()
    for c in COMMANDS:
        if name in (c.nom, c.alias):
            return c
    return None


def topic_named(name: str) -> Optional[Mapping[str, Any]]:
    """The help topic called `name` (not a command: `sujets` in the grammar), by
    its canonical English name (`en`) or by its French one (`nom`); None if there
    is none. The raw entry: `resume`, `lignes`."""
    for sujet in GRAMMAR.get("sujets", ()):
        if name in (sujet.get("en"), sujet.get("nom")):
            return sujet
    return None


def _arg_synopsis(to: Arg) -> str:
    nom = "|".join(to.choix) if to.type == "choix" else to.nom
    s = f"<{nom}>" + ("…" if to.multiple or to.reste else "")
    return f"[{s}]" if to.facultatif else s


def _opt_synopsis(o: Opt) -> str:
    d = o.drapeaux[-1]
    s = d if o.type == "drapeau" else f"{d} <{o.valeur or o.nom}>"
    s += "…" if o.multiple else ""
    return s if o.requis else f"[{s}]"


def synopsis_court(cmd: Command, garder: Tuple[str, ...] = ()) -> str:
    """The short form of a command (welcome sheet): its arguments, required
    options and those of `garder` (by name); the others are given by
    `agora help <command>`. `agora request <thread> + text`."""
    parts = ["agora", cmd.nom, *(_arg_synopsis(to) for to in cmd.args),
             *(_opt_synopsis(o) for o in cmd.opts if o.requis or o.nom in garder)]
    if cmd.texte:
        parts.append(f"+ {cmd.texte_nom}" if cmd.texte == "requis" else f"[+ {cmd.texte_nom}]")
    return " ".join(parts)


def primary_ones() -> List[Command]:
    """The main commands, by rank (the welcome sheet, the "Getting started"
    group of `agora help`)."""
    return sorted((c for c in COMMANDS if c.principale), key=lambda c: c.principale.rang)
