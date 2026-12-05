"""People: organizations, teams, invitations, departure (glossary). The rules are
pure (`domain/personnes.py`); here we read, decide through them, write, and
every action leaves its line in `audit_log`.

- **Create an organization**: the platform admin. It is born with its team
  "Général" and without members; the admin does not enter it (they do not read
  its content, rule 9): they invite its first owner into it.
- **Invite**: a single-use code, shown ONCE in the response (the database only
  keeps its fingerprint, it is written in no log), a role, an optional team, an
  expiry, and the e-mail address of the invitee (mandatory, it is the
  identifier of their future account; declared, no e-mail is sent).
- **Arrive**: an invitee without an account chooses their identifier and
  personal code (the "code" factor), their account takes the invitation's
  address; an already signed-in user joins with their own (one account per
  person), their address does not change. They enter the default team (except a
  `guest`), and the invitation's team; they receive their human row if they do
  not have one (on the machine of its interface, without a machine of their
  own).
- **Teams**: an admin of the organization creates them (and is automatically a
  member), adds and removes members of the organization.
- **Departure** (leaving, or removed by an admin): their teams and membership
  go, then their participations in the organization's team threads (their human
  row, the agents of their machines), each traced by a system line; their
  messages stay signed, their machines do not move (rule 1).

`user_id` None (command-line administration tool): the system, with the
platform admin's rights; the invitation is created in the name of the only
platform admin.
"""

from __future__ import annotations

from typing import Optional

from .. import auth
from ..db import announcements as annonces_db
from ..db import availability as ddb
from ..db import identities
from ..db import threads as tdb
from ..db.people import connexion as cdb
from ..db.people import organizations as odb
from ..db.people.reads import (AddressTaken, display_names, set_user,
                                     default_owner, user_by_email,
                                     user_by_login)
from ..domain import availability as dd
from ..domain import events as ev
from ..domain import people as rules
from ..domain.refus import RefusDomaine, champ_invalide, field


def _name(raw: Optional[str], field_name: str) -> str:
    nom = rules.valid_name(raw)
    if nom is None:
        raise champ_invalide(f"The name must be 1 to {rules.NAME_MAX} characters.",
                             "Enter a name.", field(field_name, "length"))
    return nom


def _label(raw: Optional[str]) -> Optional[str]:
    if raw is None or not raw.strip():
        return None
    return _name(raw, "label")


async def _rights(con, user_id: Optional[int], org_id: int) -> rules.Rights:
    """The caller's rights on the organization; a nonexistent organization is
    treated like an organization one does not see.
    """
    if await odb.organization(con, org_id) is None:
        raise rules.unknown_organization()
    if user_id is None:
        return rules.Rights(platform_admin=True, role=None)
    u = await odb.user(con, user_id)
    return rules.Rights(platform_admin=bool(u and u["platform_admin"]),
                         role=await odb.role_in(con, org_id, user_id))


async def _team_of(con, team_id: int, org_id: Optional[int] = None) -> dict:
    t = await odb.team_row(con, team_id)
    if t is None or (org_id is not None and t["organization_id"] != org_id):
        raise RefusDomaine(404, "equipe_inconnue", why="No team with this ID.",
                           what_to_do="Reload the People screen.")
    return t


async def _member_by_login(con, org_id: int, login: str) -> tuple[int, str]:
    """(id, role) of member `login` of the organization, or 404."""
    uid = await user_by_login(con, (login or "").strip().lower())
    role = await odb.role_in(con, org_id, uid) if uid is not None else None
    if role is None:
        raise RefusDomaine(404, "pas_membre", why=f"`{login}` is not a member of "
                           "the organization.", what_to_do="Invite them first.")
    return uid, role


# -- reading
# --------------------------------------------------------------------------------------


async def vue(db, user_id: int, now: str) -> dict:
    """The user's "People" screen: their organizations (members, teams;
    invitations if they manage them) and, if they are platform admin, the other
    organizations, reduced to their name and accounts.
    """
    async with db.transaction() as con:
        u = await odb.user(con, user_id)
        admin = bool(u and u["platform_admin"])
        orgs = []
        miennes = await odb.organizations_of(con, user_id)
        for o in miennes:
            manager = o["role"] in rules.MANAGER_ROLES
            membres = await odb.membres(con, o["id"])
            logins = {m["login"] for m in membres}
            invs = []
            if manager:
                # Who invited or used, if not (or no longer) a member:
                # anonymous (the platform admin who invited the first owner
                # does not appear by their identifier).
                for i in await odb.invitations(con, o["id"]):
                    invs.append({**i, "state": rules.invitation_state(i, now),
                                 "created_by": i["created_by"] if i["created_by"] in logins
                                 else None,
                                 "used_by": i["used_by"] if i["used_by"] in logins else None})
            orgs.append({
                "id": o["id"], "name": o["name"], "state": o["state"], "my_role": o["role"],
                "can_manage": manager,
                "members": [{"login": m["login"], "display_name": m["display_name"],
                             "email": m["email"],
                             "role": m["role"], "since": m["created_at"],
                             "state": m["state"],
                             "is_me": m["id"] == user_id}
                            for m in membres],
                "teams": await odb.equipes(con, o["id"]),
                "invitations": invs,
                # The removed accounts (who arrived through one of its
                # invitations), which its admins disable or re-enable;
                # `elsewhere`: another organization counts them (the action is
                # not this one's).
                "former": [{"login": r["login"], "display_name": r["display_name"],
                            "email": r["email"], "state": r["state"],
                            "elsewhere": r["autres"] > 0}
                           for r in await odb.removed_accounts(con, o["id"])] if manager else [],
            })
        if admin:
            view_list = {o["id"] for o in miennes}
            for o in await odb.all_organizations(con):
                if o["id"] not in view_list:
                    orgs.append({"id": o["id"], "name": o["name"], "state": o["state"],
                                 "my_role": None, "can_manage": False,
                                 "member_count": o["member_count"],
                                 "team_count": o["team_count"]})
    return {"me": {"login": u["login"], "display_name": u["display_name"],
                   "email": u["email"]} if u else None,
            "platform_admin": admin, "organizations": orgs,
            "roles": list(rules.ROLES_MEMBER)}


# -- actions
# -------------------------------------------------------------------------------------


async def new_organization(db, user_id: Optional[int], name: str, now: str) -> dict:
    nom = _name(name, "name")
    async with db.transaction() as con:
        if user_id is not None:
            u = await odb.user(con, user_id)
            rules.can_create_organization(bool(u and u["platform_admin"]))
        if await odb.organization_by_name(con, nom) is not None:
            raise RefusDomaine(409, "nom_pris", why=f"An organization is already named \"{nom}\".",
                               what_to_do="Choose another name.")
        org, team = await odb.set_organization_only(con, nom, now)
        await odb.log(con, now, "organization.create", actor_user_id=user_id,
                              object_type="organization", object_id=org,
                              details={"name": nom})
    return {"id": org, "name": nom, "default_team_id": team}


async def invite_person(db, user_id: Optional[int], org_id: int, role: str, team_id: Optional[int],
                  label: Optional[str], now: str, ttl_h: float,
                  email: Optional[str] = None) -> dict:
    """Creates the invitation; returns its code, in plaintext, this once only.
    `email` is optional: when omitted, a shareable invitation link is created
    and the invitee chooses their display name and personal code on arrival.
    When provided, it is validated (422 if malformed).
    """
    pour = _label(label)
    adresse = rules.email_or_refusal(email) if (email or "").strip() else None
    code = rules.new_code()
    expired = rules.expiry(now, ttl_h)
    async with db.transaction() as con:
        rules.can_invite(await _rights(con, user_id, org_id), role)
        if team_id is not None:
            await _team_of(con, team_id, org_id)
        auteur = user_id if user_id is not None else await default_owner(con)
        inv = await odb.create_invitation(
            con, rules.code_fingerprint(rules.normalize_code(code)), org_id, team_id, role,
            pour, auteur, now, expired, adresse)
        await odb.log(con, now, "invitation.create", actor_user_id=user_id,
                              object_type="invitation", object_id=inv,
                              details={"organization_id": org_id, "role": role,
                                       "team_id": team_id, "label": pour,
                                       "email": adresse, "expires_at": expired})
    return {"id": inv, "code": code, "role": role, "team_id": team_id, "label": pour,
            "email": adresse, "expires_at": expired}


async def cancel_invitation(db, user_id: Optional[int], org_id: int, inv_id: int,
                              now: str) -> dict:
    async with db.transaction() as con:
        d = await _rights(con, user_id, org_id)
        inv = await odb.invitation(con, inv_id)
        if inv is None or inv["organization_id"] != org_id:
            rules.usable_invitation(None, now)
        if user_id is not None:
            rules.can_revoke(d, inv["created_by_user_id"] == user_id)
        rules.usable_invitation(inv, now)
        await odb.cancel_invitation(con, inv_id, now)
        await odb.log(con, now, "invitation.revoke", actor_user_id=user_id,
                              object_type="invitation", object_id=inv_id,
                              details={"organization_id": org_id})
    return {"id": inv_id, "revoked_at": now}


def _active_organization(org: Optional[dict]) -> None:
    if org is None or org["state"] != "active":
        raise RefusDomaine(410, "organisation_suspendue",
                           why="The organization of this invitation is suspended.",
                           what_to_do="Contact the person who sent the invitation.")


async def check_invitation(db, code: str, now: str) -> None:
    """The invitation checked read-only (unknown 404, no longer usable 410,
    suspended organization 410), BEFORE the caller derives the personal code
    (16 MiB scrypt): a wrong invitation code now only costs a read. `accepter`
    checks it again in its transaction (it may have been used meanwhile).
    """
    raw = rules.normalize_code(code)
    inv = await odb.read_invitation(db, rules.code_fingerprint(raw)) if raw else None
    rules.usable_invitation(inv, now)
    _active_organization(await odb.read_organization(db, inv["organization_id"]))


async def invitation_preview(db, code: str, now: str) -> dict:
    """What the arrival screen shows before creating the account: the
    organization, the role, the invitation's address (their future sign-in
    identifier) and the proposed display name. Read-only; same refusals as
    `verifier_invitation`. The bearer of the code is the invitee: the address
    is shown to them only.
    """
    raw = rules.normalize_code(code)
    inv = await odb.read_full_invitation(db, rules.code_fingerprint(raw)) if raw else None
    rules.usable_invitation(inv, now)
    _active_organization({"state": inv["organization_state"]})
    adresse = rules.valid_email(inv.get("email"))
    nom = None
    if adresse is not None:
        nom = rules.free_name(rules.name_from_email(adresse),
                               await odb.read_display_names(db))
    return {"organization": inv["organization"], "role": inv["role"], "email": adresse,
            "display_name": nom}


async def accept(db, code: str, now: str, *, user_id: Optional[int] = None,
                   login: Optional[str] = None, display_name: Optional[str] = None,
                   email: Optional[str] = None, facteur: Optional[dict] = None) -> dict:
    """An invitee's arrival. `user_id`: the already signed-in user, who joins with
    their account. Otherwise `login` and `facteur` (the "code" factor already
    derived by the caller, `interface.facteur`: this module never sees the
    personal code) create their account. A single transaction: refused, it
    leaves nothing, and the invitation remains usable.
    """
    raw = rules.normalize_code(code)
    nom = None
    if user_id is None:
        # The arrival no longer asks for a login. Given (API), it is checked;
        # otherwise it is derived from the invitation's address.
        login = (login or "").strip().lower() or None
        if login is not None and not identities.RE_NAME.match(login):
            raise champ_invalide(
                "The login must be 2 to 63 characters: lowercase letters, digits, and hyphens.",
                "Choose another login.", field("login", "format"))
        if facteur is None:
            raise champ_invalide("The personal code is missing.", "Choose a code of at least 8 "
                                 "characters.", field("personal_code", "missing"))
        if display_name and display_name.strip():
            nom = _name(display_name, "display_name")
    async with db.transaction() as con:
        inv = await odb.invitation_by_fingerprint(con, rules.code_fingerprint(raw)) \
            if raw else None
        rules.usable_invitation(inv, now)
        org = await odb.organization(con, inv["organization_id"])
        _active_organization(org)
        new = user_id is None
        if new:
            inv_email_raw = (inv.get("email") or "").strip()
            if inv_email_raw:
                adresse = rules.valid_email(inv_email_raw)
                if adresse is None:
                    raise RefusDomaine(409, "invitation_sans_adresse",
                                       why="This invitation carries an invalid e-mail address.",
                                       what_to_do="Ask for a new invitation sent to your address.")
            elif (email or "").strip():
                adresse = rules.email_or_refusal(email)
            else:
                adresse = None
            if adresse is not None and await user_by_email(con, adresse) is not None:
                raise rules.address_taken_err(adresse)
            all_logins = await odb.all_logins(con)
            if login is None:
                if adresse is not None:
                    login = rules.login_from_email(adresse, all_logins)
                elif nom is not None:
                    login = rules.login_from_email(nom + "@local", all_logins)
                else:
                    login = rules.login_from_email("member@local", all_logins)
            elif await user_by_login(con, login) is not None:
                raise RefusDomaine(409, "identifiant_pris",
                                   why=f"Login `{login}` is already taken.",
                                   what_to_do="Choose another one.")
            taken = await display_names(con)
            if nom is None:
                if adresse is not None:
                    nom = rules.free_name(rules.name_from_email(adresse), taken)
                else:
                    nom = rules.free_name(login, taken)
            else:
                rules.free_display_name(nom, taken)
            if adresse is not None:
                user_email = adresse
            else:
                candidate = f"{login}@agora.local"
                suffix = 2
                while await user_by_email(con, candidate) is not None:
                    candidate = f"{login}{suffix}@agora.local"
                    suffix += 1
                user_email = candidate
            try:
                uid = await set_user(con, login, nom, False, now, user_email)
            except AddressTaken:
                raise rules.address_taken_err(user_email) from None
            await cdb.set_code(con, uid, facteur, now)
        else:
            uid = user_id
            if await odb.role_in(con, org["id"], uid) is not None:
                raise RefusDomaine(409, "deja_membre",
                                   why=f"You are already a member of \"{org['name']}\".",
                                   what_to_do="Nothing to do: the invitation stays available for "
                                              "its intended recipient.")
        await odb.add_member(con, org["id"], uid, inv["role"], now)
        # "Général" for any role except `guest`, then the invitation's team.
        for team in rules.teams_on_arrival(
                inv["role"], await odb.default_team(con, org["id"]), inv["team_id"]):
            await odb.add_to_team(con, team, uid, now)
        # Their human row, without a machine of their own (that of its
        # interface): they can open a thread, join it, write in it. The one
        # they already have does not move.
        await identities.put_interface_human(con, uid, now)
        if not await odb.use_invitation(con, inv["id"], uid, now):
            rules.usable_invitation({**inv, "used_at": now}, now)
        if new:
            await odb.log(con, now, "user.create", actor_user_id=uid,
                                  object_type="user", object_id=uid,
                                  details={"login": login, "via": "invitation"})
        await odb.log(con, now, "invitation.accept", actor_user_id=uid,
                              object_type="invitation", object_id=inv["id"],
                              details={"organization_id": org["id"], "role": inv["role"]})
        u = await odb.user(con, uid)
    return {"user": {"id": uid, "login": u["login"], "display_name": u["display_name"],
                     "email": u["email"]},
            "new_user": new,
            "organization": {"id": org["id"], "name": org["name"], "role": inv["role"]}}


async def new_team(db, user_id: int, org_id: int, name: str, now: str) -> dict:
    nom = _name(name, "name")
    async with db.transaction() as con:
        rules.can_manage(await _rights(con, user_id, org_id))
        if await odb.team_by_name(con, org_id, nom) is not None:
            raise RefusDomaine(409, "nom_pris", why=f"A team is already named \"{nom}\".",
                               what_to_do="Choose another name.")
        team = await odb.set_team(con, org_id, nom, now)
        # Whoever creates the team is automatically a member.
        await odb.add_to_team(con, team, user_id, now)
        await odb.log(con, now, "team.create", actor_user_id=user_id,
                              object_type="team", object_id=team,
                              details={"organization_id": org_id, "name": nom})
    return {"id": team, "name": nom, "organization_id": org_id}


async def add_member_to_team(db, user_id: int, team_id: int, login: str, now: str) -> dict:
    async with db.transaction() as con:
        t = await odb.team_row(con, team_id)
        if t is None:
            raise rules.unknown_organization()
        rules.can_manage(await _rights(con, user_id, t["organization_id"]))
        cible, _ = await _member_by_login(con, t["organization_id"], login)
        if await odb.add_to_team(con, team_id, cible, now):
            await odb.log(con, now, "team.member.add", actor_user_id=user_id,
                                  object_type="team", object_id=team_id,
                                  details={"login": login})
    return {"team_id": team_id, "login": login}


async def drop_team_member(db, user_id: int, team_id: int, login: str, now: str) -> dict:
    """Removes `login` from the team. In the same transaction, what belongs to
    them (their human row, the agents of their machines) leaves the team's
    threads through the common withdrawal path, and their takes of the team's
    announcements become up for grabs again: added back, nothing revives
    without an action on their part.
    """
    departed: list[int] = []
    async with db.transaction() as con:
        t = await odb.team_row(con, team_id)
        if t is None:
            raise rules.unknown_organization()
        rules.can_manage(await _rights(con, user_id, t["organization_id"]))
        cible, _ = await _member_by_login(con, t["organization_id"], login)
        if await odb.remove_from_team(con, team_id, cible):
            parts = [p for p in await odb.team_participations(con, t["organization_id"],
                                                                   cible)
                     if p["team_id"] == team_id]
            withdrawn = await _remove_availabilities(
                con, cible, user_id, "equipe", now, team_id=team_id)
            await _leave_threads(con, parts, {"par": "equipe", "equipe": t["name"]},
                                    f"a été retiré de l'équipe {t['name']}", now, withdrawn)
            await annonces_db.release_from_owner(con, cible, now, team_id=team_id)
            departed = sorted({p["thread_id"] for p in parts})
            await odb.log(con, now, "team.member.remove", actor_user_id=user_id,
                                  object_type="team", object_id=team_id,
                                  details={"login": login, "threads": departed})
    return {"team_id": team_id, "login": login, "threads_left": departed}


def leave_data(p: dict, motif: dict, why_text: str) -> tuple[str, dict, Optional[str]]:
    """What the system line of a participation leaving its team thread says: (the
    departing one's name, `event_data` of `retrait`, the mandate-lifting line
    if they held it). The thread is a team's: the departing one is read there
    by their name only, never by their machine (like the withdrawal of an
    availability, `services/availability`). Pure.
    """
    retire = p["name"]
    data = {**motif, "retire": retire, "mandat_leve": p["mandate_holder"] == p["agent_id"]}
    lift = (f"Mandat levé : {retire}, qui le tenait, {why_text}. Le mandat est libre "
            "(flottant).") if data["mandat_leve"] else None
    return retire, data, lift


async def _remove_availabilities(con, cible: int, by: int, audit: str, now: str, *,
                                    team_id: Optional[int] = None,
                                    org_id: Optional[int] = None) -> dict:
    """The availabilities of what `cible` owns to the teams they leave are
    WITHDRAWN (not merely inactive: if they come back, they give them again
    themselves), with the withdrawal audit line. Returns (agent, team) -> team
    name, for the system line.
    """
    withdrawn = await ddb.remove_from_owner(con, cible, by, now, team_id=team_id,
                                                 org_id=org_id)
    for r in withdrawn:
        await odb.log(con, now, "availability.revoke", actor_user_id=by,
                              object_type="availability", object_id=r["id"],
                              details={"agent_id": r["agent_id"], "team_id": r["team_id"],
                                       "par": audit})
    return {(r["agent_id"], r["team_id"]): r["team_name"] for r in withdrawn}


async def _leave_threads(con, parts: list[dict], motif: dict, why_text: str,
                            now: str, withdrawn: Optional[dict] = None) -> None:
    """Each participation in `parts` leaves its team thread through the common
    withdrawal path (delivery not received, open requests, mandate), with its
    system line, inside the caller's transaction. An agent whose availability
    has just been withdrawn says so (`retirees`).
    """
    for p in parts:
        retire, data, lift = leave_data(
            p, dd.exit_reason(p, withdrawn or {}, motif, why_text), why_text)
        await tdb.remove_participant_in(con, p["thread_id"], p["agent_id"], retire, None,
                                        ev.texte("retrait", data), now, lift_mandate=lift,
                                        event_data=data)


async def leave(db, user_id: int, org_id: int, now: str) -> dict:
    return await _departure(db, user_id, org_id, None, now)


async def drop_member(db, user_id: int, org_id: int, login: str, now: str) -> dict:
    return await _departure(db, user_id, org_id, login, now)


async def _departure(db, user_id: int, org_id: int, login: Optional[str], now: str) -> dict:
    """A member's departure (themselves if `login` is None). Membership, teams
    and, in the SAME transaction: every participation in a team thread of the
    organization, removed through the common withdrawal path (delivery not
    received, open requests, mandate), with its system line, and their
    announcement takes released. Interrupted, nothing stays half done.
    """
    async with db.transaction() as con:
        d = await _rights(con, user_id, org_id)
        org = await odb.organization(con, org_id)
        if login is None:
            cible, role = user_id, d.role
            if role is None:
                raise rules.unknown_organization()
        else:
            if d.role is None:
                raise rules.unknown_organization()
            cible, role = await _member_by_login(con, org_id, login)
        rules.can_remove(d, user_id, cible, role, await odb.owner_count(con, org_id))
        parts = await odb.team_participations(con, org_id, cible)
        qui = (await odb.user(con, cible))["login"]
        await odb.drop_member(con, org_id, cible)
        await odb.log(con, now, "membership.leave" if cible == user_id
                              else "membership.remove", actor_user_id=user_id,
                              object_type="organization", object_id=org_id,
                              details={"login": qui, "role": role,
                                       "threads": sorted({p["thread_id"] for p in parts})})
        withdrawn = await _remove_availabilities(con, cible, user_id, "depart", now,
                                                   org_id=org_id)
        await _leave_threads(con, parts, {"par": "depart", "organisation": org["name"]},
                                f"a quitté l'organisation {org['name']}", now, withdrawn)
        await annonces_db.release_from_owner(con, cible, now, org_id=org_id)
    return {"organization_id": org_id, "login": qui,
            "threads_left": sorted({p["thread_id"] for p in parts})}


# -- rename the organization, disable an account ------------------------


async def change_organization_name(db, user_id: int, org_id: int, name: str, now: str) -> dict:
    """An admin of the organization renames it (name unique on the platform, as at
    creation).
    """
    nom = _name(name, "name")
    async with db.transaction() as con:
        rules.can_rename(await _rights(con, user_id, org_id))
        org = await odb.organization(con, org_id)
        other = await odb.organization_by_name(con, nom)
        if other is not None and other["id"] != org_id:
            raise RefusDomaine(409, "nom_pris", why=f"An organization is already named \"{nom}\".",
                               what_to_do="Choose another name.")
        if org["name"] != nom:
            await odb.change_organization_name(con, org_id, nom)
            await odb.log(con, now, "organization.rename", actor_user_id=user_id,
                                  object_type="organization", object_id=org_id,
                                  details={"avant": org["name"], "apres": nom})
    return {"id": org_id, "name": nom}


async def disable_member_account(db, user_id: int, org_id: int, login: str, now: str) -> dict:
    return await _account_state(db, user_id, org_id, login, "suspended", now)


async def reactivate_account(db, user_id: int, org_id: int, login: str, now: str) -> dict:
    return await _account_state(db, user_id, org_id, login, "active", now)


async def _account_state(db, user_id: int, org_id: int, login: str, etat: str,
                       now: str) -> dict:
    """Disable (`suspended`) or re-enable (`active`) an account of the
    organization (`regles.peut_desactiver`). Disabled, they no longer sign in
    (code, passkey) and their interface sessions drop; nothing else moves
    (membership, teams, machines, messages). Disabled, the tokens of their
    machines are refused (`auth.refus_compte_desactive`) and their open long
    waits drop; nothing is revoked. Re-enabled, they sign in again with their
    code and their machines resume: nothing else is given back to them.
    """
    async with db.transaction() as con:
        d = await _rights(con, user_id, org_id)
        c = await odb.account_as_seen_by(con, org_id, (login or "").strip().lower())
        if c is None:
            if d.role is None:
                raise rules.unknown_organization()
            raise RefusDomaine(404, "compte_inconnu",
                               why=f"`{login}` is not an account of this organization.",
                               what_to_do="Reload the People screen.")
        cible = rules.TargetAccount(id=c["id"], login=c["login"],
                                   platform_admin=bool(c["platform_admin"]), role=c["role"],
                                   lie=c["role"] is not None or bool(c["invite_ici"]),
                                   autres_organisations=c["autres"])
        managers = [g for g in await odb.active_managers(con, org_id) if g != cible.id]
        # Re-enabling removes no admin: the last-admin rule does not apply.
        rules.can_disable(d, user_id, cible, len(managers) if etat != "active" else 1)
        if await odb.set_account_state(con, cible.id, etat):
            await odb.log(con, now,
                                  "user.disable" if etat != "active" else "user.enable",
                                  actor_user_id=user_id, object_type="user", object_id=cible.id,
                                  details={"login": cible.login, "organization_id": org_id})
    # After the transaction: a long wait only drops for a written state.
    (auth.rendre_compte if etat == "active" else auth.couper_compte)(cible.id)
    return {"login": cible.login, "state": etat}
