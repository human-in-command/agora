"""Agents set a reaction (`agora reagir`). Pure rules (`domain/reactions.py`): the label read on
the command line (without accents or case, hyphens for spaces, or the pasted emoji), the name
of a session in "who reacted", "mine" for a session, the refusal on one's own message; the
text of the v74 schema (a session can carry a reaction), the agents' route, the grammar and
the sheet. Neither database nor server.
"""

import json
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import reactions as rx  # noqa: E402

ICI = Path(__file__).resolve().parents[2]
GRAMMAIRE = ICI / "connector" / "grammaire.json"


class LibelleEnLigneDeCommande(unittest.TestCase):
    def test_les_libelles_du_jeu(self):
        for texte, emoji in (("validé", "✅"), ("valide", "✅"), ("Validé", "✅"), ("VALIDE", "✅"),
                             ("je-regarde", "👀"), ("je regarde", "👀"), ("Je regarde", "👀"),
                             ("d-accord", "👍"), ("D’accord", "👍"), ("d'accord", "👍"),
                             ("pas-d-accord", "👎"), ("Pas d’accord", "👎"),
                             ("a-reflechir", "🤔"), ("À réfléchir", "🤔"), ("vas-y", "🚀"),
                             ("j-adore", "❤️"), ("bien-joue", "🎉"), ("bravo", "👏"),
                             ("merci", "🙏"), ("attention", "⚠️"), ("pas-convaincu", "😕")):
            self.assertEqual(rx.resolve_target(texte), emoji, texte)

    def test_l_emoji_colle(self):
        for e in rx.EMOJIS:
            self.assertEqual(rx.resolve_target(e), e)
            self.assertEqual(rx.resolve_target(f" {e} "), e)
        # without the variant selector (what a terminal often types)
        self.assertEqual(rx.resolve_target("❤"), "❤️")
        self.assertEqual(rx.resolve_target("⚠"), "⚠️")

    def test_inconnu(self):
        for texte in ("", "  ", None, "ok", "vu", "d-accordd", "--", "😂😂"):
            self.assertIsNone(rx.resolve_target(texte), texte)
        self.assertEqual(rx.resolve_target("😂"), "😂")
        self.assertEqual(rx.resolve_target("mort-de-rire"), "😂")
        self.assertEqual(rx.resolve_target("🔥"), "🔥")

    def test_une_cle_par_emoji(self):
        self.assertEqual(len(rx.CLES), len(rx.PLAY))
        self.assertEqual(set(rx.CLES.values()), set(rx.EMOJIS))
        self.assertEqual(rx.CLES["je-regarde"], "👀")
        self.assertEqual(list(rx.CLES)[:3], ["d-accord", "j-adore", "bien-joue"])  # order of the set


def _l(mid, emoji, uid, nom, quand="t1", **autres):
    return {"message_id": mid, "emoji": emoji, "user_id": uid, "nom": nom, "created_at": quand,
            **autres}


def _s(mid, emoji, sid, role=None, code="ab1cd", repo="nexus", agent="nexus-claude",
       quand="t1"):
    return {"message_id": mid, "emoji": emoji, "user_id": None, "session_id": sid,
            "session_role": role, "session_code": code, "repo": repo, "agent_name": agent,
            "nom": None, "created_at": quand}


class NomDeSession(unittest.TestCase):
    def test_role_sinon_depot_et_code(self):
        self.assertEqual(rx.reactor_name(_s(1, "👍", 9, role="Nexus")), "Nexus")
        self.assertEqual(rx.reactor_name(_s(1, "👍", 9)), "nexus · ab1cd")
        self.assertEqual(rx.reactor_name(_s(1, "👍", 9, repo="aucun")), "ab1cd")
        self.assertEqual(rx.reactor_name(_s(1, "👍", 9, repo=None)), "ab1cd")
        self.assertEqual(rx.reactor_name(_s(1, "👍", 9, code=None)), "nexus-claude")

    def test_humain_par_son_nom(self):
        self.assertEqual(rx.reactor_name(_l(1, "👍", 1, "Clara")), "Clara")

    def test_pastilles_melees(self):
        lignes = [_l(1, "👍", 1, "Clara", "t1"), _s(1, "👍", 9, role="Nexus", quand="t2"),
                  _s(1, "👀", 10, quand="t3")]
        # the interface (reader 1, without session): the session is never "me"
        out = rx.badges(lignes, 1)
        self.assertEqual(out[1][0]["who"], [{"nom": "Clara", "moi": True},
                                            {"nom": "Nexus", "moi": False}])
        self.assertEqual(out[1][0]["count"], 2)
        self.assertEqual(out[1][1], {"emoji": "👀", "libelle": "Je regarde", "count": 1,
                                     "mine": False,
                                     "who": [{"nom": "nexus · ab1cd", "moi": False}]})

    def test_mien_pour_une_session(self):
        lignes = [_l(1, "👍", 1, "Clara", "t1"), _s(1, "👍", 9, role="Nexus", quand="t2")]
        out = rx.badges(lignes, None, session=9)
        self.assertTrue(out[1][0]["mine"])
        self.assertEqual(out[1][0]["who"], [{"nom": "Clara", "moi": False},
                                            {"nom": "Nexus", "moi": True}])
        self.assertFalse(rx.badges(lignes, None, session=10)[1][0]["mine"])

    def test_ligne_humaine_sans_session_jamais_mienne_pour_une_session(self):
        # a human row (session_id absent) does not become "mine" for a session
        out = rx.badges([_l(1, "👍", 1, "Clara")], None, session=None)
        self.assertFalse(out[1][0]["mine"])


class SonPropreMessage(unittest.TestCase):
    def test_meme_session(self):
        self.assertTrue(rx.own_message(4, 9, 4, 9))

    def test_autre_session_du_meme_agent_permise(self):
        self.assertFalse(rx.own_message(4, 8, 4, 9))

    def test_message_de_l_agent_entier(self):
        # a row from before sessions: the whole agent is the author
        self.assertTrue(rx.own_message(4, None, 4, 9))
        self.assertFalse(rx.own_message(5, None, 4, 9))

    def test_autre_agent(self):
        self.assertFalse(rx.own_message(5, 7, 4, 9))


class Notification(unittest.TestCase):
    def test_agent_sur_agent_et_sur_humain(self):
        self.assertTrue(rx.to_notify(True, "claude-code", 5))
        self.assertFalse(rx.to_notify(True, "humain", 1))

    def test_meme_texte_que_pour_un_humain(self):
        self.assertEqual(
            rx.notification_line("nexus-claude@sentinel « Nexus »", "✅", 14366, "Le lot est prêt"),
            "nexus-claude@sentinel « Nexus » a réagi ✅ à ton message 14366 « Le lot est prêt »\n"
            "Pas de réponse attendue — finis ton tour par « Terminé. ».")


class SchemaV74(unittest.TestCase):
    """The schema text only (the migration is tried by hand on a copy of the database)."""

    def test_version_et_base_neuve(self):
        from sentinel_agora.v2.db import reactions, schema
        v74 = "".join(s + ";\n" for s in reactions.SQL_V74)
        self.assertIn(v74, schema.full_sql())   # v75 is added after
        self.assertGreaterEqual(schema.VERSION, 74)
        self.assertTrue(callable(schema._migrate_73_74))

    def test_table_humain_ou_session(self):
        from sentinel_agora.v2.db import reactions
        table = " ".join(reactions.SQL_V74[0].split())
        self.assertIn("user_id INTEGER REFERENCES users(id)", table)
        self.assertNotIn("user_id INTEGER NOT NULL", table)
        self.assertIn("session_id INTEGER REFERENCES sessions(id)", table)
        self.assertIn("CHECK ((user_id IS NULL) <> (session_id IS NULL))", table)
        self.assertIn("UNIQUE (message_id, user_id, emoji)", table)
        self.assertIn("UNIQUE (message_id, session_id, emoji)", table)

    def test_toutes_les_reactions_reprises(self):
        from sentinel_agora.v2.db import reactions
        copie = reactions.SQL_V74[1]
        self.assertTrue(copie.startswith("INSERT INTO reactions_neuve"))
        self.assertNotIn("WHERE", copie)
        for col in reactions.COLS_V73:
            self.assertIn(col, copie)
        self.assertIn("CREATE INDEX ix_reactions_fil ON reactions(thread_id, message_id)",
                      reactions.SQL_V74)


class Route(unittest.TestCase):
    def test_pose_et_retrait_par_une_session(self):
        from sentinel_agora.v2.routes import messages
        vues = {(r.path, m) for r in messages.router.routes for m in getattr(r, "methods", ())}
        chemin = "/api/v3/threads/{thread_id}/messages/{message_id}/reactions/{reaction}"
        self.assertIn((chemin, "PUT"), vues)
        self.assertIn((chemin, "DELETE"), vues)


class Grammaire(unittest.TestCase):
    def setUp(self):
        d = json.loads(GRAMMAIRE.read_text(encoding="utf-8"))
        self.c = next(c for c in d["commandes"] if c["nom"] == "reagir")

    def test_commande(self):
        c = self.c
        self.assertTrue(c["ecrit"])
        self.assertFalse(c["cachee"])
        self.assertEqual([(a["nom"], a["type"]) for a in c["args"]],
                         [("fil", "entier"), ("m", "entier"), ("reaction", "texte")])
        self.assertEqual([(o["nom"], o["drapeaux"], o["type"]) for o in c["opts"]],
                         [("retirer", ["--retirer"], "drapeau")])

    def test_l_aide_dit_tous_les_libelles(self):
        aide = self.c["args"][2]["aide"]
        for cle in rx.CLES:
            self.assertIn(cle, aide)


class Fiche(unittest.TestCase):
    def test_regle_de_l_accuse(self):
        from sentinel_agora.v2.domain import conduct
        regle = next(r for r in conduct.rules_welcome_sheet() if "acknowledge" in r)
        self.assertIn("agora react", regle)


if __name__ == "__main__":
    unittest.main()
