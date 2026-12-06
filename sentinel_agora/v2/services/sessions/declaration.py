"""The declaration of a session (4-field identity, machine taken from the token,
set wake-up, role, pause, system). See `services/sessions/__init__.py` for the
overview of the package.
"""

from .... import naming
from ... import clock, doc_declaration
from ...db import identities
from ...domain import pulse as pulse_rules
from ...domain import repositories as repo_rules
from ...errors import AgoraError
from .. import capabilities as capabilities_svc
from .. import invitations as invitations_svc
from .. import launch as launch_svc
from .. import repositories as repositories_svc
from ._common import invalid_field, wakeup_of, clean_role, admitted_types

IDENTITY_FIELDS = ("agent_type", "name", "repo")
# Always mandatory; the name only for the `application` type.
REQUIRED_FIELDS = ("agent_type", "repo")


async def declare_value(db, config, machine_id: int, machine: str, machine_kind: str, body,
                   claimed_header: str) -> tuple[int, dict]:
    """Declares ITS session, with the machine's token only (never the operator:
    the route has already refused an operator token, `operateur_sans_session`
    is checked at the boundary, on `MachineAuth`). `body`: the route's
    `DeclareBody` (4 identity fields, `session_key`, `adapter`, `role`,
    `push_paused`, `pid`, `cwd`, `machine`, `systeme`, `action`).
    `claimed_header`: the raw value of `X-Agora-Machine` (the machine is never
    declared: Agora takes it from the token, this only serves to detect a
    contradiction). Returns `(status_code, content)`.
    """
    values = {f: (getattr(body, f) or "").strip() for f in IDENTITY_FIELDS}
    missing = [f for f in REQUIRED_FIELDS if not values[f]]
    if values["agent_type"] == naming.FREE_NAME_TYPE and not values["name"]:
        missing.append("name")
    if missing:
        raise AgoraError(
            422, "identite_incomplete",
            why="An identity has 4 fields: machine (derived from the token), agent type, repo "
                "('aucun' if none), and name, derived by Agora (<repo>-<tool>) except for "
                "an application, which provides it. Missing: " + ", ".join(missing) + ".",
            what_to_do="Redeclare with the missing fields. Without a repo, send "
                       "\"repo\": \"aucun\": absence is never implicit.",
            missing=missing, machine=machine)

    claimed = [c for c in (claimed_header.strip(), (body.machine or "").strip()) if c]
    contrary = [c for c in claimed if c != machine]
    if contrary:
        raise AgoraError(
            409, "machine_contraire",
            why=f"The token belongs to machine `{machine}`, but the request claims "
                f"`{contrary[0]}`. The machine is never declared: Agora derives it from the token.",
            what_to_do="Remove the X-Agora-Machine header and the `machine` field, or use "
                       "the token file for the right machine ($AGORA_TOKEN_FILE).",
            token_machine=machine, claimed_machine=contrary[0])

    agent_type = values["agent_type"]
    known = admitted_types(config)
    if agent_type not in known:
        if agent_type in config.agent_types:
            # A known type, switched off in the configuration.
            raise AgoraError(
                422, "type_coupe",
                why=f"Agent type `{agent_type}` is disabled in Agora's configuration "
                    "(`agent_types`): its sessions are not admitted.",
                what_to_do="Nothing to do in the session, which continues without Agora. "
                           "Re-enabling it is a human decision (Agora configuration).",
                known=known, agent_type=agent_type)
        raise AgoraError(
            422, "type_inconnu",
            why=f"Unknown agent type: `{agent_type}`.",
            what_to_do="Use one of the types in `known`; a new type is added in Agora's "
                       "configuration (`agent_types`).",
            known=known, agent_type=agent_type)
    repo = naming.normalize_repository(values["repo"])
    if not identities.RE_REPO.match(repo):
        raise invalid_field("repo", f"invalid repository name (received: {values['repo']!r}); "
                                    "without a repo: \"aucun\"")
    announced = values["name"]
    if agent_type == naming.FREE_NAME_TYPE:
        name = announced
        if not identities.RE_NAME.match(name):
            raise invalid_field("name", "2 to 63 characters: lowercase letters, digits, hyphens, "
                                        f"no leading hyphen (received: {name!r})")
    else:
        # The name of a tool-agent is derived, not declared.
        name = naming.derived_name(agent_type, repo)
    if body.adapter is None or not body.adapter.strip():
        raise invalid_field("adapter", "required: the wakeup adapter ('claude-code', "
                                       "'sondage'...)")
    # The set mode no longer comes from the agent type: does the declaring
    # client bring a delivering process (`domain/pulse`)?
    wake_mode = pulse_rules.mode_a_la_declaration(machine_kind, body.adapter)

    now = clock.now()
    # Always strip scheme/credentials/port from any declared remote before storing.
    clean_remote = repo_rules.normalize_remote(getattr(body, "remote", None) or "") or None
    raw_root = (getattr(body, "repo_root", None) or "").strip()
    clean_root = raw_root[:repo_rules.PATH_MAX] if raw_root else None
    try:
        res = await identities.declare(
            db, machine_id, agent_type, name, repo, body.session_key,
            body.adapter.strip(), wake_mode, body.pid, body.cwd, now,
            role=clean_role(body.role, identities.handle(name, machine)),
            repo_remote=clean_remote,
            repo_root=clean_root)
    except identities.NameTaken as e:
        ex = e.existing
        raise AgoraError(
            409, "nom_pris_sur_machine",
            why=f"`{name}@{machine}` already exists as {ex['agent_type']} of repo "
                f"`{ex['repo']}`: a name designates a single identity on a machine.",
            what_to_do=("Choose another application name, or declare the type and repo "
                        "of the existing identity if that is indeed it."
                        if agent_type == naming.FREE_NAME_TYPE else
                        f"The name `{name}` is derived by Agora (<repo>-<tool>) and already taken "
                        "by another identity on this machine: report it to the Agora "
                        "administrator to resolve (rename the other identity)."),
            existing={"agent_type": ex["agent_type"], "repo": ex["repo"],
                      "since": ex["created_at"]},
            handle=identities.handle(name, machine))

    sid = res["session_id"]
    # A session spawned from a thread enters it at its declaration (through its
    # `action` if it states it, otherwise through its key).
    if res["outcome"] != "rattachee":
        await launch_svc.apres_declaration(db, machine_id, sid, body.session_key,
                                              body.action, agent_type, body.cwd)
        # The invitations that were waiting for a session of this agent bring
        # it into their threads (its sheet says so).
        await invitations_svc.apres_declaration(
            db, (await identities.get_session(db, sid)).agent_id, sid)
    # The pause requested at declaration applies to the retained session
    # (attached, resumed or new), before the view returned below.
    if body.push_paused is not None:
        await identities.set_push_paused(db, sid, body.push_paused, now)
    discarded = []
    if body.systeme is not None:
        discarded = await capabilities_svc.declare_system(db, machine_id, body.systeme,
                                                        "hook", session_id=sid)
    await repositories_svc.resolve_on_session_arrival(
        db,
        machine_id=machine_id,
        machine_name=machine,
        session_id=sid,
        agent_handle=identities.handle(name, machine),
        repo_slug=repo,
        cwd=body.cwd,
        repo_remote=clean_remote,
        repo_root=clean_root,
    )
    row = await identities.get_session(db, sid)
    ignored = []
    if discarded:
        ignored.append({"field": "systeme", "why": " ; ".join(discarded)})
    if announced and announced != name:
        ignored.append({
            "field": "name", "announced": announced[:100], "applied": name,
            "why": (f"The name of a {agent_type} agent is derived by Agora: <repo>-<tool>. "
                    f"Only the `{naming.FREE_NAME_TYPE}` type sets its own name.")})
    if res.get("role_taken"):
        # The announced role is already carried by an open sister.
        h = res["role_taken"]
        ignored.append({
            "field": "role", "announced": (body.role or "").strip()[:100],
            "applied": row.role,
            "held_by": {"session_id": h["id"], "code": h["code"], "role": h["role"]},
            "why": (f'The role is already used by session "{h["code"]}" (#{h["id"]}) of '
                    f"{identities.handle(name, machine)}: must be unique among an agent's "
                    "open sessions. A handoff of that session inherits it; "
                    f"otherwise, choose another one: PATCH /v2/sessions/{sid} "
                    "{\"role\": \"…\"}.")})
    if res["outcome"] == "rattachee" and body.adapter.strip() != row.adapter:
        ignored.append({
            "field": "adapter", "announced": body.adapter.strip(), "applied": row.adapter,
            "why": f"Session {sid} reattached: its registered adapter does not change."})
    rv = await wakeup_of(db, sid, config.pulse.window_s)
    relaunch_of_mark = (await identities.session_mark(db, row.relaunch_of)
                        if row.relaunch_of else None)
    content = {
        "session_id": sid,
        "code": row.code,
        "identity": {**identities.identity_of(row), "session_id": sid},
        "outcome": res["outcome"],
        # The SET mode (the connector reads in it whether it serves the
        # session, and the mode of its acknowledgements); `reveil`: the deduced
        # mode, right now.
        "wake_mode": row.wake_mode,
        "reveil": rv.vue() if rv else None,
        "adapter": row.adapter,
        "role": row.role,
        "push_paused": row.push_paused_at is not None,
        "push_paused_at": row.push_paused_at,
        "livreur": row.livreur,
        "relaunch_state": row.relaunch_state,
        "relaunch_of": row.relaunch_of,
        "relaunch_of_code": relaunch_of_mark.code if relaunch_of_mark else None,
        # No more `relaunch_question`: the relaunch question has disappeared.
    }
    if ignored:
        content["ignored"] = ignored
    # Without acquired push wake-up, the response says why and how.
    note = doc_declaration.note_wakeup(bool(rv and rv.oui))
    if note:
        content["reveil_note"] = note
    return (200 if res["outcome"] == "rattachee" else 201), content
