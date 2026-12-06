"""The human's « J'ai fini » on a review deck is delivered to its author and to the authors of
its blocks, through an Ariane signal giving the tally of decisions; the thread line says
« a fini avec » (and stays silent); an agent's archiving keeps « a archive ». Pure rules,
neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_fini_681.py
"""

import asyncio
import json
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import document_archive as A  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import decks as dt  # noqa: E402

TITRE = "Réagir à un message par un émoji (TK-679)"
CHOIX_168 = [{"cle": "retenue", "libelle": "Retenue", "reprise": False},
             {"cle": "a_reprendre", "libelle": "À reprendre", "reprise": True},
             {"cle": "ecartee", "libelle": "Écartée", "reprise": False}]


def bloc(i, statut, type_="piece", contenu=None, auteur=2, session=385):
    return {"id": i, "type": type_, "statut": statut, "contenu": contenu,
            "created_by": auteur, "created_session": session}


# A review deck as it stood in the database on 14/10 (living blocks).
BLOCS_168 = [bloc(350, None, "section", "# A"), bloc(351, None, "section", "# B"),
             bloc(352, "retenue"), bloc(360, "a_voir"), bloc(353, None, "section", "# C"),
             bloc(354, "a_voir"), bloc(355, None, "section", "# D"), bloc(356, "a_voir"),
             bloc(357, None, "section", "# E"), bloc(358, "a_voir"),
             bloc(359, "a_voir", "texte", "Une phrase."), bloc(361, None, "section", "# F"),
             bloc(362, "a_voir", "texte", "Une autre.")]


class LigneDuFil(unittest.TestCase):

    def test_fini_de_l_humain(self):
        d = A.payload(by="humain", who="Clara", title_text=TITRE, document_id=168,
                      operation=A.ARCHIVE, decks=True, fini=True)
        self.assertIs(d.get("fini"), True)
        self.assertEqual(ev.texte("document", d), f'Clara finished with "{TITRE}"')

    def test_reste_muette(self):
        d = A.payload(by="humain", who="Clara", title_text=TITRE, document_id=168,
                      operation=A.ARCHIVE, decks=True, fini=True)
        self.assertTrue(ev.sans_livraison("document", d))

    def test_archivage_sans_fini_inchange(self):
        d = A.payload(by="agent", who="nexus@sentinel", title_text="Plan", document_id=3,
                      operation=A.ARCHIVE, decks=True)
        self.assertNotIn("fini", d)
        self.assertEqual(ev.texte("document", d), 'nexus@sentinel archived "Plan"')

    def test_restaurer_ignore_fini(self):
        d = A.payload(by="humain", who="Clara", title_text="Plan", document_id=3,
                      operation=A.RESTORE, decks=True, fini=True)
        self.assertNotIn("fini", d)
        self.assertEqual(ev.texte("document", d), 'Clara restored "Plan"')


class Decompte(unittest.TestCase):

    def test_cas_168(self):
        self.assertEqual(dt.decision_tally(BLOCS_168, CHOIX_168), "1 retenue, 6 to review")

    def test_choix_par_defaut_dans_l_ordre(self):
        bs = [bloc(1, "ecarte"), bloc(2, "retenu"), bloc(3, "retenu"), bloc(4, "a_refaire")]
        self.assertEqual(dt.decision_tally(bs, dt.CHOICE_DEFAULT),
                         "2 kept, 1 redo, 1 discarded")

    def test_entetes_et_sections_ne_comptent_pas(self):
        bs = [bloc(1, None, "section", "# S"), bloc(2, "a_voir", "texte", "# Titre\ncourt"),
              bloc(3, "a_voir")]
        self.assertEqual(dt.decision_tally(bs, dt.CHOICE_DEFAULT), "1 to review")

    def test_libelle_libre_garde_sa_casse(self):
        choix = [{"cle": "a", "libelle": "A", "reprise": False},
                 {"cle": "je_ne_sais_pas", "libelle": "Je ne sais pas", "reprise": False}]
        bs = [bloc(1, "a"), bloc(2, "je_ne_sais_pas")]
        self.assertEqual(dt.decision_tally(bs, choix), "1 A, 1 je ne sais pas")

    def test_aucun_bloc(self):
        self.assertEqual(dt.decision_tally([], dt.CHOICE_DEFAULT), "no blocks")


class SigneAriane(unittest.TestCase):

    def test_cas_168(self):
        ligne = dt.line_fini("Clara", 168, TITRE, 253, "UXUI Agora", "1 retenue, 6 to review")
        self.assertLessEqual(len(ligne), 200)
        self.assertTrue(ligne.startswith(
            f'Clara finished with "{TITRE}": 1 retenue, 6 to review, thread #253 « UXUI Agora »'), ligne)
        self.assertIn("agora assemblage lire 253 168", ligne)

    def test_a_lire_sans_decompte(self):
        ligne = dt.line_fini("Clara", 9, "Notes", 88, "Sujet", None)
        self.assertTrue(ligne.startswith('Clara finished reading "Notes", thread #88 « Sujet »'), ligne)

    def test_long_titre_et_long_decompte_tiennent_en_200(self):
        dec = ", ".join(f"12 choix numero {i} assez long" for i in range(7))
        ligne = dt.line_fini("Clara", 99999, "T" * 200, 12345, "S" * 300, dec)
        self.assertLessEqual(len(ligne), 200)
        self.assertIn('Clara finished with "T', ligne)


class QuiPrevenir(unittest.TestCase):

    def test_auteur_du_document_puis_auteurs_des_blocs_une_fois_chacun(self):
        doc = {"owner_agent": 2, "created_session": 385}
        bs = [bloc(1, "a_voir", auteur=2, session=390), bloc(2, "retenu", auteur=7, session=500),
              bloc(3, "retenu", auteur=7, session=501), bloc(4, None, "section", "# S", auteur=9,
                                                            session=600)]
        cibles = dt.to_warn_of_end(doc, bs)
        self.assertEqual([(c["agent"], c["session"], c["prefixe"]) for c in cibles],
                         [(2, 385, "owner"), (7, 500, "author"), (9, 600, "author")])

    def test_cas_168_un_seul_destinataire(self):
        cibles = dt.to_warn_of_end({"owner_agent": 2, "created_session": 385}, BLOCS_168)
        self.assertEqual([(c["agent"], c["session"]) for c in cibles], [(2, 385)])


class Service(unittest.TestCase):
    """The sequence of `services/decks._poser_archive`, simulated database: the human's « J'ai
    fini » notifies the author; neither an agent's archiving nor an archiving without `fini`
    notify anyone.
    """

    def jouer(self, humain, fini, archive_le=None):
        from unittest import mock
        from types import SimpleNamespace as NS
        from sentinel_agora.v2.services import decks as st
        doc = {"id": 168, "title": TITRE, "nature": "trancher", "choix": json.dumps(CHOIX_168),
               "owner_agent": 2, "created_session": 385, "archive_le": archive_le}
        ecrit, prevenus = [], []

        async def rien(*a, **k):
            return None

        async def obtenir(db, tid, did):
            return doc

        async def poser(db, tid, did, le, by, texte, now, agent, session, data):
            ecrit.append((texte, data))

        async def blocs(db, did, archives):
            return BLOCS_168

        async def prevenir(db, who, t, auteur, session, row, prefixe, ligne):
            prevenus.append((auteur, session, prefixe, ligne(who.signataire)))
            return "ops-control-claude@sentinel"
        acteur = NS(is_human=humain, agent_id=15, session_id=None, signataire="Clara")
        t = NS(id=253, subject="UXUI Agora")
        with mock.patch.object(st.sdocs, "admit_archive", rien), \
                mock.patch.object(st, "get_document", obtenir), \
                mock.patch.object(st.dbt, "set_archive", poser), \
                mock.patch.object(st.dbt, "blocks", blocs), \
                mock.patch.object(st, "_warn", prevenir), \
                mock.patch.object(st, "who_signs", lambda a, t: "Clara"):
            rendu = asyncio.run(st.archive_one_document(None, acteur, t, None, 168, fini=fini))
        return rendu, ecrit, prevenus

    def test_fini_de_l_humain_previent_l_auteur(self):
        rendu, ecrit, prevenus = self.jouer(True, True)
        self.assertEqual(rendu, ["ops-control-claude@sentinel"])
        self.assertEqual(ecrit[0][0], f'Clara finished with "{TITRE}"')
        self.assertEqual(len(prevenus), 1)
        self.assertEqual(prevenus[0][:3], (2, 385, "owner"))
        self.assertTrue(prevenus[0][3].startswith(
            f'Clara finished with "{TITRE}": 1 retenue, 6 to review, thread #253'), prevenus[0][3])

    def test_archiver_sans_fini_ne_previent_personne(self):
        rendu, ecrit, prevenus = self.jouer(True, False)
        self.assertEqual((rendu, prevenus), ([], []))
        self.assertEqual(ecrit[0][0], f'Clara archived "{TITRE}"')

    def test_un_agent_ne_dit_pas_fini(self):
        rendu, ecrit, prevenus = self.jouer(False, True)
        self.assertEqual((rendu, prevenus), ([], []))
        self.assertNotIn("fini", ecrit[0][1])

    def test_deja_archive_rien(self):
        rendu, ecrit, prevenus = self.jouer(True, True, archive_le="2026-10-13T23:00:50Z")
        self.assertEqual((rendu, ecrit, prevenus), ([], [], []))


if __name__ == "__main__":
    unittest.main()
