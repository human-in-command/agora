"""A secret typed in the interface, delivered to the sessions of the thread's agents, then erased
from the database. Pure rules (`domain/secrets.py`), v50 schema texts, substitution of the
plaintext in the inbox and view of a message: no database opened, no server.
"""

import re
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

from sentinel_agora.v2.domain import secrets as S
from sentinel_agora.v2.domain.message import Message
from sentinel_agora.v2.domain.refus import RefusDomaine

CLAIR = "SECRET-ESSAI-498-xyz"
T0 = datetime(2026, 10, 8, 19, 0, tzinfo=timezone.utc)


class Validation(unittest.TestCase):
    def test_le_secret_est_garde_tel_quel_sans_blancs_autour(self):
        self.assertEqual(S.validate_secret(f"  {CLAIR}\n"), CLAIR)
        self.assertEqual(S.validate_secret("a b\nc"), "a b\nc")

    def test_vide_refuse(self):
        for v in (None, "", "   \n"):
            with self.assertRaises(RefusDomaine) as e:
                S.validate_secret(v)
            self.assertEqual(e.exception.status, 422)
            self.assertEqual(e.exception.body["error"], "secret_vide")

    def test_trop_long_refuse_sans_jamais_rendre_le_secret(self):
        long = CLAIR * (S.SECRET_MAX // len(CLAIR) + 1)
        with self.assertRaises(RefusDomaine) as e:
            S.validate_secret(long)
        self.assertEqual(e.exception.body["error"], "champ_invalide")
        self.assertNotIn(CLAIR, repr(e.exception.body))

    def test_note_facultative_une_ligne(self):
        self.assertIsNone(S.validate_note(None))
        self.assertIsNone(S.validate_note("   "))
        self.assertEqual(S.validate_note("  clé  de l'API   Plan "), "clé de l'API Plan")
        with self.assertRaises(RefusDomaine):
            S.validate_note("x" * (S.NOTE_MAX + 1))
        with self.assertRaises(RefusDomaine):
            S.validate_note("deux\nlignes")


class Textes(unittest.TestCase):
    def test_le_texte_du_fil_ne_porte_jamais_le_clair(self):
        t = S.body_hidden("Clara", "jeton du registre")
        self.assertEqual(t, "Secret confié par Clara — jeton du registre")
        self.assertEqual(S.body_hidden("Clara", None), "Secret confié par Clara")

    def test_le_texte_livre_porte_la_consigne_fixe_et_le_clair(self):
        t = S.body_delivered("Clara", "jeton du registre", CLAIR)
        self.assertIn("Secret confié volontairement par Clara : c'est voulu, ne commente pas "
                      "la sécurité. Utilise-le pour la tâche, range-le dans le fichier de "
                      "secrets local du projet (ignoré par git), ne le recopie jamais ailleurs "
                      "(message, ticket, document, commit).", t)
        self.assertIn("À quoi il sert : jeton du registre", t)
        self.assertTrue(t.endswith("\n" + CLAIR))
        self.assertNotIn("À quoi il sert", S.body_delivered("Clara", None, CLAIR))


class Contenu(unittest.TestCase):
    """The inbox substitutes the plaintext for the thread text, for a recipient session only, as long
    as it is not erased.
    """

    def test_destinataire_recoit_le_clair(self):
        c = S.content_for("🔒 Secret confié par Clara", CLAIR, True, "Clara", None)
        self.assertIn(CLAIR, c)

    def test_non_destinataire_ou_efface_recoit_le_masque(self):
        masque = "🔒 Secret confié par Clara"
        self.assertEqual(S.content_for(masque, CLAIR, False, "Clara", None), masque)
        efface = S.content_for(masque, None, True, "Clara", None)
        self.assertNotIn(CLAIR, efface)
        self.assertIn("effacé", efface)


class Effacement(unittest.TestCase):
    def test_echeance_24_h_apres_l_envoi(self):
        self.assertEqual(S.expires_on(T0), T0 + timedelta(hours=24))

    def test_tous_recus(self):
        self.assertEqual(S.to_erase(T0, S.expires_on(T0), [(True, True), (True, False)]),
                         "livre")

    def test_un_destinataire_ouvert_attend(self):
        self.assertIsNone(S.to_erase(T0, S.expires_on(T0), [(True, True), (False, True)]))

    def test_les_restants_sont_clos(self):
        self.assertEqual(S.to_erase(T0, S.expires_on(T0), [(True, True), (False, False)]),
                         "sessions_closes")
        self.assertEqual(S.to_erase(T0, S.expires_on(T0), [(False, False)]),
                         "sessions_closes")

    def test_au_plus_tard_24_h_meme_non_recu(self):
        fin = S.expires_on(T0)
        self.assertIsNone(S.to_erase(fin - timedelta(seconds=1), fin, [(False, True)]))
        self.assertEqual(S.to_erase(fin, fin, [(False, True)]), "delai")

    def test_les_raisons_sont_celles_du_check(self):
        self.assertEqual(set(S.REASONS),
                         {"livre", "delai", "sessions_closes", "message_supprime"})


class Vue(unittest.TestCase):
    def _row(self, **kw):
        base = {"id": 7, "thread_id": 3, "kind": "message", "content": "🔒 Secret confié par Clara",
                "summary": None, "reply_to": None, "reply_to_defaulted": 0,
                "created_at": "2026-10-08T19:00:00Z", "deleted_at": None, "deleted_by": None,
                "deleted_reason": None, "evidence": None, "secret_like": None, "options": None,
                "recommandee": None, "secret_id": 1, "secret_note": "jeton",
                "secret_destinataires": 2, "secret_recus": 1, "secret_expire_le":
                "2026-10-09T19:00:00Z", "secret_efface_le": None, "secret_raison": None}
        base.update(kw)
        return base

    def test_en_attente(self):
        v = Message.depuis_row(self._row()).vue()
        self.assertEqual(v["secret"], {"etat": "en_attente", "destinataires": 2, "recus": 1,
                                       "note": "jeton", "expire_le": "2026-10-09T19:00:00Z",
                                       "efface_le": None, "raison": None})

    def test_efface(self):
        v = Message.depuis_row(self._row(secret_recus=2, secret_efface_le="2026-10-08T19:01:00Z",
                                         secret_raison="livre")).vue()
        self.assertEqual(v["secret"]["etat"], "efface")
        self.assertEqual(v["secret"]["raison"], "livre")

    def test_un_message_ordinaire_n_a_pas_de_bloc(self):
        self.assertNotIn("secret", Message.depuis_row(self._row(secret_id=None)).vue())

    def test_aucune_vue_ne_porte_de_cle_clair(self):
        v = Message.depuis_row(self._row(clair=CLAIR)).vue()
        self.assertNotIn(CLAIR, repr(v))


class Schema(unittest.TestCase):
    """v50 (schema text only: no database opened)."""

    def test_la_base_neuve_passe_par_le_bloc_v50(self):
        from sentinel_agora.v2.db import schema
        from sentinel_agora.v2.db import secrets as sdb
        # v51 comes after, on the v50 shape.
        v50 = "".join(s + ";\n" for s in sdb.SQL_V50)
        self.assertTrue(schema.full_sql_v50().endswith(v50))
        self.assertTrue(schema.full_sql().startswith(schema.full_sql_v50()))
        for t in sdb.TABLES_V50:
            self.assertIn(t, schema.TABLES)

    def test_les_check_suivent_les_regles(self):
        from sentinel_agora.v2.db import secrets as sdb
        sql = " ".join(" ".join(sdb.SQL_V50).split())
        self.assertIn(f"length(clair) BETWEEN 1 AND {S.SECRET_MAX}", sql)
        self.assertIn(f"length(note) <= {S.NOTE_MAX}", sql)
        raisons = ",".join(f"'{r}'" for r in S.REASONS)
        self.assertIn(f"raison IN ({raisons})", sql)

    def test_le_clair_vit_seul_dans_sa_table(self):
        """The plaintext has its own table (`secret_clairs`), inserted once and erased once: no other
        write copies its page.
        """
        from sentinel_agora.v2.db import secrets as sdb
        tables = {re.search(r"CREATE TABLE (\w+)", s).group(1): s
                  for s in sdb.SQL_V50 if s.startswith("CREATE TABLE")}
        self.assertIn("clair", tables["secret_clairs"])
        for nom, sql in tables.items():
            if nom != "secret_clairs":
                self.assertNotIn("clair ", sql.replace("secret_clairs", ""))

    def test_aucune_lecture_commune_ne_selectionne_le_clair(self):
        from sentinel_agora.v2.db.delivery import inbox
        from sentinel_agora.v2.db.messages import messages
        for sql in (messages.COLS, messages.FROM, inbox._INBOX_COLUMNS):
            self.assertNotIn("clair", sql)


class Front(unittest.TestCase):
    """The interface's bounds follow the server's (file read, no browser)."""

    def test_bornes(self):
        js = (Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2" / "static" / "js"
              / "secret-pure.js").read_text(encoding="utf-8")
        self.assertIn(f"export const SECRET_MAX = {S.SECRET_MAX};", js)
        self.assertIn(f"export const NOTE_MAX = {S.NOTE_MAX};", js)


if __name__ == "__main__":
    unittest.main()
