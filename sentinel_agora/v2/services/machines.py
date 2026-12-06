"""Machines, tokens, enrollments and revocation: the single crossing point between
the routes (`admin`, `enroll`, `installation`, `health`) and `db/machines.py`,
which now carries the orchestration logic itself: validations, decisions,
assembly of several reads, and the withdrawal on collision (code generation,
`sqlite3.IntegrityError`) that lived in the routes. The pure rules (shapes of
codes, decision of a poll) stay in `domain/enrollment.py`.
"""

from __future__ import annotations

import sqlite3
from typing import Optional

from .. import auth, clock
from ..db import machines as mdb
from ..db import people as people_db
from ..db.identities import RE_NAME
from ..domain import enrollment as rules
from ..domain import removal
from ..domain import rotation
from ..errors import AgoraError
from . import thread_actions

# RFC 6749 §5.1: a response carrying a token is never cached.
NO_STORE = {"Cache-Control": "no-store", "Pragma": "no-cache"}


def valid_name(name: str) -> bool:
    """The machine name: checked in Python (the database only checks the length)."""
    return bool(mdb.RE_MACHINE.match(name))


def invalid_name(name: str) -> AgoraError:
    """422 `machine_invalide`: the single constructor (before, three routes called
    `routes/enroll.py:machine_invalid` again).
    """
    return AgoraError(
        422, "machine_invalide",
        why=f"`{name}` is not a valid machine name: lowercase letters, digits, and hyphens, "
            "starting with a letter or digit, 63 characters at most; `agora` is "
            "reserved (the address of humans, `<name>@agora`).",
        what_to_do="Pass the short hostname (`hostname -s` in lowercase), "
                   "for example `alien` or `nexus-plateforme`.",
        fields=[{"name": "machine", "problem": "format ^[a-z0-9][a-z0-9-]*$, 63 max"}])


def verify_name(name: str) -> None:
    if not valid_name(name):
        raise invalid_name(name)


# -- tokens and authentication refusals
# -------------------------------------------------

note_refusal = mdb.note_refusal
active_token = mdb.active_token
create_with_token = mdb.create_with_token
delete_machine = mdb.delete_machine


async def page_refusals(db, limit: int, offset: int) -> tuple[list[dict], int]:
    """The aggregated authentication refusals, paginated (`GET
    /v2/admin/refusals`).
    """
    total = await mdb.count_refusals(db)
    items = await mdb.list_refusals(db, limit, offset)
    return items, total


# -- enrollment request, poll and handover (RFC 8628) --------------------


def verify_account(compte: str) -> str:
    """The account named by an `agora enroler` request, in the format of an
    identifier (lowercase); 422 otherwise. Its existence is not checked here
    (nothing to enumerate): only the approval compares it.
    """
    c = compte.strip().lower()
    if not RE_NAME.match(c):
        raise AgoraError(
            422, "compte_invalide",
            why=f"`{compte}` is not a valid Agora account identifier.",
            what_to_do="Pass the identifier of the account that will own the machine "
                       "(`agora enroler --compte <identifier>`), the one that will approve the code.",
            fields=[{"name": "compte", "problem": "identifier: lowercase letters, digits, hyphens"}])
    return c


async def ask(db, cfg, name: str, kind: str, compte: str, ip: str, now: str) -> dict:
    """The enrollment request (`POST /v2/enroll`): valid name, valid `compte` (the
    account the machine will belong to), limit of pending requests on the
    instance and per real IP (`max_pending_par_ip`) (429 `trop_de_demandes`,
    `plafond` says which, traced), then code generation with withdrawal on
    collision (`sqlite3.IntegrityError` is no longer caught in the route).
    Returns the JSON body of the response, minus `verification` (fixed text of
    the route).
    """
    name = name.strip()
    verify_name(name)
    compte = verify_account(compte)
    async with db.read() as con:
        owner_id = await people_db.user_by_login(con, compte)
    if owner_id is None:
        raise AgoraError(
            404, "compte_inconnu",
            why=f"No Agora account matches `{compte}`.",
            what_to_do="Check the account login (`agora enroll --account <login>`) "
                       "or create the account in the web interface first.",
            resource="account", id=compte)
    await mdb.expire_stale(db, now)
    plafond = rules.pending_refusal(await mdb.count_pending(db, now),
                                     await mdb.count_pending_from(db, now, ip),
                                     cfg.max_pending, cfg.max_pending_par_ip)
    if plafond is not None:
        par_ip = plafond == "ip"
        await mdb.note_refusal(db, "trop_de_demandes_ip" if par_ip else "trop_de_demandes",
                               name, ip, now)
        raise AgoraError(
            429, "trop_de_demandes",
            why=(f"{cfg.max_pending_par_ip} codes requested from this address are already "
                 "awaiting a decision." if par_ip else
                 f"{cfg.max_pending} codes are already awaiting a decision."),
            what_to_do="Wait for a pending code to be approved, denied, or expire "
                       f"({cfg.code_ttl_s // 60} min at most), then run `agora enroler` again. "
                       "Do not loop on this request. Without waiting: use an install code "
                       "(\"Install this machine\" in your interface), then `agora installer`.",
            max_pending=cfg.max_pending, max_pending_par_ip=cfg.max_pending_par_ip,
            plafond=plafond)
    device_code = rules.new_device_code()
    expires = clock.format_dt(rules.expiry(clock.parse(now), cfg.code_ttl_s))
    # A live user_code is unique (partial index): we withdraw in case of
    # collision.
    for _ in range(10):
        user_code = rules.new_user_code()
        try:
            await mdb.create_enrollment(
                db, rules.hash_device_code(device_code), user_code, name, kind, now,
                expires, ip, cfg.interval_s, compte)
            break
        except sqlite3.IntegrityError:
            continue
    else:  # pragma: no cover - 20^6 codes, max_pending vivants
        raise AgoraError(500, "epuisement_codes",
                         why="No free user_code after 10 attempts.",
                         what_to_do="Retry the request.")
    return {
        "device_code": device_code,
        "user_code": rules.display_user_code(user_code),
        "machine": name,
        "kind": kind,
        "compte": compte,
        "expires_in": cfg.code_ttl_s,
        "interval": cfg.interval_s,
    }


def _grant_error(error: str, why: str, what_to_do: str, **context) -> AgoraError:
    return AgoraError(400, error, why=why, what_to_do=what_to_do, headers=NO_STORE, **context)


async def conclude_poll(db, device_code: str, ip: str, now: str) -> dict:
    """The poll (`POST /v2/enroll/token`): decision (RFC 8628 §3.5), record, then
    handover of the token if approved. Returns `{token, machine, kind,
    replaced}`; otherwise raises the appropriate RFC refusal.
    """
    now_dt = clock.parse(now)
    e = await mdb.find_enrollment_by_device(db, rules.hash_device_code(device_code))
    if e is None:
        await mdb.note_refusal(db, "code_inconnu", "-", ip, now)
        raise _grant_error(
            rules.REUSED, why="This device_code does not match any enrollment request.",
            what_to_do="Run `agora enroler` again to obtain a new code.")

    last = clock.parse(e["last_poll_at"]) if e["last_poll_at"] else None
    outcome = rules.poll_outcome(e["state"], now_dt, clock.parse(e["expires_at"]), last,
                                 e["interval_s"])
    subject = e["machine_name"]

    if outcome == rules.REUSED:
        await mdb.note_refusal(db, "code_reutilise", subject, ip, now)
        raise _grant_error(
            rules.REUSED,
            why="This code has already been used: the token was delivered once and is never delivered twice.",
            what_to_do="The token is in the file written at delivery. If lost: "
                       "\"Install this machine\" (Machines view of your interface), then "
                       "`agora enroler --code <code> --remplacer`; the short code "
                       "(`agora enroler --compte`) can only be approved by the platform admin.")
    if outcome == rules.DENIED:
        raise _grant_error(
            rules.DENIED, why=f"This code was denied ({e['decision_note'] or 'no reason given'}).",
            what_to_do="Do not retry without talking to the named account. Another user "
                       "installs their machine from their own account (install code from "
                       "their interface).")
    if outcome == rules.EXPIRED:
        await mdb.mark_expired(db, e["id"])
        await mdb.note_refusal(db, "code_expire", subject, ip, now)
        raise _grant_error(
            rules.EXPIRED, why="This code expired before being approved and delivered.",
            what_to_do="Simplest option: \"Install this machine\" (Machines view of your "
                       "interface). The short code (`agora enroler --compte <identifier>`) can "
                       "only be approved by the platform admin, in their Enrollments view.")

    interval = e["interval_s"]
    if outcome == rules.SLOW_DOWN:
        interval += rules.SLOW_DOWN_STEP_S
    await mdb.record_poll(db, e["id"], now, interval)
    if outcome == rules.SLOW_DOWN:
        raise _grant_error(
            rules.SLOW_DOWN, why="Polling too fast.",
            what_to_do=f"Wait {interval} s between polls.", interval=interval)
    if outcome == rules.PENDING:
        raise _grant_error(
            rules.PENDING, why="The administrator has not approved this code yet.",
            what_to_do=f"Poll again in {interval} s.", interval=interval)

    # Approved: the token is generated here, and only exists in plaintext in
    # this response.
    tok = auth.generate_token()
    result = await mdb.deliver(db, e["id"], auth.fingerprint(tok), now)
    if result["status"] == "deja_remis":
        await mdb.note_refusal(db, "code_reutilise", subject, ip, now)
        raise _grant_error(
            rules.REUSED, why="This code was just delivered to another poll.",
            what_to_do="Only one client may poll a code. Run `agora enroler` again if needed.")
    if result["status"] == "ok" and result["sessions_ended_ids"]:
        # Token replaced = end of the open sessions of the former machine,
        # which leave the threads they participated in.
        await thread_actions.end_of_sessions(db, result["sessions_ended_ids"])
    if result["status"] == "machine_active":
        raise _grant_error(
            rules.DENIED,
            why=f"`{subject}` received a token between approval and delivery; "
                "the approval did not allow replacing it.",
            what_to_do="Run `agora enroler` again; the administrator will approve with replacement "
                       "if they choose to.")
    return {"token": tok, "machine": result["machine"], "kind": result["kind"],
            "replaced": result["replaced"]}


# -- operator decisions on enrollments --------------------------


async def _by_default(db) -> int:
    """The only platform admin, for a caller without a user (command-line
    administration tool).
    """
    from ..db.people import default_owner
    async with db.transaction() as con:
        return await default_owner(con)


def _age_s(now_dt, iso: str) -> int:
    return int((now_dt - clock.parse(iso)).total_seconds())


async def active_token_row(db, name_value: str, proprietaire: Optional[int]) -> bool:
    """Does the machine `nom` of `proprietaire` (without it: the rule of the
    single admin, as in the exchange) have an active token?
    """
    if proprietaire is None:
        proprietaire = await _by_default(db)
    return await mdb.active_token(db, name_value, proprietaire) is not None


def self_revocation_refusal(kind: str, is_operator: bool) -> Optional[AgoraError]:
    """Only the token of a MACHINE revokes itself (`POST /v2/poste/revoquer`, the
    installer removing an old installation). Never the operator, the interface
    or an application: their revocation stays an administrator action. Pure.
    """
    if kind == "machine" and not is_operator:
        return None
    return AgoraError(403, "revocation_refusee",
                      why="Only a machine token can revoke itself; this one is "
                          + ("the operator token." if is_operator else f"of type {kind}."),
                      what_to_do="Revoke it from the interface (Machines view), if needed.")


async def revoke_self(db, machine_id: int, machine: str, token_id: int, raison: str,
                       now: str) -> dict:
    """`POST /v2/poste/revoquer`: the calling token (and only it) is revoked, the
    machine's open sessions ended, like a revocation by the administrator.
    """
    result = await mdb.revoke_token(db, machine_id, token_id, "installeur", raison[:300], now)
    if result is None:  # pragma: no cover - le jeton vient d'etre accepte
        raise AgoraError(409, "deja_revoque", why="This token is no longer active.",
                         what_to_do="Nothing to do.")
    await thread_actions.end_of_sessions(db, result["sessions_ended_ids"])
    return {"machine": machine, "revoked_at": now, "sessions_ended": result["sessions_ended"]}


def rotation_refusal(kind: str, is_operator: bool) -> Optional[AgoraError]:
    """Only the token of a MACHINE renews itself. Never the operator, the
    interface or an application: their token is replaced by an administrator
    action. Pure.
    """
    if kind == "machine" and not is_operator:
        return None
    return AgoraError(
        403, "rotation_refusee",
        why="Only a machine token can renew itself; this one is "
            + ("the operator token." if is_operator else f"of type {kind}."),
        what_to_do="Replace it through an administrator action (Machines view).")


async def renew(db, m, cfg, now: str) -> dict:
    """`POST /v2/poste/rotation`: the connector asks to renew the token of ITS
    machine.

    - active token issued less than `rotation_jeton_j` days ago: nothing is
      changed, `{renouvele: false, prochaine_le}`;
    - active token due: a new token replaces the old one, which remains valid
      for `rotation_recouvrement_s` seconds;
    - token in overlap: the rotation is caught up right away (the connector did
      not write the new token);
    - never an end of session. A revoked machine no longer has an
      authenticating token: 401 `jeton_revoque` before getting here.
    """
    refus = rotation_refusal(m.kind, m.is_operator)
    if refus is not None:
        raise refus
    now_dt = clock.parse(now)
    period_s = int(cfg.rotation_jeton_j * 86400)
    row = await mdb.find_token_by_id(db, m.token_id)
    in_overlap = row["revoked_at"] is not None
    if not in_overlap:
        due = rotation.deadline(clock.parse(row["issued_at"]), period_s)
        if now_dt < due:
            return {"renouvele": False, "emis_le": row["issued_at"],
                    "prochaine_le": clock.format_dt(due)}
    tok = auth.generate_token()
    result = await mdb.rotate_token(db, m.machine_id, m.token_id, auth.fingerprint(tok), now)
    if result is None:
        raise AgoraError(
            409, "rotation_impossible",
            why="This token is no longer the machine's token: it was replaced or revoked in the meantime.",
            what_to_do="Nothing to do; re-read the token file, or re-enroll the machine "
                       "(`agora enroler`).", headers=NO_STORE)
    return {"renouvele": True, "token": tok, "machine": m.machine, "emis_le": now,
            "prochaine_le": clock.format_dt(rotation.deadline(now_dt, period_s)),
            "recouvrement_s": cfg.rotation_recouvrement_s}


def enrollment_view(e: dict, now_dt, active_machine: Optional[str] = None) -> dict:
    """The row of an enrollment. `machine_active`: the machine of that name has
    had an active token since that date: the approval is then a replacement,
    which the card proposes as such ("Replace machine X").
    """
    return {
        "user_code": rules.display_user_code(e["user_code"]),
        "machine": e["machine_name"],
        "kind": e["kind"],
        # The account the machine will belong to (null: a request from before
        # v90).
        "compte": e["compte"],
        "state": e["state"],
        "requested_ip": e["requested_ip"],
        "requested_at": e["requested_at"],
        "age_s": _age_s(now_dt, e["requested_at"]),
        "expires_at": e["expires_at"],
        "expires_in_s": max(0, -_age_s(now_dt, e["expires_at"])),
        "polls_count": e["polls_count"],
        "decided_at": e["decided_at"],
        "decided_by": e["decided_by"],
        "decision_note": e["decision_note"],
        "replace": bool(e["replace_active"]),
        "delivered_at": e["delivered_at"],
        "machine_active": active_machine,
    }


def enrollment_for_you(e: dict) -> dict:
    """A pending enrollment request in "For You": the announced machine, its type,
    the real IP of the request, the code to compare with the machine's. Never
    the device_code or its fingerprint. Neither `age_min` nor `expires_in_s`:
    they moved every second, the poll's 304 was dead; `requested_at` and
    `expires_at` are enough for the client. Pure.
    """
    return {
        "user_code": rules.display_user_code(e["user_code"]),
        "machine": e["machine_name"],
        "kind": e["kind"],
        "requested_ip": e["requested_ip"],
        "requested_at": e["requested_at"],
        "expires_at": e["expires_at"],
    }


async def enrollments_for_you(db, now_dt, login: Optional[str]) -> list[dict]:
    """The pending requests not yet due, oldest first (read-only: sweeping the due
    ones stays on screen). Those that name this account (`login`), the only
    ones they can approve.
    """
    now = clock.format_dt(now_dt)
    rows = [e for e in await mdb.list_enrollments(db, "en_attente", 50, 0)
            if e["expires_at"] > now and login is not None and e["compte"] == login]
    return [enrollment_for_you(e) for e in reversed(rows)]


async def page_enrollments(db, state: Optional[str], limit: int, offset: int,
                           now: str, proprietaire: Optional[int] = None) -> tuple[list[dict], int]:
    """`GET /v2/admin/enrollments`: sweeps the due codes (lazy update) then
    returns the page, already formatted. A pending code whose machine already
    has an active token at `proprietaire` (the one who would approve) says so
    (`machine_active`).
    """
    await mdb.expire_stale(db, now)
    total = await mdb.count_enrollments(db, state)
    rows = await mdb.list_enrollments(db, state, limit, offset)
    now_dt = clock.parse(now)
    if proprietaire is None and any(e["state"] == "en_attente" for e in rows):
        proprietaire = await _by_default(db)
    out = []
    for e in rows:
        active = None
        if e["state"] == "en_attente":
            t = await mdb.active_token(db, e["machine_name"], proprietaire)
            active = t["issued_at"] if t else None
        out.append(enrollment_view(e, now_dt, active))
    return out, total


async def decidable(db, raw_code: str, now: str) -> dict:
    """The enrollment the code designates, if it can still be decided; otherwise
    404/409 (moved from `routes/admin.py:_decidable`).
    """
    code = rules.normalize_user_code(raw_code)
    e = await mdb.find_enrollment_by_code(db, code) if code else None
    if e is None:
        raise AgoraError(
            404, "code_inconnu",
            why=f"No enrollment request carries code `{raw_code}`.",
            what_to_do="Check the code on the machine (6 letters, e.g. KXQ-TPM); "
                       "list pending codes: GET /v2/admin/enrollments.",
            resource="enrollment", id=raw_code)
    refusal = rules.decision_refusal(e["state"], clock.parse(now), clock.parse(e["expires_at"]))
    if refusal == "code_expire":
        await mdb.mark_expired(db, e["id"])
        raise AgoraError(
            409, "code_expire",
            why=f"Code {rules.display_user_code(e['user_code'])} expired on "
                f"{e['expires_at']}.",
            what_to_do="Ask the machine to run `agora enroler` again and provide "
                       "the new code.",
            machine=e["machine_name"])
    if refusal == "deja_decide":
        raise AgoraError(
            409, "deja_decide",
            why=f"Code {rules.display_user_code(e['user_code'])} is already "
                f"`{e['state']}` (by {e['decided_by'] or '-'}, {e['decided_at'] or '-'}).",
            what_to_do="Nothing to redo. For new access, the machine runs "
                       "`agora enroler` again.",
            state=e["state"], machine=e["machine_name"])
    return e


async def approve_machine(db, e: dict, requested_machine: Optional[str], replace: bool,
                    operator: str, now: str, proprietaire: Optional[int] = None) -> dict:
    """`POST /v2/admin/enrollments/{code}/approve`: valid name, no conflict of
    type or active token without `replace`, then the decision. The machine
    created at handover will belong to `proprietaire` (the approving user); the
    conflicts (type, active token) are read at their end (never by name alone).
    Only if the request names this account (`rules.compte_refuse`); otherwise
    409 `compte_different` or `sans_compte`, nothing written.
    """
    name = (requested_machine or e["machine_name"]).strip()
    verify_name(name)
    if proprietaire is None:
        proprietaire = await _by_default(db)
    approver_row = await mdb.login_of(db, proprietaire)
    refus = rules.rejected_account(e["compte"], approver_row)
    if refus == "sans_compte":
        raise AgoraError(
            409, "sans_compte",
            why=f"Request {rules.display_user_code(e['user_code'])} does not name the account "
                "that will own the machine (older client): approving it would assign it "
                "to the approver, regardless of who uses it.",
            what_to_do="Deny this code. The machine should run `agora enroler --compte "
                       "<identifier>` (up-to-date client), or install via an install code "
                       "created in its user's interface.",
            machine=e["machine_name"])
    if refus == "compte_different":
        raise AgoraError(
            409, "compte_different",
            why=f"Request {rules.display_user_code(e['user_code'])} is for account "
                f"`{e['compte']}`, not `{approver_row}`: approved here, the machine "
                f"would belong to `{approver_row}`, and its agents too.",
            what_to_do=f"Deny this code. `{e['compte']}` installs their machine with an install "
                       "code created in their own interface (Machines view, "
                       "\"Install this machine\").",
            machine=e["machine_name"], compte=e["compte"])
    existing = await mdb.machine_by_name(db, name, proprietaire)
    if existing is not None and existing["kind"] != e["kind"]:
        raise AgoraError(
            409, "type_different",
            why=f"`{name}` already exists as {existing['kind']}, while the request is for "
                f"{e['kind']}. An application enrolls as a separate machine.",
            what_to_do="Approve under another name (`machine` field), for example "
                       f"`{name}-app`.",
            machine=name, existing_kind=existing["kind"])
    active = await mdb.active_token(db, name, proprietaire)
    if active is not None and not replace:
        raise AgoraError(
            409, "machine_active",
            why=f"`{name}` already has an active token (issued on {active['issued_at']}).",
            what_to_do="If the machine should receive a new token, approve with "
                       "`replace: true`: the old one will be revoked at delivery. Otherwise, "
                       "deny the code or approve under another name.",
            machine=name, active_since=active["issued_at"])
    if not await mdb.approve_enrollment(db, e["id"], name, replace, operator, now,
                                        proprietaire):
        raise AgoraError(409, "deja_decide", why="The code was just decided elsewhere.",
                         what_to_do="Re-read GET /v2/admin/enrollments?state=tous.")
    return {
        "user_code": rules.display_user_code(e["user_code"]),
        "state": "approuve",
        "machine": name,
        "kind": e["kind"],
        "requested_ip": e["requested_ip"],
        "replace": replace and active is not None,
        "decided_by": operator,
        "decided_at": now,
    }


async def refuse_one(db, e: dict, reason: str, operator: str, now: str) -> dict:
    """`POST /v2/admin/enrollments/{code}/deny`."""
    if not await mdb.deny_enrollment(db, e["id"], operator, reason, now):
        raise AgoraError(409, "deja_decide", why="The code was just decided elsewhere.",
                         what_to_do="Re-read GET /v2/admin/enrollments?state=tous.")
    return {"user_code": rules.display_user_code(e["user_code"]), "state": "refuse",
            "machine": e["machine_name"], "decided_by": operator, "decided_at": now}


# -- machines and revocation -------------------------------------------------

machine_by_name = mdb.machine_by_name
identities_of = mdb.identities_of


async def page_machines(db, limit: int, offset: int, window_s: float, now_dt, *,
                        user_id: Optional[int], retired: bool = False
                        ) -> tuple[list[dict], int, Optional[dict]]:
    """`GET /v2/admin/machines`: the page, already joined to the active identities
    of each machine over the `pulse.window_s` window, and formatted. Only the
    machines of `user_id`, on whose behalf the caller acts (rule 1: another
    interface user sees none of the user's machines); without a user, none. The
    operator is a separate object (third value), never in `items`. `retired`
    puts the retired machines back into `items`.
    """
    from datetime import timedelta
    if user_id is None:
        return [], 0, None
    total = await mdb.count_machines(db, user_id, retired=retired)
    rows = await mdb.list_machines(db, limit, offset, user_id, retired=retired)
    idents = await mdb.identities_of(
        db, [r["id"] for r in rows], clock.format_dt(now_dt),
        clock.format_dt(now_dt - timedelta(seconds=float(window_s))))
    items = [removal.machine_view(r, idents.get(r["id"], [])) for r in rows]
    return items, total, removal.operator_view(await mdb.operator_of(db, user_id))


async def revoke_one(db, name: str, reason: str, operator: str, now: str, *,
                   user_id: Optional[int]) -> dict:
    """`POST /v2/admin/machines/{name}/revoke`: unknown (404), already revoked
    (409 with the last revocation if known), or revoked with the end of the
    open sessions. The machine of a user other than `user_id` is unknown (404,
    rule 9).
    """
    m = await mdb.machine_by_name(db, name, user_id) if user_id is not None else None
    if m is None:
        raise AgoraError(
            404, "inconnu", why=f"No machine `{name}` on this instance.",
            what_to_do="See GET /v2/admin/machines.", resource="machine", id=name)
    result = await mdb.revoke_machine(db, m["id"], operator, reason, now)
    if result is None:
        last = await mdb.last_revocation(db, m["id"])
        raise AgoraError(
            409, "deja_revoque",
            why=f"`{name}` has no active token"
                + (f" (revoked on {last['revoked_at']} by {last['revoked_by']})." if last
                   else "."),
            what_to_do="Nothing to do. To restore access: run `agora enroler` on the "
                       "machine.",
            machine=name)
    # Token revoked = end of the machine's open sessions, which leave the
    # threads they participated in.
    await thread_actions.end_of_sessions(db, result["sessions_ended_ids"])
    return {"machine": name, "revoked_at": now, "revoked_by": operator,
            "reason": reason, "sessions_ended": result["sessions_ended"]}


def _not_found(name: str) -> AgoraError:
    return AgoraError(
        404, "inconnu", why=f"No machine `{name}` on this instance.",
        what_to_do="See GET /v2/admin/machines.", resource="machine", id=name)


async def withdraw(db, name: str, reason: str, operator: str, now: str, *,
                  user_id: Optional[int]) -> dict:
    """`POST /v2/admin/machines/{name}/retirer`: revokes the active token if there
    is one, then hides the machine. The operator: 409
    `operateur_non_retirable`. Already retired: 409 `deja_retire`. Unknown, or
    another user's: 404 `inconnu`, like revocation.
    """
    m = await mdb.machine_by_name(db, name, user_id) if user_id is not None else None
    if m is None:
        raise _not_found(name)
    refus = removal.removal_refusal(name, bool(m["is_operator"]), m["retired_at"])
    if refus is not None:
        raise refus
    result = await mdb.retire_machine(db, m["id"], operator, reason, now)
    if result is None:
        m = await mdb.machine_by_name(db, name, user_id)
        if m is None:
            raise _not_found(name)
        refus = removal.removal_refusal(name, bool(m["is_operator"]), m["retired_at"])
        raise refus if refus is not None else _not_found(name)
    await thread_actions.end_of_sessions(db, result["sessions_ended_ids"])
    return {"machine": name, "retired_at": result["retired_at"],
            "revoked_at": result["revoked_at"], "revoked_now": result["revoked_now"],
            "sessions_ended": result["sessions_ended"]}


async def merge_machines(
    db,
    source_name: str,
    target_name: str,
    reason: str,
    operator: str,
    now: str,
    *,
    user_id: Optional[int],
) -> dict:
    """Merges duplicate enrollment `source_name` into `target_name` for `user_id`."""
    source = await mdb.machine_by_name(db, source_name, user_id) if user_id is not None else None
    if source is None:
        raise _not_found(source_name)
    target = await mdb.machine_by_name(db, target_name, user_id) if user_id is not None else None
    if target is None:
        raise _not_found(target_name)
    refus = removal.merge_refusal(source, target)
    if refus is not None:
        raise refus
    clean_reason = (reason or "").strip() or f"Merged into {target['name']}"
    result = await mdb.merge_machine(db, source["id"], target["id"], operator, clean_reason[:300], now)
    if result["sessions_ended_ids"]:
        await thread_actions.end_of_sessions(db, result["sessions_ended_ids"])
    return {
        "source": source["name"],
        "target": target["name"],
        "retired_at": result["retired_at"],
        "revoked_now": result["revoked_now"],
        "sessions_ended": result["sessions_ended"],
        "presences_archived": result["presences_archived"],
        "presences_transferred": result["presences_transferred"],
        "ignored_transferred": result["ignored_transferred"],
    }
