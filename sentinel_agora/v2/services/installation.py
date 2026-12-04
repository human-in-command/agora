"""Installation codes, service side: the crossing point between
`routes/installation.py` and `db/installation.py`. The pure rules stay in
`domain/installation.py`; the enrollment and code exchange logic itself
(validations, decisions, withdrawal on code collision) lives here, no longer in
the route.
"""

from __future__ import annotations

import sqlite3
from typing import Optional

from .. import auth, clock
from ..db import installation as idb
from ..domain import enrollment
from ..domain import installation as rules
from ..errors import AgoraError
from . import thread_actions, machines


def _refusal(status: int, code: str, why: str, what_to_do: str, **ctx) -> AgoraError:
    return AgoraError(status, code, why=why, what_to_do=what_to_do, headers=machines.NO_STORE,
                      **ctx)


async def create_code(db, cfg, base: str, machine: Optional[str], by: str, now: str,
                     proprietaire: Optional[int] = None) -> dict:
    """`POST /v2/ui/installations`: creates an installation code, tied to an
    existing machine if `machine` is given ("Reinstall"). 404 `inconnu` if that
    machine does not exist or does not belong to `proprietaire` (before, the
    name alone was enough, and exchanging a code tied to someone else's machine
    revoked its token and returned their own); 429 `trop_de_codes` if too many
    codes of `proprietaire` are already alive; withdrawal on code collision
    (`sqlite3.IntegrityError` is no longer caught in the route).
    """
    machine_id, name_value = None, None
    if machine is not None:
        m = (await machines.machine_by_name(db, machine.strip(), proprietaire)
             if proprietaire is not None else None)
        if m is None:
            raise AgoraError(404, "inconnu", why=f"Unknown machine {machine}.",
                             what_to_do="Without a machine, the code enrolls a new machine.")
        machine_id, name_value = m["id"], m["name"]
    if await idb.alive(db, now, proprietaire) >= cfg.installation_max_vivants:
        raise AgoraError(429, "trop_de_codes",
                         why=f"{cfg.installation_max_vivants} installation codes are already "
                             "valid.",
                         what_to_do=f"Use them, or wait for them to expire "
                                    f"({cfg.installation_ttl_s // 60} min at most).")
    expire = clock.format_dt(enrollment.expiry(clock.parse(now), cfg.installation_ttl_s))
    for _ in range(10):
        code = rules.new_code()
        try:
            await idb.create(db, rules.digest(code), machine_id, by, now, expire,
                            proprietaire)
            break
        except sqlite3.IntegrityError:
            continue
    else:  # pragma: no cover - 30^8 codes
        raise AgoraError(500, "epuisement_codes",
                         why="No free installation code after 10 attempts.",
                         what_to_do="Retry creating a code.")
    return {"code": rules.show(code), "machine": name_value, "expire_le": expire,
            "expires_in": cfg.installation_ttl_s, "commandes": rules.commands(base, code)}


async def _exchangeable_code(db, raw_code_text: str, raw_machine: Optional[str], ip: str,
                            now: str) -> dict:
    """The code's row if it can still be exchanged; otherwise the refusal that
    says why (malformed, unknown, already used, expired), traced.
    """
    defaut = rules.default_code(raw_code_text)
    if defaut is not None:
        # "malformed code: character « ~ »" rather than "unknown" (beta test).
        await machines.note_refusal(db, "code_installation_mal_forme", "-", ip, now)
        raise _refusal(400, rules.MALFORMED, why=f"Malformed installation code: {defaut}.",
                     what_to_do="Copy the code shown by the administrator (8 characters, e.g. "
                                "K7QM-2XPA: digits 2-9 and uppercase letters without O, I, L, or U).",
                     defaut=defaut)
    code = rules.canonical(raw_code_text)
    line = await idb.find(db, rules.digest(code)) if code else None
    if line is None:
        await machines.note_refusal(db, "code_installation_inconnu", "-", ip, now)
        raise _refusal(400, rules.UNKNOWN, why="This installation code does not exist.",
                     what_to_do="Copy the code shown by the administrator (8 characters, e.g. "
                                "K7QM-2XPA), or ask for a new one.")
    topic = line["machine_liee"] or (raw_machine or "-").strip()[:63]
    why_text = rules.refus(line["used_at"], clock.parse(line["expires_at"]), clock.parse(now))
    if why_text == rules.USED:
        await machines.note_refusal(db, "code_installation_utilise", topic, ip, now)
        raise _refusal(400, rules.USED,
                     why="This installation code has already been used: it is single-use.",
                     what_to_do="The token is in ~/.agora/jeton on the machine that used it. "
                                "Otherwise, create a new code in your own UI (Machines view).")
    if why_text == rules.EXPIRE:
        await machines.note_refusal(db, "code_installation_expire", topic, ip, now)
        raise _refusal(400, rules.EXPIRE, why="This installation code has expired (10 min).",
                     what_to_do="Create a new one in your own UI (Machines view) and paste it "
                                "right away.")
    return line


async def verify_code(db, raw_code_text: str, raw_machine: Optional[str], ip: str,
                        now: str) -> dict:
    """`POST /v2/enroll/installation/verifier`: the code and the name judged
    BEFORE the installation page validates, consuming and creating nothing:
    `{machine, etat: libre|existe|liee, liee}`. The refusals of the code are
    those of the exchange (traced likewise); an invalid name: 422. The machine
    is looked up at the code's owner, as in the exchange.
    """
    line = await _exchangeable_code(db, raw_code_text, raw_machine, ip, now)
    linked = line["machine_liee"]
    name_value = linked or (raw_machine or "").strip()
    if not linked:
        if not name_value:
            raise _refusal(422, "machine_requise", why="The machine name is missing.",
                         what_to_do="Provide `machine`.")
        if not machines.valid_name(name_value):
            raise machines.invalid_name(name_value)
    enabled = not linked and await machines.active_token_row(db, name_value, line["owner_user_id"])
    return {"machine": name_value, "etat": rules.state_name(linked, enabled), "liee": linked}


async def exchange_code(db, raw_code_text: str, raw_machine: Optional[str], ip: str,
                        now: str) -> dict:
    """`POST /v2/enroll/installation`: exchanges the code for a machine token,
    once only. Returns `{token, machine, kind, replaced}`.
    """
    line = await _exchangeable_code(db, raw_code_text, raw_machine, ip, now)
    linked = line["machine_liee"]
    name_value = (raw_machine or "").strip()
    if linked:
        if name_value and name_value != linked:
            raise _refusal(409, "machine_differente",
                         why=f"This code reinstalls machine `{linked}`, not `{name_value}`.",
                         what_to_do=f"Retry without --machine, or from `{linked}`.",
                         machine=linked)
        name_value = linked
    elif not name_value:
        raise _refusal(422, "machine_requise", why="The machine name is missing.",
                     what_to_do="Provide `machine`: the machine's short name "
                                "(`hostname -s`, lowercase).")
    elif not machines.valid_name(name_value):
        raise machines.invalid_name(name_value)
    tok = auth.generate_token()
    r = await idb.exchange(db, line["id"], name_value, bool(linked), auth.fingerprint(tok), now, ip)
    if r["status"] == "deja_utilise":
        await machines.note_refusal(db, "code_installation_utilise", name_value, ip, now)
        raise _refusal(400, rules.USED, why="This code was just used by another exchange.",
                     what_to_do="A code is single-use. Create a new one in your own UI "
                                "(Machines view).")
    if r["status"] == "machine_existe":
        await machines.note_refusal(db, "machine_existe", name_value, ip, now)
        raise _refusal(409, "machine_existe",
                     why=f"`{name_value}` is already enrolled with an active token.",
                     what_to_do="Choose another name, or rerun agora installer and choose "
                                f"replacing machine {name_value} (the administrator approves it in "
                                "Agora, Enrollments view).", machine=name_value)
    if r["sessions_ended_ids"]:
        # Token replaced = end of the open sessions of the former machine,
        # which leave the threads they participated in.
        await thread_actions.end_of_sessions(db, r["sessions_ended_ids"])
    return {"token": tok, "machine": r["machine"], "kind": "machine", "replaced": r["replaced"]}
