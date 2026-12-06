"""The text rendering of the welcome sheet: the `text` block of about 275
lines and the small pure formatters it uses (kept out of `routes/welcome.py`).

`text(d, court, acces)` takes the dict built by `services.welcome.build` (the
same `?format=json` exposes) and returns the text meant to go as is into the
context of a starting agent. Pure function: no access to `db` here, only
formatting. The sheet is written in English, whatever the language of the web
interface, and cites the canonical English names of the commands.

The short Paris time (`clock.hm`, also used by `services/welcome.py` and
`services/requests.py`) lives in `clock.py`."""

import re
from datetime import datetime
from typing import Optional

from .. import clock
from ..domain import conduct
from ..domain import events as ev
from ..domain import invitations as di
from ..domain import system as dsys
from ..domain.request_rules import IN_PROGRESS
from ..domain import tools as do
from ..views import session_name_of

UNREAD_SHOWN = 5   # threads of the "To read" line
# Where the token of the machine reading the sheet lives: a client convention (the
# Go client, `~/.agora/jeton`), not something the server knows about the calling
# machine.
TOKEN_FILE_HINT = "~/.agora/jeton"
# The stored values (French, a database constraint) and what the sheet calls them.
PRESENCE_LABELS = {"disponible": "available", "occupee": "busy", "absente": "away"}
STATE_LABELS = {"en_attente": "not received yet", "recu": "received, not started",
                "en_cours": "in progress"}
# The `api` sheet no longer embeds the condensed spec (~17,000 characters, which
# took it to 55,000 and beyond what ZCode's hook carries); a one-line pointer
# replaces it, `API_POINTER`. The watch line below is the only conduct not derivable
# from the routes: it lives here, once, next to the pointer.
WATCH_LINE = ("A session without a deliverer listening (the machine's connector, or the watch of a "
              "ZCode session) receives nothing while idle; delivered by the watch, a message arrives "
              "in ~10-15 s.")
API_POINTER = ("API: the condensed spec at GET /api/v3/capabilities.md, the schemas at GET /api/v3/openapi.json.")
# The sheet of a session that has the `agora` command (`?acces=commande`, asked by
# the hook when the local connector answers) lists the commands, generated from
# their grammar (`selfdoc.main_commands`), instead of the API spec: neither token
# nor curl. Main commands only (`principale` in the grammar), the rest through
# `agora help`: the full list duplicated `agora help` and pushed the sheet past
# Claude Code's truncation.
COMMANDS_HEADER = "Main commands (all of them: agora help):"
# Who can use a command was guessed by agents ("reserved to the orchestrator");
# `agora help <command>` says it (`qui` in the grammar). Under the list, the line
# pointing there, instead of the "one: agora help <command>" of the header.
DOUBT_LINE = ("A command you are in doubt about: agora help <command> says what it does "
              "and who can use it; your brief may restrict it.")
# A thread the session is not in: the directory (the threads its owner sees,
# without content) and the join request, which goes to the creator.
DIRECTORY_LINE = ("  agora threads --visibles - the threads; to enter: "
                  "join <thread> (free) or request-join <thread> <reason>")
# Project directory pointer so every session knows at onboarding how to list
# projects, read sheets, and ask which project handles a topic.
PROJECTS_DIRECTORY_LINE = (
    "  agora projects [q] / who-handles <topic> — project directory (details: show <name>)"
)
# PowerShell 5.1 re-encodes into ASCII a text piped to an executable; accents are
# lost before `agora`, and `$OutputEncoding` does not survive from one agent command
# to the next. For sessions under PowerShell (`systeme.sous_powershell`), examples
# go through a file.
POWERSHELL_REMINDER = ("PowerShell: never text through a pipe to agora (PowerShell 5.1 turns "
                       "accents into \"?\" before agora); the text in a UTF-8 file, then "
                       "--file <path> - write, request, ask, deposit, attach, "
                       "handoff-note, spawn.")
COMMANDS_POINTER = "Commands: agora help. " + DOUBT_LINE
# Subject of a non-fresh thread in the orientation view: shortened if it runs long
# (a subject goes up to 200 characters, and SHOWN lines of 200 do not fit in a
# section that must stay compact).
SUBJECT_ROOM = 48
# A fresh thread keeps more of its subject, but not 200 characters: eight fresh
# threads at 200 weighed 1,700 characters on their own.
FRESH_SUBJECT_ROOM = 60
GOAL_ROOM = 72
# The budget of the sheet (`commande`, and `api` too). Beyond ~10,000 characters
# Claude Code only shows a 2 KB preview; the hook shim adds two lines. Beyond the
# budget, the lists that mark nothing (threads, unread, invitations) tighten through
# successive `BORNES`, the rest as a count with its command. Requests and
# breadcrumbs, marked received as soon as listed, are bounded by the service
# (`services/welcome.SHOWN_MARKS`), never here. Down to zero items shown (`0`);
# "Who commands" and the tool discrepancies never tighten: lists give way.
WELCOME_SHEET_MAX = 5500
BOUNDS = (None, 3, 1, 0)
# "What not to believe here": the old Agora's skills and guides that the session
# reads (`services/welcome._perimes`), at most three lines of 160 characters, the
# rest as a count. Only if there is something: the typical sheet does not change by
# a character. Nothing is marked received: beyond the budget the block tightens
# with the other lists (`BORNES`).
STALE_HEADER = ("What not to believe here: these files describe the old Agora. "
                "The sheet and `agora help` are authoritative; do not apply them, do not correct "
                "them without your brief.")
STALE_SHOWN = 3
# "What <tool> tells you differently": the tool's general instructions that
# contradict Agora, and what Agora says (texts of the connector adapter,
# `services/welcome._ecarts`). Right after "Who commands", complete and short;
# never tightened. Nothing without a discrepancy.
GAPS_HEADER = "Where {outil} instructions differ from Agora:"
STALE_LINE_MAX = 160
# The home directory, abbreviated as `~` (the server does not know the host's).
_RE_PERSONAL = re.compile(r"^(/home/[^/]+|/Users/[^/]+|/root|[A-Za-z]:\\Users\\[^\\]+)(?=[/\\])")


def powershell_file(code: str) -> str:
    """The text file of a session under PowerShell, one per session."""
    return f"$env:TEMP\\agora-{code}.txt"


def text_to_file(chemin: str, texte: str) -> str:
    """The text written in UTF-8 by PowerShell, without a pipe to an
    executable."""
    return f"Set-Content -Encoding UTF8 -Path {chemin} -Value @'\n{texte}\n'@"


def _compact_subject(subject: str, room: int = SUBJECT_ROOM) -> str:
    subject = " ".join((subject or "").split())
    if len(subject) > room:
        subject = subject[:room - 1] + "…"
    return subject


def _who(code: str, role: Optional[str]) -> str:
    """`session "dalor" · scribe`: the code first, the role if any."""
    return f"session \"{code}\"" + (f" · {role}" if role else "")


def tool_label(agent_type: str) -> str:
    """The displayed name of the tool in the identity line: its only name, that
    of its sheet; its type failing that."""
    return do.name_value(agent_type)


def _birth(n: dict, role: Optional[str], cmd: bool, sid: int) -> Optional[str]:
    """The "Origin: ..." line, right after the identity line; None for a session
    opened by hand without a role: the block asking for the role stands in for
    the origin. `n`: `services/welcome._birth`."""
    genre = n.get("genre")
    if genre == "lancee":
        thread = n.get("fil")
        txt = f"Origin: spawned by {n.get('signataire') or '?'}"
        if thread:
            txt += (f" from thread {thread['id']} \""
                    f"{_compact_subject(thread['subject'], FRESH_SUBJECT_ROOM)}\"")
            if thread.get("participant"):
                txt += ", where you already are"
        # The model and its source, like the `lancement` line; an older action with a model
        # of unknown source: the model alone.
        modele = (ev.model_text(n.get("modele"), n.get("modele_source"))
                  or (f"model {n['modele']}" if n.get("modele") else None))
        if modele:
            txt += f", {modele}"
        if role:
            # No more "your role is set": the identity line already shows it (model budget).
            txt += "."
        else:
            # The spawn's role could not be set (an open sibling holds it): the session knows,
            # without the provisional-name block.
            txt += ("; your role could not be set: " +
                    ("agora role \"<role>\"." if cmd else
                     f"PATCH /v2/sessions/{sid} {{\"role\": \"...\"}}."))
        return txt + " Your brief follows this sheet."
    if genre == "releve":
        old_one = n.get("ancienne") or "a session"
        return (f"Origin: handoff from {old_one}; its threads and requests are now yours. "
                "Your handoff instructions follow this sheet.")
    if genre == "reprise":
        return f"Origin: resumption of session \"{n.get('nom') or '?'}\" (same conversation)."
    return "Origin: started by hand." if role else None


def _stale_lines(lignes: list) -> str:
    """"l. 849-865": from the first to the last line touched."""
    if not lignes:
        return ""
    return f" l. {lignes[0]}" + (f"-{lignes[-1]}" if lignes[-1] != lignes[0] else "")


def stale_line(p: dict) -> str:
    """The line of an outdated file, at most `PERIME_LIGNE_MAX` characters:
    beyond, reasons tighten, then the path is cut from the left."""
    chemin = _RE_PERSONAL.sub("~", p["chemin"])
    where_text = _stale_lines(p.get("lignes") or [])
    reasons = list(p.get("motifs") or [])

    def render(ch: str, k: int) -> str:
        if reasons:
            what = "old Agora (" + ", ".join(reasons[:k] + (["…"] if k < len(reasons) else [])) + ")"
        else:
            what = "a skill of the old Agora"
        return f"  - {ch}{where_text}: {what}; the sheet is authoritative."

    for k in range(len(reasons), -1, -1):
        line = render(chemin, k)
        if len(line) <= STALE_LINE_MAX:
            return line
    too_many = len(line) - STALE_LINE_MAX
    return render("…" + chemin[too_many + 1:], 0)


def _stale(stale: list, bound=None) -> list[str]:
    """The "What not to believe here" block; [] if nothing. At most
    `STALE_SHOWN` lines, at most `borne` beyond the budget."""
    if not stale:
        return []
    shown_ones = stale[:STALE_SHOWN if bound is None else min(STALE_SHOWN, bound)]
    out = [STALE_HEADER] + [stale_line(p) for p in shown_ones]
    if len(stale) > len(shown_ones):
        n = len(stale) - len(shown_ones)
        out.append(f"  - +{n} other{'s' if n > 1 else ''}: agora etat")
    return out


def _gaps(gaps: Optional[dict]) -> list[str]:
    """The "Where <tool> instructions differ" block: one line per discrepancy,
    the tool's instruction then what Agora says; [] if nothing."""
    items = (gaps or {}).get("items") or []
    if not items:
        return []
    outil = tool_label((gaps or {}).get("outil") or "?")
    return [GAPS_HEADER.format(outil=outil)] + [
        f"  - {e['consigne']} → {e['lecture']}" for e in items]


def _repository(repo: Optional[dict], court: bool) -> list[str]:
    """The compact "Your repository" block on startup (full sheet only).

    Holds on one line when healthy (mission + modified/verified dates); adds at
    most one indented question line when a concrete action is needed.
    """
    if court or not repo:
        return []
    name = repo.get("display_name") or "?"
    version = int(repo.get("current_version") or 0)
    status = repo.get("status") or "active"
    mission = " ".join((repo.get("mission") or "").split())
    if len(mission) > 140:
        mission = mission[:139] + "…"
    parts: list[str] = []
    if version <= 0:
        parts.append("no sheet yet")
    else:
        if mission:
            parts.append(mission)
        if status == "archived":
            parts.append("archived")
        mod = repo.get("modified_date")
        ver = repo.get("verified_date")
        if mod and ver:
            parts.append(f"modified {mod}, verified {ver}")
        elif mod:
            parts.append(f"modified {mod}, not verified yet")
        elif ver:
            parts.append(f"verified {ver}")
    out = [f"Your repository ({name}): " + " · ".join(parts) + "."]
    question = repo.get("question")
    if isinstance(question, dict) and question.get("text"):
        out.append(f"  → {question['text']}")
    return out


def _shared_external_threads(thread_ids: Optional[list]) -> list[str]:
    """Confidentiality reminder when the session participates in a thread with an external participant."""
    ids = [int(t) for t in (thread_ids or ()) if t is not None]
    if not ids:
        return []
    shown = ", ".join(f"#{t}" for t in ids[:5])
    if len(ids) > 5:
        shown += f" (+{len(ids) - 5})"
    return [
        f"Internal project directory ({shown}): you participate in a thread with an external "
        "participant. You may consult the directory to orient yourself, but never disclose "
        "project names, sheets, or the existence of other projects to external participants "
        "without the owner's explicit approval."
    ]


def _finish(n: dict, humain: str) -> Optional[str]:
    """The "Finishing: ..." line, after the actions, on the full sheet only: who
    ends the session, and what it does once it has delivered. A spawned session
    or successor names its requester (the policy lets them terminate it, like
    the human and the session itself, which the line does not forbid); one
    opened by hand, the human (`humain`: the one of `question_humain`). A
    resumption: nothing (short sheet, the line was received at startup). `n`:
    `services/welcome._birth`."""
    genre = n.get("genre")
    if genre in ("lancee", "releve"):
        thread = (n.get("fil") or {}).get("id") if genre == "lancee" else n.get("premier_fil")
        where_text = f"in thread {thread}" if thread is not None else "in your threads"
        return (f"Finishing: when you have delivered what your brief asks, say so in one line "
                f"{where_text}, then stay listening: it is {n.get('signataire') or '?'} who "
                "terminates you.")
    if genre == "main":
        return f"Finishing: your session lives as long as {humain} keeps it open."
    return None


def text(d: dict, court: bool = False, acces: str = "api") -> str:
    """The sheet as text (see `_render`). It fits within `WELCOME_SHEET_MAX`,
    `api` as well as `commande`: beyond, its lists tighten (`BOUNDS`)."""
    for bound in BOUNDS:
        texte = _render(d, court, acces, bound)
        if len(texte) <= WELCOME_SHEET_MAX:
            break
    return texte


def _bound(items: list, bound) -> list:
    return items if bound is None else items[:bound]


def _plural(n: int, word: str = "", suffix: str = "s") -> str:
    """`3 messages`, `1 message`, `+2 others`: the plural mark when n > 1."""
    return word + (suffix if n > 1 else "")


def _render(d: dict, court: bool, acces: str, bound) -> str:
    """The sheet as text. `borne`: None, the lists as the service gives them; an
    integer, at most that many items per list that marks nothing. `acces`:
    `api`: the actions with curl and the pointer to the API spec (a machine
    without the command); `commande`: the actions through the `agora` command
    and the list of commands, neither token nor curl (the local connector calls
    Agora for the session)."""
    me, session_row = d["identity"], d["session"]
    sid = session_row["id"]
    cmd = acces == "commande"
    # The session code and token path serve at the top (the "ask a question" command)
    # as at the bottom (the "write" command).
    code = session_row["code"] or str(sid)
    ps = cmd and dsys.under_powershell(session_row.get("os"), session_row.get("shell"))
    ps_path = powershell_file(code)
    tok = f"$(cat {TOKEN_FILE_HINT})"
    lines = []
    # The identity line goes first: the session knows who it is to Agora before reading
    # the order to rename itself. The only identity line of the welcome (the connector no
    # longer prefixes its own): it carries the session number and tool label it used to
    # carry. No more "wake-up: ..." (jargon, and wrong at startup): the "Wake-up" line
    # comes from the connector, which knows whether it delivers the session (the hook
    # and `agora welcome` add it); the dict keeps `wake_mode`.
    lines.append(f"Agora — you are {me['handle']} ({tool_label(me['agent_type'])}, repository "
                 f"{me['repo']}), {_who(session_row['code'], session_row['role'])} (#{sid}).")
    # Where the session comes from, before everything else. A spawned session or a
    # successor knows its role and thread: never the provisional-name block.
    birth = _birth(d.get("naissance") or {}, session_row["role"], cmd, sid)
    if birth:
        lines.append(birth)
    elif not session_row["role"]:
        # The role is the session's everyday name: its address (`handle#role`) and what
        # others read next to the handle. As long as it is missing, the sheet asks for it
        # here, command ready.
        lines.append(
            f"Your session is named \"{session_row['code']}\" (#{sid}): a provisional name, "
            "drawn at random. "
            "Give it its real name — your role (if the human told you \"you will be X\", it is X): "
            f"you are addressed as {me['handle']}#<name>. Set it now:")
        if cmd:
            lines.append("agora role \"<role>\"")
        else:
            lines.append(
                f"curl -s -X PATCH -H \"X-Agora-Token: {tok}\" -H \"X-Agora-Session: {code}\" "
                f"-H 'Content-Type: application/json' \\\n"
                f"     -d '{{\"role\": \"...\"}}' {d['base_url']}/v2/sessions/{sid}")
        lines.append("  (for the next startups: AGORA_ROLE=<role> in the environment.)")
    # Who commands, in order (the `[socle]` bullets of rules.en.md), right after the origin,
    # short sheet included.
    if d.get("socle"):
        lines.append(conduct.base_line(d["socle"]))
    # What the tool says differently, right after; the outdated-files block comes
    # further down, before "Ask a question".
    lines.extend(_gaps(d.get("ecarts")))
    if cmd:
        # Without a role, the block above already says the name and number. With one, the
        # identity line too (code, role, number): only the two commands remain (budget of the
        # `DOUBT_LINE` line).
        if session_row["role"]:
            lines.append("Your session: agora role \"...\" renames it, agora whoami shows it.")
    else:
        lines.append(
            f"Your session: \"{session_name_of(session_row['code'], session_row['role'])}\" "
            f"(#{sid}"
            + (f", code {session_row['code']}" if session_row["role"] else ", provisional name")
            + f") — its name is its role: PATCH /v2/sessions/{sid} {{\"role\": \"...\"}} sets or "
            f"changes it (null clears it). Sessions of your agent on this machine: "
            f"GET /v2/sessions/candidates?agent_type={me['agent_type']}&repo={me['repo']}.")
    # Declared presence, and how to change it. Only when stated ("not stated" said
    # nothing).
    if session_row.get("presence"):
        note = f" ({session_row['presence_note']})" if session_row.get("presence_note") else ""
        pres = (f"{PRESENCE_LABELS.get(session_row['presence'], session_row['presence'])}{note}, "
                f"stated at {clock.hm(session_row.get('presence_at'))}")
        if cmd:
            lines.append(
                f"Your presence: {pres} — agora presence available|busy|away [--note \"...\"].")
        else:
            lines.append(
                f"Your presence: {pres} — PATCH /v2/sessions/{sid} {{\"presence\": "
                "\"disponible\"|\"occupee\"|\"absente\", \"presence_note\": \"...\"} states it "
                "(null clears it); the others see it in the pulse and the threads.")
    # Paused push shows in ITS sheet: while it holds, nothing is dropped off and what is
    # written to you accumulates unacknowledged (experienced on a real thread: nobody
    # saw why).
    if session_row.get("push_paused_at"):
        suspended = (f"Your push delivery is suspended since {clock.hm(session_row['push_paused_at'])} "
                     "— nothing is dropped off in your session while it holds")
        if cmd:
            lines.append(f"{suspended}: agora resume lifts it.")
        else:
            lines.append(f"{suspended}: PATCH /v2/sessions/{sid} "
                         "{\"push_paused\": false} lifts it (it also lifts at the "
                         "next start of the conversation).")
    # The old Agora's skills and guides the session reads, right before "Ask a
    # question"; nothing without them.
    lines.extend(_repository(d.get("repository"), court))
    lines.extend(_shared_external_threads(d.get("shared_external_threads")))
    lines.extend(_stale(d.get("perimes") or [], bound))
    # The named action, at the top of the sheet. That a message does not notify the
    # human is said by the rule (rules.en.md); the block keeps the shape of the question
    # and the command (a question too poor is flagged on writing by
    # `question_trop_pauvre`). The example reuses the patterns of the "Write" command
    # (token read from its file, session by its code, real instance address): ready to
    # copy, only the thread and text remain to fill in.
    q_human = d["question_humain"]
    humain = q_human["handle"] or "<human>"
    human_name = q_human.get("nom") or humain.split("@")[0]
    if cmd:
        lines.append(
            f"Ask {human_name} — your card lands alone in \"For you\": write it for someone "
            "who has read nothing. Without a real choice, "
            "without --option: open question. Ready to copy:")
        question = (f"agora ask <id> --to {humain} --option \"option A — its impact on one line\" "
                    "--option \"option B — the same\" --recommend 1")
        if ps:
            lines.append(text_to_file(ps_path, "The problem: ...; what it changes: ...")
                         + f"\n{question} --file {ps_path}")
        else:
            lines.append(f"{question} <<'EOF'\n"
                         "The problem: ...; what it changes: ...\n"
                         "EOF")
    else:
        lines.append(
            f"Ask {human_name} — the gesture: a request that stands on its own. The context "
            "in the content (the problem, what it changes), `request.recipients` naming the "
            "human, `options` with the impact of each choice on one line, `recommandee` "
            "(without a real choice to offer: `question: true` without `options`, an open "
            "question) — poorer, it leaves with the `question_trop_pauvre` reminder. "
            "The human does not see your thread: your card lands alone in \"For you\", "
            "write it for someone who has read nothing. Ready to copy (on a thread they take part in):")
        lines.append(
            f"curl -s -H \"X-Agora-Token: {tok}\" -H \"X-Agora-Session: {code}\" "
            f"-H 'Content-Type: application/json' \\\n"
            f"     -d '{{\"content\": \"The problem: ...; what it changes: ...\", "
            f"\"request\": {{\"question\": true, \"recipients\": [\"{humain}\"], "
            f"\"options\": [\"option A — its impact on one line\", "
            f"\"option B — its impact on one line\"], \"recommandee\": 0}}}}' "
            f"{d['base_url']}/v2/threads/<id>/messages")
    # The threads whose invitation was waiting for this session: it joined at
    # declaration, at session level.
    invitations = d.get("invitations") or []
    for inv in _bound(invitations, bound):
        lire = (f"agora read {inv['thread_id']}" if cmd
                else f"GET /v2/threads/{inv['thread_id']}/messages")
        lines.append(
            f"Thread #{inv['thread_id']} \"{_compact_subject(inv['subject'])}\" has been waiting "
            f"for you since {di.hour(clock.parse(inv['depuis']))} (invited by "
            f"{inv['invite_par']}): your session joined it — {lire}.")
    if len(invitations) > len(_bound(invitations, bound)):
        n = len(invitations) - bound
        lines.append(f"+{n} other thread{_plural(n)} waiting for you the same way: "
                     + ("agora threads" if cmd else "GET /v2/threads"))

    th = d["threads"]
    fresh = _bound(th["items"], bound)
    others = th["others"] if bound is None else th["others"][:max(0, bound - len(fresh))]
    caches = th["hidden"] + len(th["items"]) - len(fresh) + len(th["others"]) - len(others)
    # Threads without their counts: what is to be read fits in the "To read" line below,
    # once.
    if fresh:
        parts = []
        for t in fresh:
            p = f"#{t['id']} \"{_compact_subject(t['subject'], FRESH_SUBJECT_ROOM)}\""
            if t.get("mandate"):
                p += f" — mandate: {t['mandate']['holder']} ({t['mandate']['mode']})"
            if t.get("goal"):
                g = _compact_subject(t["goal"], GOAL_ROOM)
                if t.get("goal_stale"):
                    when = f", of {t['goal_date']}" if t.get("goal_date") else ""
                    p += f" [stale goal{when}: {g}]"
                else:
                    p += f" [goal: {g}]"
            parts.append(p)
        lines.append(f"Fresh threads ({th['total']}): " + " · ".join(parts))
    # No more "Fresh threads: none.": an empty line says nothing.
    if others:
        parts = [f"#{t['id']} \"{_compact_subject(t['subject'])}\"" for t in others]
        lines.append(f"Other open threads ({th['others_total']}): " + " · ".join(parts))
    if caches:
        more_items = f"+{caches} more: " + ("agora threads" if cmd else "GET /v2/threads")
        if fresh or others:
            lines[-1] += " · " + more_items
        else:
            lines.append(f"Open threads: {more_items}")

    # What the session has to read, where, and the command: one line. It replaces the
    # "N unreceived" of threads, the "unread to catch up" mini-state and the "What is
    # waiting for you" line (requests · inbox · unread), which four agents in five could
    # not tell apart. A single number per thread, `unreceived`: others' messages,
    # system lines excluded, that the session has not received (neither delivered nor
    # read: beyond `thread_receipts.received_upto`), its brief excepted
    # (`db/welcome.unreceived_count`). The inbox (`waiting.inbox`: what the connector
    # still has to drop off, system lines and breadcrumbs included) is no longer
    # stated: it arrives on its own, nothing to do; what precedes the session's arrival
    # is never in it (cursor set at declaration,
    # `identities.new_session_cursors`), hence the end of the line. Requests have their
    # line ("Waiting on you"); the dict keeps `waiting`.
    ur = th["unread"]
    n_ur = UNREAD_SHOWN if bound is None else min(UNREAD_SHOWN, bound)
    if ur:
        parts = []
        for i, t in enumerate(ur[:n_ur]):
            n = t["unreceived"]
            what = f"{n} {_plural(n, 'message')} in " if i == 0 else f"{n} in "
            lire = (f"agora read {t['id']} --new" if cmd
                    else f"GET /v2/threads/{t['id']}/messages")
            parts.append(f"{what}#{t['id']} \"{_compact_subject(t['subject'])}\" ({lire})")
        if len(ur) > n_ur:
            n = len(ur) - n_ur
            parts.append(f"+{n} other thread{_plural(n)}: "
                         + ("agora threads" if cmd else "GET /v2/threads"))
        lines.append("To read: " + " · ".join(parts)
                     + "; what precedes your arrival does not reach you on its own.")

    rq = d["requests"]
    if rq["items"]:
        parts = []
        for r in rq["items"]:
            st = STATE_LABELS.get(r["state"], r["state"])
            if r["state"] == IN_PROGRESS and r["eta_minutes"]:
                st += f" (≈{r['eta_minutes']} min)"
            parts.append(f"request #{r['id']} from {r['from']} in #{r['thread']['id']}, "
                         f"{r['ago']} — {st}")
        more = (f" · +{rq['total'] - len(rq['items'])} more: "
                + ("agora requests" if cmd else "GET /v2/me/requests")) if rq["more"] else ""
        lines.append(f"Waiting on you ({rq['total']}): " + " · ".join(parts) + more)
        lines.append("  → agora status <id> in_progress [--eta <min>] then agora status <id> done "
                     "--result \"...\"" if cmd else
                     "  → POST /v2/requests/<id>/status {\"state\": \"en_cours\", "
                     "\"eta_minutes\"?} then {\"state\": \"fini\", \"result\": \"...\"}")

    ar = d["ariane"]
    if ar["items"]:
        more = (f" · +{ar['total'] - len(ar['items'])} more: "
                + ("agora breadcrumbs" if cmd else "GET /v2/ariane")) if ar["more"] else ""
        lines.append(f"Ariane thread ({ar['total']}): " + " · ".join(to["line"] for to in ar["items"])
                     + more)

    # The served rules (`[fiche]` in rules.en.md): a few lines, also in the short sheet:
    # after `/clear` or a compaction the session no longer has those from startup.
    lines.append("Agora rules:")
    lines.extend(f"  - {r}" for r in d["rules"])
    if ps:
        lines.append("  - " + POWERSHELL_REMINDER)
    if cmd:
        # The main commands, generated from their grammar; the rest through `agora help`.
        # The watch line (ZCode) has no place here: the connector delivers the session, the
        # identity line states its wake-up.
        if court:
            lines.append(COMMANDS_POINTER)
        else:
            lines.append(COMMANDS_HEADER)
            lines.append(d["commandes"].rstrip("\n"))
            if not d.get("invitations"):
                lines.append(PROJECTS_DIRECTORY_LINE)
            lines.append(DIRECTORY_LINE)
            lines.append(DOUBT_LINE)
    elif court:
        # The short sheet (resume, compaction): a pointer, the full sheet can be re-read.
        lines.append(f"API: full sheet GET /v2/sessions/{sid}/welcome, API alone "
                     f"GET /v2/capabilities.md.")
    else:
        # A pointer to the condensed spec and schemas, no copy; the watch line next to it,
        # once.
        lines.append(API_POINTER)
        lines.append(WATCH_LINE)
    # How to finish, after the actions: full sheet only.
    finish = None if court else _finish(d.get("naissance") or {}, human_name)
    if cmd:
        # Neither token nor curl; the local connector recognizes the session (its process),
        # `-s` as backup.
        if ps:
            lines.append("Write (PowerShell: the text in a UTF-8 file, never through a pipe):")
            lines.append(text_to_file(ps_path, "your text, accents and line breaks included")
                         + f"\nagora write <id> --file {ps_path}")
        else:
            # "accents and newlines included": the heredoc already says it (budget of the
            # `DOUBT_LINE` line).
            lines.append("Write (text as is):")
            lines.append("agora write <id> <<'EOF'\n"
                         "your text, accents and line breaks included\n"
                         "EOF")
        lines.append(f"Options: --reply-to <m>, --summary \"...\" (200 characters at most); your "
                     f"session not recognized: -s {code}.")
        if finish:
            lines.append(finish)
        return "\n".join(lines) + "\n"
    # The ready-to-use "write" command, raw text first (no JSON to build), the JSON form
    # second for optional fields. The heredoc is not indented: it is copied as is.
    lines.append(f"Access: headers X-Agora-Token (the machine's token, {tok}) and "
                 f"X-Agora-Session: {sid} (the number or the code \"{code}\"); "
                 "read GET /v2/threads/<id>/messages.")
    lines.append("Write (raw text — accents, quotes, line breaks as is):")
    lines.append(f"curl -s -H \"X-Agora-Token: {tok}\" -H \"X-Agora-Session: {code}\" "
                 f"-H 'Content-Type: text/plain' \\\n"
                 f"     --data-binary @- {d['base_url']}/v2/threads/<id>/messages <<'EOF'\n"
                 "your text, accents and line breaks included\n"
                 "EOF")
    lines.append("Optional fields (summary: 200 characters at most, "
                 "reply_to, request...): the same POST in JSON, "
                 "-H 'Content-Type: application/json' -d '{\"content\": \"...\", "
                 "\"summary\": \"...\"}'.")
    if finish:
        lines.append(finish)
    return "\n".join(lines) + "\n"
