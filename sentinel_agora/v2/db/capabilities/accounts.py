"""Accounts and quotas, pushed by the connector. Split out of `db/capabilities.py`.

An account is GLOBAL, with key `cle` (the provider's stable identifier,
otherwise `<f>:machine:<poste>`): two machines that consume the same account
write the same row. `comptes.capacites` carries the declaration (`presentes` /
`absentes` of `agora/account.quota.read`), plus `plan` and `postes`: `{machine:
{outils, vu_le, erreur, etat, cle}}`: which machine consumes it, for which
tools (attaching a session to its account), in which state (the owner's
choice), under which key (the one THAT machine pushes: the local key of a
linked account), and `principale` (the only machine that reads its quota,
`dc.machine_principale`). `quotas`: the latest measurement of each window (a
state, not a journal) and the machine that made it: the freshest wins.
`quotas_historique`: the journal, one row per received measurement, purged
beyond `HISTORIQUE_J` days as it goes: it is what draws the header trend, never
an estimate.
"""

from __future__ import annotations

import json
from datetime import timedelta
from typing import Iterable, Optional

from ... import clock
from .decode_json import decode_json
from ...domain.capabilities import main_machine, normalize_scope, quotas_to_purge
from .schema import merge_hosts, merge_quotas, local_machine

# Retention of the quota history, in days.
HISTORY_DAYS = 7


async def account_rows(db) -> list[dict]:
    """The global accounts, with their key (never shown as is by the views: it
    carries the provider identifier).
    """
    rows = await db.fetchall(
        "SELECT id, provider, label AS libelle, type, capabilities AS capacites, "
        "created_at AS cree_le, key AS cle, "
        # A tool account is only read by its owner.
        "owner_user_id AS proprietaire FROM tool_accounts ORDER BY id")
    for r in rows:
        r["capacites"] = decode_json(r["capacites"])
    return rows


async def quotas(db) -> list[dict]:
    return await db.fetchall(
        "SELECT tool_account_id AS compte_id, scope, \"window\" AS fenetre, "
        "utilization AS utilisation, resets_at AS remise_le, measured_at AS mesure_le, source, "
        "reliability AS fiabilite, machine FROM quotas ORDER BY tool_account_id, scope, \"window\"")


async def history(db, since: str, limit_value: int,
                     account_rows: Optional[list[int]] = None) -> list[dict]:
    """The measurements received since `depuis` (ISO), from oldest to newest,
    `limite` rows at most (the most recent kept). The journal of real
    measurements, for the header trend: nothing estimated. `comptes`: only
    those accounts (the user's), before the limit; None, all.
    """
    bounded, params = "", [since]
    if account_rows is not None:
        bounded = (f" AND tool_account_id IN ({','.join('?' * len(account_rows))})" if account_rows
                 else " AND 0")
        params += account_rows
    rows = await db.fetchall(
        "SELECT tool_account_id AS compte_id, scope, \"window\" AS fenetre, "
        "utilization AS utilisation, resets_at AS remise_le, measured_at AS mesure_le "
        f"FROM quota_history WHERE measured_at >= ?{bounded} "
        "ORDER BY measured_at DESC LIMIT ?", (*params, limit_value))
    rows.reverse()
    return rows


async def alias(db) -> list[dict]:
    """The local accounts linked by the user to another account."""
    return await db.fetchall(
        "SELECT key AS cle, tool_account_id AS compte_id, machine, set_on AS pose_le, "
        "set_by_user AS pose_par FROM tool_account_aliases ORDER BY set_on")


# A key designates an account AT an owner (the uniqueness of `comptes` is
# (owner_user_id, cle) since v33); an alias too, since v42 (its owner is that
# of the account it targets).
_ALIASES_OF = ("SELECT tool_account_id AS compte_id FROM tool_account_aliases "
               "WHERE key = ? AND owner_user_id = ?")
_ACCOUNT_OF = "SELECT id FROM tool_accounts WHERE key = ? AND owner_user_id = ?"


async def _account_of_key(con, key_value: str, owner: int) -> tuple[Optional[int], bool]:
    """(account id, via alias?) for a key of `proprietaire`, INSIDE a transaction."""
    cur = await con.execute(_ALIASES_OF, (key_value, owner))
    r = await cur.fetchone()
    if r is not None:
        return r[0], True
    cur = await con.execute(_ACCOUNT_OF, (key_value, owner))
    r = await cur.fetchone()
    return (r[0] if r else None), False


async def own_local_account(db, key_value: str, owner: int) -> Optional[int]:
    """The account with local key `cle` of `proprietaire` if it exists on its own
    (not an alias).
    """
    r = await db.fetchone(_ACCOUNT_OF, (key_value, owner))
    return r["id"] if r else None


async def account_of_key(db, key_value: str, owner: int) -> Optional[int]:
    """The account of `proprietaire` where what a machine pushes under `cle` goes
    (alias first).
    """
    r = await db.fetchone(_ALIASES_OF, (key_value, owner))
    if r is not None:
        return r["compte_id"]
    r = await db.fetchone(_ACCOUNT_OF, (key_value, owner))
    return r["id"] if r else None


async def put_account(db, key_value: str, provider: str, label: str, type_: str, machine: str,
                       tools: list[str], plan: Optional[str], error: Optional[str],
                       present_ones: dict, missing: dict, quotas: list[dict], now: str,
                       extra: Optional[dict] = None, state: Optional[str] = None, *,
                       owner: int, keep_error: bool = False) -> int:
    """Upsert of the account with key `cle` (or of the account the user linked it
    to), merging the view of machine `machine` into its declaration, and the
    measured windows (with the machine); a single transaction. Returns the id.
    `extra`: connector contract, stable identifier, provider label; `etat`: the
    owner's choice for this machine (`detecte`, `confirme`). `proprietaire`:
    that of the declaring machine; the account is looked up at theirs (before,
    the machine and key were searched by name alone). `garder_erreur`: the
    machine did not read (deferred read), the error of its last real read stays
    (a 429 is not erased before a success).
    """
    async with db.transaction() as con:
        cid, by_alias = await _account_of_key(con, key_value, owner)
        if cid is None:
            cur = await con.execute(
                "INSERT INTO tool_accounts (provider, label, type, capabilities, created_at, key, "
                "owner_user_id) VALUES (?,?,?,NULL,?,?,?)",
                (provider, label, type_, now, key_value, owner))
            cid = cur.lastrowid
        elif not by_alias:
            # The label and type follow the last machine that reads it.
            await con.execute("UPDATE tool_accounts SET label = ?, type = ? WHERE id = ?",
                              (label, type_, cid))
        cur = await con.execute("SELECT capabilities FROM tool_accounts WHERE id = ?", (cid,))
        decl = decode_json((await cur.fetchone())[0]) or {}
        hosts = decl.get("postes") if isinstance(decl.get("postes"), dict) else {}
        if keep_error and isinstance(hosts.get(machine), dict):
            error = hosts[machine].get("erreur")
        hosts[machine] = {"outils": sorted(set(tools)), "vu_le": now, "erreur": error,
                           "etat": state, "cle": key_value}
        # The primary machine (`dc.machine_principale`).
        cur = await con.execute("SELECT machine FROM quotas WHERE tool_account_id = ? "
                                "ORDER BY measured_at DESC LIMIT 1", (cid,))
        r = await cur.fetchone()
        main_one = main_machine(hosts, decl.get("principale"), r[0] if r else None,
                                        machine, clock.parse(now))
        # The back-off shared after a 429 (`poser_recul`) stays.
        guard = {k: decl.get(k) for k in ("identifiant", "provider_libelle", "recul")}
        decl = {"outil": None, "version": None, "declare_le": now,
                "presentes": present_ones, "absentes": missing,
                "plan": plan if plan is not None else decl.get("plan"), "postes": hosts,
                "principale": main_one,
                **guard,
                **{k: v for k, v in (extra or {}).items() if v is not None or k == "contrat"}}
        await con.execute("UPDATE tool_accounts SET capabilities = ? WHERE id = ?",
                          (json.dumps(decl, ensure_ascii=False), cid))
        for q in quotas:
            sc = normalize_scope(q.get("scope"))
            await con.execute(
                "INSERT INTO quotas (tool_account_id, scope, \"window\", utilization, resets_at, "
                "measured_at, source, reliability, machine) VALUES (?,?,?,?,?,?,?,?,?) "
                "ON CONFLICT(tool_account_id, scope, \"window\") DO UPDATE SET utilization = "
                "excluded.utilization, resets_at = excluded.resets_at, measured_at = "
                "excluded.measured_at, source = excluded.source, "
                "reliability = excluded.reliability, machine = excluded.machine",
                (cid, sc, q["fenetre"], q["utilisation"], q.get("remise_le"), now, q["source"],
                 q["fiabilite"], machine))
            # Each received measurement also leaves its journal row (the
            # measurement time IS the reception: the machine does not say when
            # the provider took it).
            await con.execute(
                "INSERT INTO quota_history (tool_account_id, scope, \"window\", utilization, "
                "resets_at, measured_at) VALUES (?,?,?,?,?,?)",
                (cid, sc, q["fenetre"], q["utilisation"], q.get("remise_le"), now))
        # On a real successful read, purge limits the provider no longer serves
        # once their reset has passed or their last measurement is over 6 h old.
        if quotas and error is None and not keep_error:
            cur = await con.execute(
                'SELECT scope, "window", resets_at, measured_at FROM quotas '
                "WHERE tool_account_id = ?",
                (cid,))
            existing = [
                {"scope": r[0], "fenetre": r[1], "remise_le": r[2], "mesure_le": r[3]}
                for r in await cur.fetchall()
            ]
            for sc, win in quotas_to_purge(existing, quotas, clock.parse(now)):
                await con.execute(
                    'DELETE FROM quotas WHERE tool_account_id = ? AND scope = ? AND "window" = ?',
                    (cid, sc, win))
        # Purge as we go, in the same transaction: the journal only keeps
        # HISTORIQUE_J days (mesure_le is ISO, lexicographic order is
        # chronological order).
        before_value = clock.format_dt(clock.parse(now) - timedelta(days=HISTORY_DAYS))
        await con.execute("DELETE FROM quota_history WHERE measured_at < ?", (before_value,))
    return cid


async def clean_hosts(db, machine: str, pushed_ones: Iterable[str],
                          kept_ones: Iterable[str], owner: int) -> list[int]:
    """Machine `machine` has just pushed ALL its accounts (`poussees`: their
    keys): its view is removed from the accounts it no longer reads
    (disconnected, another account), except those the user excluded for it
    (`gardees`: they must be able to restore them). Only the accounts of
    `proprietaire`, the machine's (a machine of the same name at another user
    does not touch theirs). Returns the ids touched.
    """
    pushed_ones, kept_ones, touches = set(pushed_ones), set(kept_ones), []
    async with db.transaction() as con:
        cur = await con.execute("SELECT id, capabilities FROM tool_accounts WHERE owner_user_id = ?",
                                (owner,))
        for cid, raw in await cur.fetchall():
            decl = decode_json(raw) or {}
            hosts = decl.get("postes") if isinstance(decl.get("postes"), dict) else {}
            p = hosts.get(machine)
            if not isinstance(p, dict) or p.get("cle") in pushed_ones or p.get("cle") in kept_ones:
                continue
            del hosts[machine]
            decl["postes"] = hosts
            await con.execute("UPDATE tool_accounts SET capabilities = ? WHERE id = ?",
                              (json.dumps(decl, ensure_ascii=False), cid))
            touches.append(cid)
    return touches


async def account_backoff(db, account_id: int) -> Optional[dict]:
    """The shared back-off kept for this account after 429s (`{"n", "jusqua"}`,
    see `domain/shared_reading`), or None.
    """
    r = await db.fetchone("SELECT capabilities AS capacites FROM tool_accounts WHERE id = ?",
                          (account_id,))
    decl = decode_json(r["capacites"]) if r else None
    backoff = (decl or {}).get("recul")
    return backoff if isinstance(backoff, dict) else None


async def account_main(db, account_id: int) -> tuple[Optional[str], dict]:
    """(the account's primary machine, its machines)."""
    r = await db.fetchone("SELECT capabilities AS capacites FROM tool_accounts WHERE id = ?",
                          (account_id,))
    decl = (decode_json(r["capacites"]) if r else None) or {}
    hosts = decl.get("postes") if isinstance(decl.get("postes"), dict) else {}
    return decl.get("principale"), hosts


async def put_backoff(db, account_id: int, backoff: Optional[dict]) -> None:
    """Keeps (or erases, None) the account's shared back-off, so that a restart of
    Agora no longer loses it.
    """
    async with db.transaction() as con:
        cur = await con.execute("SELECT capabilities FROM tool_accounts WHERE id = ?", (account_id,))
        r = await cur.fetchone()
        if r is None:
            return
        decl = decode_json(r[0]) or {}
        if backoff is None:
            decl.pop("recul", None)
        else:
            decl["recul"] = backoff
        await con.execute("UPDATE tool_accounts SET capabilities = ? WHERE id = ?",
                          (json.dumps(decl, ensure_ascii=False), account_id))


async def latest_metric(db, account_id: Optional[int]) -> Optional[str]:
    """The most recent quota measurement of an account (all machines), or None."""
    if account_id is None:
        return None
    r = await db.fetchone("SELECT max(measured_at) AS m FROM quotas WHERE tool_account_id = ?",
                          (account_id,))
    return r["m"] if r else None


async def account_usage_5h(db, account_id: Optional[int]) -> Optional[float]:
    """The last `5h` utilization recorded for this account, or None (used notably
    during a `differe` probe to keep the 5 min cadence above 60 %).
    """
    if account_id is None:
        return None
    r = await db.fetchone(
        "SELECT utilization AS utilisation FROM quotas "
        "WHERE tool_account_id = ? AND \"window\" = '5h' ORDER BY utilization DESC LIMIT 1",
        (account_id,))
    return float(r["utilisation"]) if r and isinstance(r.get("utilisation"), (int, float)) else None


async def open_sessions_for_arbitration(db, owner: int) -> list[dict]:
    """Minimal columns of the open sessions of `proprietaire` to count the
    in-flight load per `(provider, scope)` in `services/model_selection.py`
    (without confusing dormant `inactif` ones with active turns).
    """
    return await db.fetchall(
        "SELECT s.in_turn AS en_tour, s.activity_state AS activite_etat, s.started_at, "
        "s.capabilities AS capacites, s.model AS modele, a.agent_type, "
        "(SELECT max(msg.created_at) FROM messages msg "
        " WHERE msg.author_session = s.id AND msg.kind <> 'systeme') AS dernier_message_le "
        "FROM sessions s "
        "JOIN agents a ON a.id = s.agent_id "
        "JOIN machines m ON m.id = a.machine_id "
        "WHERE s.ended_at IS NULL AND m.owner_user_id = ?",
        (owner,),
    )


async def pending_spawns_for_arbitration(db, owner: int, since: str) -> list[dict]:
    """`agora/host.session.spawn` actions just requested (not yet attached to a
    declared session) on the machines of `proprietaire`, to spread at once a
    burst of `agora lancer` sent within the same second.
    """
    return await db.fetchall(
        "SELECT json_extract(x.parameters, '$.outil') AS outil, "
        "json_extract(x.parameters, '$.modele') AS modele "
        "FROM actions x "
        "JOIN installations i ON i.id = x.target_installation "
        "JOIN machines m ON m.id = i.machine_id "
        "WHERE x.type = 'agora/host.session.spawn' "
        "AND m.owner_user_id = ? "
        "AND x.requested_at >= ? "
        "AND (x.state IN ('demandee', 'en_cours') "
        "     OR (x.state = 'faite' AND json_extract(x.result, '$.session_id') IS NULL))",
        (owner, since),
    )


async def attach(db, source_id: int, target_id: int, now: str, by: str,
                    alias: bool = True) -> dict:
    """The LOCAL account `source_id` is the same as `cible_id` (the user said so
    in the Machines view). One transaction: its key (if `alias`) and its
    aliases now point to the target, its machines and windows are merged into
    it (the freshest per window), its references (installations, sessions,
    actions, quota journal) carried over, then the source row disappears.
    Without `alias` (the local account of a machine the provider now
    identifies): nothing keeps its key. The substantive checks (local, same
    provider) are those of the service; raises LookupError if an account
    disappeared meanwhile.
    """
    async with db.transaction() as con:
        lines = {}
        for i in (source_id, target_id):
            cur = await con.execute(
                "SELECT id, provider, key, capabilities, owner_user_id FROM tool_accounts "
                "WHERE id = ?",
                (i,))
            r = await cur.fetchone()
            if r is None:
                raise LookupError(i)
            lines[i] = {"id": r[0], "provider": r[1], "cle": r[2],
                         "capacites": decode_json(r[3]) or {}, "proprietaire": r[4]}
        src, dst = lines[source_id], lines[target_id]
        machine = local_machine(src["cle"]) or "?"
        await con.execute("UPDATE tool_account_aliases SET tool_account_id = ? WHERE tool_account_id = ?",
                          (target_id, source_id))
        if alias:
            # The alias belongs to the owner of the targeted account; the same
            # local key at another user is another row.
            await con.execute(
                "INSERT INTO tool_account_aliases (owner_user_id, key, tool_account_id, machine, "
                "set_on, set_by_user) VALUES (?,?,?,?,?,?) "
                "ON CONFLICT(owner_user_id, key) DO UPDATE SET "
                "tool_account_id = excluded.tool_account_id, set_on = excluded.set_on, "
                "set_by_user = excluded.set_by_user",
                (dst["proprietaire"], src["cle"], target_id, machine[:63], now, by[:100]))
        decl = dict(dst["capacites"])
        decl["postes"] = merge_hosts(decl.get("postes") or {},
                                          src["capacites"].get("postes") or {})
        await con.execute("UPDATE tool_accounts SET capabilities = ? WHERE id = ?",
                          (json.dumps(decl, ensure_ascii=False), target_id))
        names_list = ("compte_id", "scope", "fenetre", "utilisation", "remise_le", "mesure_le",
                "source", "fiabilite", "machine")
        cur = await con.execute(
            'SELECT tool_account_id, scope, "window", utilization, resets_at, measured_at, source, '
            "reliability, machine FROM quotas WHERE tool_account_id IN (?, ?)",
            (source_id, target_id))
        fen = [dict(zip(names_list, r)) for r in await cur.fetchall()]
        merge = merge_quotas([q for q in fen if q["compte_id"] == target_id],
                                  [q for q in fen if q["compte_id"] == source_id])
        await con.execute("DELETE FROM quotas WHERE tool_account_id IN (?, ?)",
                          (source_id, target_id))
        for q in merge:
            await con.execute(
                'INSERT INTO quotas (tool_account_id, scope, "window", utilization, resets_at, '
                "measured_at, source, reliability, machine) VALUES (?,?,?,?,?,?,?,?,?)",
                (target_id, normalize_scope(q.get("scope")), q["fenetre"], q["utilisation"],
                 q["remise_le"], q["mesure_le"], q["source"], q["fiabilite"], q["machine"]))
        for table, col in (("installations", "tool_account_id"), ("sessions", "tool_account_id"),
                           ("actions", "target_tool_account"),
                           # The measurement journal follows the merged account
                           # (same physical account).
                           ("quota_history", "tool_account_id")):
            await con.execute(f"UPDATE {table} SET {col} = ? WHERE {col} = ?",
                              (target_id, source_id))
        await con.execute(
            "INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_at, decided_by) "
            "SELECT ?, kind, state, decided_at, decided_by FROM tool_account_choices "
            "WHERE tool_account_id = ? "
            "ON CONFLICT(tool_account_id, kind) DO NOTHING",
            (target_id, source_id))
        await con.execute("DELETE FROM tool_accounts WHERE id = ?", (source_id,))
    return {"compte_id": target_id, "cle_rattachee": src["cle"], "machine": machine}


async def detach_session(db, account_id: int, machine: str) -> bool:
    """Undoes a link: the local account of `machine` no longer goes to account
    `compte_id`: the alias goes, the machine's view too, and the windows this
    machine had measured (its next send recreates its local account). False if
    nothing was linked.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "SELECT key FROM tool_account_aliases WHERE tool_account_id = ? AND machine = ?",
            (account_id, machine))
        keys = {r[0] for r in await cur.fetchall()}
        if not keys:
            return False
        await con.execute("DELETE FROM tool_account_aliases WHERE tool_account_id = ? AND machine = ?",
                          (account_id, machine))
        cur = await con.execute("SELECT capabilities FROM tool_accounts WHERE id = ?", (account_id,))
        r = await cur.fetchone()
        decl = decode_json(r[0]) if r else None
        if decl is not None:
            hosts = decl.get("postes") if isinstance(decl.get("postes"), dict) else {}
            if isinstance(hosts.get(machine), dict) and hosts[machine].get("cle") in keys:
                del hosts[machine]
            decl["postes"] = hosts
            await con.execute("UPDATE tool_accounts SET capabilities = ? WHERE id = ?",
                              (json.dumps(decl, ensure_ascii=False), account_id))
        await con.execute("DELETE FROM quotas WHERE tool_account_id = ? AND machine = ?",
                          (account_id, machine))
    return True


async def report_exhaustion(db, owner: int, provider: str, window: str,
                              reset_at: Optional[str], source: str, machine: str,
                              now: str, *, scope: str = "") -> Optional[int]:
    """A connector has just observed a 429 / exhausted plan live. Immediately sets
    `utilisation = 100.0` on `(scope, window)` of the owner's account for
    `provider` (without waiting for the next periodic probe). Returns
    `compte_id` or None if no account.
    """
    sc = normalize_scope(scope)
    async with db.transaction() as con:
        cur = await con.execute(
            "SELECT id FROM tool_accounts WHERE owner_user_id = ? AND provider = ? "
            "ORDER BY id LIMIT 1",
            (owner, provider))
        r = await cur.fetchone()
        if r is None:
            return None
        cid = int(r[0])
        await con.execute(
            'INSERT INTO quotas (tool_account_id, scope, "window", utilization, resets_at, '
            "measured_at, source, reliability, machine) "
            "VALUES (?, ?, ?, 100.0, ?, ?, ?, 'observe', ?) "
            'ON CONFLICT(tool_account_id, scope, "window") DO UPDATE SET '
            "utilization = 100.0, "
            "resets_at = COALESCE(excluded.resets_at, quotas.resets_at), "
            "measured_at = excluded.measured_at, source = excluded.source, "
            "reliability = 'observe', machine = excluded.machine",
            (cid, sc, window, reset_at, now, source, machine))
    return cid


async def manual_only_account_ids(db) -> set[int]:
    """Tool account ids explicitly marked manual-only by their owner."""
    if db is None:
        return set()
    rows = await db.fetchall(
        "SELECT tool_account_id FROM tool_account_choices "
        "WHERE kind = 'manual_only' AND state = 'confirmed'")
    return {int(r["tool_account_id"]) for r in rows}


async def manual_only_providers(db, owner: int) -> set[str]:
    """Providers whose tool accounts owned by `owner` are marked manual-only."""
    if db is None:
        return set()
    rows = await db.fetchall(
        "SELECT DISTINCT a.provider FROM tool_accounts a "
        "JOIN tool_account_choices c ON c.tool_account_id = a.id "
        "WHERE a.owner_user_id = ? AND c.kind = 'manual_only' AND c.state = 'confirmed'",
        (owner,))
    return {str(r["provider"]) for r in rows if r.get("provider")}


async def set_account_choice(db, account_id: int, kind: str, state: str, now: str,
                             by: str) -> None:
    """Records an owner choice on a global tool account (traced by timestamp and actor)."""
    async with db.transaction() as con:
        await con.execute(
            "INSERT INTO tool_account_choices (tool_account_id, kind, state, decided_at, decided_by) "
            "VALUES (?,?,?,?,?) ON CONFLICT(tool_account_id, kind) DO UPDATE SET "
            "state = excluded.state, decided_at = excluded.decided_at, "
            "decided_by = excluded.decided_by",
            (account_id, kind, state, now, by[:100]))
