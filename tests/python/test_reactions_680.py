"""Emoji reactions on a message: the pure rules (`domain/reactions.py`): the set, the excerpt of
the targeted message (80 characters, cut at a word, without Markdown), the notification text,
the aggregation of badges (who, mine, count) and who is notified. Neither database nor server.
"""

import re
import sys
import unittest
from pathlib import Path
from urllib.parse import quote, unquote

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import reactions as rx  # noqa: E402
from sentinel_agora.v2.presentation.breadcrumbs import ARIANE_LINE_MAX  # noqa: E402


class Jeu(unittest.TestCase):
    def test_douze_emojis_dans_l_ordre_de_la_palette(self):
        self.assertEqual(rx.EMOJIS, ("👍", "❤️", "🎉", "👏", "🙏", "✅",
                                     "👀", "🤔", "🚀", "⚠️", "😕", "👎"))
        self.assertEqual(len(set(rx.EMOJIS)), 12)
        self.assertEqual(rx.LABELS["😕"], "Pas convaincu")
        self.assertEqual(rx.LABELS["❤️"], "J’adore")

    def test_selecteur_de_variante_conserve_et_accepte(self):
        self.assertTrue(rx.valid_emoji("❤\ufe0f"))
        self.assertTrue(rx.valid_emoji("⚠\ufe0f"))
        self.assertFalse(rx.valid_emoji("❤"))   # without the selector: another string
        # The URL path (encoding) gives the same string.
        for e in ("❤\ufe0f", "⚠\ufe0f"):
            self.assertEqual(unquote(quote(e, safe="")), e)

    def test_aligne_sur_le_front(self):
        """The server's set and that of reactions-pur.js: same order, same labels."""
        src = (Path(__file__).resolve().parents[2] / "sentinel_agora/v2/static/js/reactions-pure.js"
               ).read_text(encoding="utf-8")
        bloc = src.split("export const SET = [", 1)[1].split("];", 1)[0]
        front = re.findall(r"\['([^']+)', '([^']+)'\]", bloc)
        self.assertEqual(tuple(front), rx.PLAY)

    def test_valide(self):
        self.assertTrue(rx.valid_emoji("👍"))
        self.assertTrue(rx.valid_emoji("😂"))
        self.assertTrue(rx.valid_emoji("🤣"))
        self.assertTrue(rx.valid_emoji("🔥"))
        self.assertTrue(rx.valid_emoji("🤯"))
        self.assertTrue(rx.valid_emoji("🤡"))
        self.assertTrue(rx.valid_emoji("🤦‍♂️"))
        self.assertFalse(rx.valid_emoji("😂😂"))
        self.assertFalse(rx.valid_emoji("texte"))
        self.assertFalse(rx.valid_emoji(""))
        self.assertFalse(rx.valid_emoji(None))


class Extrait(unittest.TestCase):
    def test_court_tel_quel(self):
        self.assertEqual(rx.excerpt("Vu, merci."), "Vu, merci.")

    def test_markdown_retire(self):
        texte = ("## Titre\n\nPour les **réactions** : voir `agora ecrire` et "
                 "[le ticket](https://x/1).\n\n- un\n- deux\n> cité")
        self.assertEqual(rx.readable_text(texte),
                         "Titre Pour les réactions : voir agora ecrire et le ticket. · "
                         "un · deux cité")

    def test_bloc_de_code_garde_son_texte_sans_les_barrieres(self):
        self.assertEqual(rx.readable_text("Avant\n```bash\nls -l\n```\nApres"),
                         "Avant ls -l Apres")

    def test_italique_et_image(self):
        self.assertEqual(rx.readable_text("un *petit* mot ![capture](a.png) _ici_"),
                         "un petit mot capture ici")

    def test_coupe_au_mot_80_au_plus(self):
        texte = ("Pour les réactions : je propose de les **attacher au message visé**, sans "
                 "nouveau message dans le fil. L'agent auteur reçoit une ligne courte.")
        e = rx.excerpt(texte)
        self.assertLessEqual(len(e), 80)
        self.assertTrue(e.endswith("…"))
        self.assertEqual(e, "Pour les réactions : je propose de les attacher au message visé, sans "
                            "nouveau…")
        # the word before the ellipsis is whole
        self.assertIn(e[:-1].split()[-1], texte.split())

    def test_mot_unique_trop_long_coupe_net(self):
        e = rx.excerpt("x" * 200)
        self.assertEqual(len(e), 80)
        self.assertTrue(e.endswith("…"))

    def test_ponctuation_finale_retiree_avant_l_ellipse(self):
        texte = "a" * 70 + ", " + "bbbbbbbbbbbbbbb"
        self.assertEqual(rx.excerpt(texte), "a" * 70 + "…")

    def test_vide(self):
        self.assertEqual(rx.excerpt(""), "")
        self.assertEqual(rx.excerpt(None), "")


class Notification(unittest.TestCase):
    def test_texte(self):
        self.assertEqual(
            rx.notification_line("clara@agora", "👍", 14301, "Pour les réactions : je propose…"),
            "clara@agora a réagi 👍 à ton message 14301 « Pour les réactions : je propose… »\n"
            "Pas de réponse attendue — finis ton tour par « Terminé. ».")

    def test_sans_extrait(self):
        self.assertEqual(rx.notification_line("clara@agora", "🙏", 7, ""),
                         "clara@agora a réagi 🙏 à ton message 7\nPas de réponse attendue — finis ton tour par « Terminé. ».")

    def test_tient_dans_une_ligne_d_ariane(self):
        ligne = rx.notification_line("x" * 120 + "@agora", "👍", 99999999, "y" * 80)
        self.assertLessEqual(len(ligne), ARIANE_LINE_MAX)
        self.assertTrue(ligne.endswith("Pas de réponse attendue — finis ton tour par « Terminé. »."))

    def test_qui_est_prevenu(self):
        self.assertTrue(rx.to_notify(True, "claude", 4))
        self.assertFalse(rx.to_notify(False, "claude", 4))     # removal, or already set
        self.assertFalse(rx.to_notify(True, "humain", 4))      # message of a human
        self.assertFalse(rx.to_notify(True, None, None))       # system line


def _l(mid, emoji, uid, nom, quand="2026-10-14T08:00:00Z"):
    return {"message_id": mid, "emoji": emoji, "user_id": uid, "nom": nom, "created_at": quand}


class Pastilles(unittest.TestCase):
    def test_agregation_qui_mien_nombre(self):
        lignes = [_l(1, "😕", 1, "Clara", "t3"), _l(1, "👍", 2, "Camille", "t2"),
                  _l(1, "👍", 1, "Clara", "t1"), _l(1, "👏", 2, "Camille", "t4"), _l(1, "❤️", 2, "Camille", "t6"),
                  _l(2, "🙏", 2, "Camille", "t5")]
        out = rx.badges(lignes, 1)
        self.assertEqual(list(out), [1, 2])
        self.assertEqual([p["emoji"] for p in out[1]], ["👍", "❤️", "👏", "😕"])   # palette order
        pouce = out[1][0]
        self.assertEqual(pouce, {"emoji": "👍", "libelle": "D’accord", "count": 2, "mine": True,
                                 "who": [{"nom": "Clara", "moi": True},
                                         {"nom": "Camille", "moi": False}]})  # order of setting
        self.assertFalse(out[1][2]["mine"])
        self.assertEqual(out[2], [{"emoji": "🙏", "libelle": "Merci", "count": 1, "mine": False,
                                   "who": [{"nom": "Camille", "moi": False}]}])

    def test_sans_lecteur_rien_n_est_mien(self):
        out = rx.badges([_l(1, "👍", 1, "Clara")], None)
        self.assertFalse(out[1][0]["mine"])

    def test_emoji_hors_jeu_garde_apres_la_palette(self):
        out = rx.badges([_l(1, "😂", 1, "Clara", "t0"), _l(1, "🤡", 1, "Clara", "t1"), _l(1, "👎", 1, "Clara", "t2")], 1)
        self.assertEqual([p["emoji"] for p in out[1]], ["👎", "😂", "🤡"])
        self.assertEqual(out[1][1]["libelle"], "Mort de rire")
        self.assertEqual(out[1][2]["libelle"], "🤡")

    def test_vide(self):
        self.assertEqual(rx.badges([], 1), {})


class SchemaV73(unittest.TestCase):
    """The schema text only, no database opened (the migration is tried by hand on a copy of the
    database).
    """

    def test_la_base_neuve_finit_par_la_v73(self):
        from sentinel_agora.v2.db import delivery, reactions, schema
        v73 = "".join(s + ";\n" for s in (*delivery.SQL_V73, *reactions.SQL_V73))
        self.assertIn(v73, schema.full_sql())  # v74 follows (reactions rebuilt)
        self.assertEqual(schema.VERSION, 100)  # v76; v77; v78; v79; v80; v81 (for whom); v85 (creator_absent, "without me"); v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)
        self.assertTrue(callable(schema._migrate_72_73))

    def test_le_genre_reaction_au_check(self):
        from sentinel_agora.v2.db.delivery import schema as delivery
        table = " ".join(delivery.SQL_V73[0].split())
        kinds = ",".join(f"'{k}'" for k in delivery.KINDS_V73)
        self.assertIn(f"CHECK (kind IN ({kinds}))", table)
        self.assertIn(rx.KIND_BREADCRUMB, delivery.KINDS_V73)
        # all entries carried over, no condition
        self.assertNotIn("WHERE", delivery.SQL_V73[1])

    def test_une_reaction_par_message_utilisateur_emoji(self):
        from sentinel_agora.v2.db import reactions
        self.assertIn("UNIQUE (message_id, user_id, emoji)", reactions.SQL_V73[0])
        self.assertTrue(all(len(e) <= reactions.EMOJI_MAX for e in rx.EMOJIS))


if __name__ == "__main__":
    unittest.main()
