"""Team thread participant rules:
1. Agent removal in a team thread is allowed for the agent's owner OR the thread creator,
   and refused (403 `agent_d_autrui`) for any other team member.
2. Adding one's own open session to a team thread succeeds even when that session already
   holds an availability in another team (no 409 `deja_liaison`).
"""

import asyncio
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import clock  # noqa: E402
from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.db import Database, availability as ddb, threads as tdb  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.services import thread_views  # noqa: E402
from sentinel_agora.v2.services.thread_actions import composition  # noqa: E402


async def _seed_db(path: Path):
    db = Database(str(path))
    await db.connect()
    now = clock.now()
    async with db.transaction() as con:
        u1 = (await con.execute(
            "INSERT INTO users (login, display_name, email, created_at) "
            "VALUES ('owner_u', 'Owner', 'owner@example.test', ?)",
            (now,))).lastrowid
        u2 = (await con.execute(
            "INSERT INTO users (login, display_name, email, created_at) "
            "VALUES ('creator_u', 'Creator', 'creator@example.test', ?)",
            (now,))).lastrowid
        u3 = (await con.execute(
            "INSERT INTO users (login, display_name, email, created_at) "
            "VALUES ('member_u', 'Member', 'member@example.test', ?)",
            (now,))).lastrowid

        org_id = (await con.execute(
            "INSERT INTO organizations (name, created_at) VALUES ('Acme', ?)",
            (now,))).lastrowid
        for uid in (u1, u2, u3):
            await con.execute(
                "INSERT INTO memberships (organization_id, user_id, role, created_at) "
                "VALUES (?, ?, 'member', ?)", (org_id, uid, now))

        team_a = (await con.execute(
            "INSERT INTO teams (organization_id, name, created_at) "
            "VALUES (?, 'Alpha', ?)", (org_id, now))).lastrowid
        team_b = (await con.execute(
            "INSERT INTO teams (organization_id, name, created_at) "
            "VALUES (?, 'Beta', ?)", (org_id, now))).lastrowid
        for uid in (u1, u2, u3):
            await con.execute(
                "INSERT INTO team_members (team_id, user_id, created_at) VALUES (?, ?, ?)",
                (team_a, uid, now))
        await con.execute(
            "INSERT INTO team_members (team_id, user_id, created_at) VALUES (?, ?, ?)",
            (team_b, u1, now))

        # Human machines and agents for each user.
        humans = {}
        for uid, login in ((u1, "owner_u"), (u2, "creator_u"), (u3, "member_u")):
            mid = (await con.execute(
                "INSERT INTO machines (name, kind, owner_user_id, created_at) VALUES (?, 'application', ?, ?)",
                (f"agora-{login}", uid, now))).lastrowid
            aid = (await con.execute(
                "INSERT INTO agents (machine_id, agent_type, name, repo, user_id, created_at, last_seen_at) "
                "VALUES (?, 'humain', ?, 'aucun', ?, ?, ?)",
                (mid, login, uid, now, now))).lastrowid
            humans[uid] = aid

        # Owner's agent and open session `piven`.
        m1 = (await con.execute(
            "INSERT INTO machines (name, kind, owner_user_id, created_at) VALUES ('host-one', 'machine', ?, ?)",
            (u1, now))).lastrowid
        ag1 = (await con.execute(
            "INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at) "
            "VALUES (?, 'claude-code', 'ios-liaison', 'ios-app', ?, ?)",
            (m1, now, now))).lastrowid
        sess1 = (await con.execute(
            "INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at) "
            "VALUES (?, 'piven', 'iOS Liaison', 'acp', 'poussee', ?, ?)",
            (ag1, now, now))).lastrowid

        # Session `piven` already holds an availability in Team Beta.
        await ddb.create(con, ag1, team_b, "listen", None, u1, now, sess1)

        # Creator opens a team thread in Team Alpha.
        tid = (await con.execute(
            "INSERT INTO threads (type, subject, created_by, created_at, state, last_activity_at, "
            "scope, team_id, team_visibility) VALUES ('ferme', 'Team Alpha sync', ?, ?, 'ouvert', ?, "
            "'team', ?, 'team')",
            (humans[u2], now, now, team_a))).lastrowid
        for uid, role in ((u2, "createur"), (u1, "membre"), (u3, "membre")):
            await con.execute(
                "INSERT INTO thread_participants (thread_id, agent_id, role, joined_at, reads_from) "
                "VALUES (?, ?, ?, ?, 0)", (tid, humans[uid], role, now))

    return db, {
        "u1": u1, "u2": u2, "u3": u3,
        "humans": humans, "team_a": team_a, "team_b": team_b,
        "ag1": ag1, "sess1": sess1, "tid": tid,
    }


class TeamParticipantRulesTest(unittest.TestCase):

    def test_add_own_session_with_other_team_availability_and_creator_or_owner_removal(self):
        async def run():
            with tempfile.TemporaryDirectory() as tmp:
                db, ctx = await _seed_db(Path(tmp) / "agora.db")
                try:
                    t = await tdb.get(db, ctx["tid"])
                    # `actor.from_interface` builds human actors with `user_id=None`;
                    # owner identity is resolved via `participants.resolution_scope`.
                    actor_owner = Actor(
                        kind="humain", handle="owner_u",
                        agent_id=ctx["humans"][ctx["u1"]], session_id=None, user_id=None,
                    )
                    actor_creator = Actor(
                        kind="humain", handle="creator_u",
                        agent_id=ctx["humans"][ctx["u2"]], session_id=None, user_id=None,
                    )
                    actor_member = Actor(
                        kind="humain", handle="member_u",
                        agent_id=ctx["humans"][ctx["u3"]], session_id=None, user_id=None,
                    )

                    # Privacy sealing: another team member cannot add owner's private agent.
                    with self.assertRaises(RefusDomaine) as cm_priv:
                        await composition.invite(
                            db, None, actor_creator, t, None,
                            "ios-liaison@host-one#piven", True,
                        )
                    self.assertEqual((cm_priv.exception.status, cm_priv.exception.body["error"]),
                                     (404, "agent_inconnu"))

                    # Owner adds own session `piven` directly to Team Alpha thread even
                    # though `piven` already holds an availability in Team Beta.
                    target, _, _, _, _ = await composition.invite(
                        db, None, actor_owner, t, None,
                        "ios-liaison@host-one#piven", True,
                    )
                    self.assertEqual(target.session_id, ctx["sess1"])

                    # Thread view exposes `created_by_me` and `is_mine` accurately.
                    view_creator = await thread_views.thread_view(db, t, None, user_id=ctx["u2"])
                    view_member = await thread_views.thread_view(db, t, None, user_id=ctx["u3"])
                    view_owner = await thread_views.thread_view(db, t, None, user_id=ctx["u1"])
                    self.assertTrue(view_creator["created_by_me"])
                    self.assertFalse(view_member["created_by_me"])
                    self.assertFalse(view_owner["created_by_me"])

                    agent_card_owner = next(
                        p for p in view_owner["participants"] if p["session_id"] == ctx["sess1"])
                    agent_card_creator = next(
                        p for p in view_creator["participants"] if p["session_id"] == ctx["sess1"])
                    self.assertTrue(agent_card_owner["is_mine"])
                    self.assertFalse(agent_card_creator["is_mine"])

                    # Fix 1: Third-party member (neither owner nor creator) is refused 403.
                    with self.assertRaises(RefusDomaine) as cm:
                        await composition.remove_record(
                            db, actor_member, t, None, "ios-liaison#piven",
                        )
                    self.assertEqual((cm.exception.status, cm.exception.body["error"]),
                                     (403, "agent_d_autrui"))

                    # Fix 1: Thread creator CAN remove another user's agent.
                    removed, _, mid = await composition.remove_record(
                        db, actor_creator, t, None, "ios-liaison#piven",
                    )
                    self.assertIn("piven", removed)
                    self.assertIsNotNone(mid)

                    # Re-add and verify the agent's owner CAN also remove it.
                    await composition.invite(
                        db, None, actor_owner, t, None,
                        "ios-liaison@host-one#piven", True,
                    )
                    removed2, _, mid2 = await composition.remove_record(
                        db, actor_owner, t, None, "ios-liaison@host-one#piven",
                    )
                    self.assertIn("piven", removed2)
                    self.assertIsNotNone(mid2)
                finally:
                    await db.close()

        asyncio.run(run())


if __name__ == "__main__":
    unittest.main()
