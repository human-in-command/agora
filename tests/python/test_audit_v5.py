"""Small leftovers, pure decisions, without server or database (verification audit, part V5: R3,
R4, R5, R6, F6 and the rest of V2b).

- **R3**: a system line has no author; erasing it is refused with 409 `ligne_systeme`, not
  with 403 "is not yours".
- **R4**: a thread gesture refused to whoever cannot operate it says `fil_non_operable`,
  without the invitation to "ask to enter" nor `created_by`.
- **R5**: at removal, an orphan participant of the caller (their liaison has disappeared)
  remains designable; someone else's never.
- **R6**: `CreateBody.type` bounded to 40 characters, and the refusal copies no more than
  that.
- **F6**: a tool's installation is searched at the session's owner, not only by machine name.
- **Rest of V2b**: mandate lifting named like the event, refusal of the human's "pour"
  without someone else's machine, signature of a question's closing.

cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_audit_v5.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.domain import thread_rules as FR  # noqa: E402
from sentinel_agora.v2.domain import thread_scope as DP  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.identity import Target, Identity  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import threads as rthreads  # noqa: E402
from sentinel_agora.v2.services import messages as smsg  # noqa: E402
from sentinel_agora.v2.services import capabilities as EF  # noqa: E402
from sentinel_agora.v2.services.requests import operations as DG  # noqa: E402
from sentinel_agora.v2.services.requests import recipients as DR  # noqa: E402

A, B = 1, 2
FIL = Thread(id=12, state="ouvert", type="ferme", created_by=7, closed_reason=None,
          closed_at=None, owner_user_id=A)


def _refus(fn, *a, **k):
    try:
        fn(*a, **k)
    except (RefusDomaine, AgoraError) as e:
        return e
    return None


class LigneSysteme(unittest.TestCase):
    """R3."""

    def test_une_ligne_systeme_ne_s_efface_pas(self):
        e = _refus(smsg.decide_erasure, A, None, FIL, 5, systeme=True)
        self.assertEqual((e.status, e.body["error"]), (409, "ligne_systeme"))
        self.assertNotIn("pas de vous", e.body["why"])

    def test_meme_pour_qui_ne_possede_rien(self):
        e = _refus(smsg.decide_erasure, None, None, FIL, 5, systeme=True)
        self.assertEqual(e.body["error"], "ligne_systeme")

    def test_un_message_d_agent_reste_a_son_auteur(self):
        self.assertIsNone(_refus(smsg.decide_erasure, A, A, FIL, 5, systeme=False))
        e = _refus(smsg.decide_erasure, B, A, FIL, 5, systeme=False)
        self.assertEqual((e.status, e.body["error"]), (403, "pas_auteur"))

    def test_sans_drapeau_rien_ne_change(self):
        e = _refus(smsg.decide_erasure, A, None, FIL, 5)
        self.assertEqual((e.status, e.body["error"]), (403, "pas_auteur"))


class FilNonOperable(unittest.TestCase):
    """R4."""

    def test_refus_dedie_sans_createur(self):
        e = FR.not_operable(FIL)
        self.assertEqual((e.status, e.body["error"]), (403, "fil_non_operable"))
        corps = repr(e.body)
        self.assertNotIn("created_by", corps)
        self.assertNotIn("demande-entree", corps)
        self.assertNotIn("ferme : seuls ses participants", corps)
        self.assertEqual(e.body["thread_id"], 12)

    def test_non_participant_inchange(self):
        e = FR.not_participant(FIL)
        self.assertEqual(e.body["error"], "non_participant")
        self.assertIn("created_by", e.body)


class TypeBorne(unittest.TestCase):
    """R6."""

    def test_longueur_max(self):
        rthreads.CreateBody(subject="s", type="x" * 40)
        with self.assertRaises(ValidationError):
            rthreads.CreateBody(subject="s", type="x" * 41)

    def test_le_refus_ne_recopie_pas_tout(self):
        e = _refus(FR.reject_kind, "y" * 500)
        self.assertEqual(e.body["error"], "champ_invalide")
        self.assertLess(len(e.body["why"]), 100)
        self.assertNotIn("y" * 60, repr(e.body))

    def test_type_connu_ou_absent(self):
        self.assertIsNone(_refus(FR.reject_kind, None))
        self.assertIsNone(_refus(FR.reject_kind, "ferme"))
        self.assertEqual(_refus(FR.reject_kind, "zzz").body["error"], "champ_invalide")


class OrphelinDeLiaison(unittest.TestCase):
    """R5: the thread's team no longer has a liaison of the agent."""

    EQ = DP.equipe(3)
    ORPHELIN = DP.Member(proprietaire=A)                     # no liaison
    LIE = DP.Member(proprietaire=A, liaisons=frozenset({(3, 9)}))

    def test_sans_propre_il_est_inconnu(self):
        self.assertFalse(DP.designable(self.EQ, self.ORPHELIN))

    def test_propre_a_l_appelant_il_se_designe(self):
        self.assertTrue(DP.designable(self.EQ, self.ORPHELIN, own_value=True))

    def test_propre_ne_fait_pas_exister_un_inconnu(self):
        self.assertFalse(DP.designable(self.EQ, None, own_value=True))
        self.assertFalse(DP.designable(self.EQ, DP.Member(proprietaire=None), own_value=True))
        self.assertFalse(DP.designable(None, self.ORPHELIN, own_value=True))

    def test_le_cas_courant_est_inchange(self):
        self.assertTrue(DP.designable(self.EQ, self.LIE))
        self.assertFalse(DP.designable(DP.equipe(4), self.LIE))
        perso = DP.personal(A)
        self.assertTrue(DP.designable(perso, DP.Member(proprietaire=A)))
        self.assertFalse(DP.designable(perso, DP.Member(proprietaire=B)))

    def test_les_agents_propres_au_fil(self):
        membres = {10: DP.Member(proprietaire=A), 20: DP.Member(proprietaire=B),
                   30: DP.Member(proprietaire=None)}
        self.assertEqual(DP.own_ones(A, membres), {10})
        self.assertEqual(DP.own_ones(None, membres), set())


INSTALLATIONS = {
    1: {"id": 1, "machine_id": 1, "machine": "laptop", "outil": "claude", "proprietaire": A,
        "capacites": {"modeles": [{"id": "a"}]}},
    2: {"id": 2, "machine_id": 2, "machine": "laptop", "outil": "claude", "proprietaire": B,
        "capacites": {"modeles": [{"id": "b"}]}},
}


class InstallationParProprietaire(unittest.TestCase):
    """F6: two « laptop » machines at two owners."""

    def test_chacun_trouve_la_sienne(self):
        self.assertEqual(EF.declared_catalog_name(INSTALLATIONS, "laptop", "claude", A),
                         ({"id": "a"},))
        self.assertEqual(EF.declared_catalog_name(INSTALLATIONS, "laptop", "claude", B),
                         ({"id": "b"},))

    def test_un_proprietaire_inconnu_ne_trouve_rien(self):
        self.assertEqual(EF.declared_catalog_name(INSTALLATIONS, "laptop", "claude", None), ())
        self.assertEqual(EF.declared_catalog_name(INSTALLATIONS, "laptop", "claude", 99), ())

    def test_sans_proprietaire_donne_comme_avant(self):
        self.assertEqual(EF.declared_catalog_name(INSTALLATIONS, "laptop", "claude"),
                         ({"id": "a"},))
        self.assertIsNone(EF.installation_by_name(INSTALLATIONS, "ailleurs", "claude"))


def _cible(agent_id=20, code="k4f2", ended=None):
    return Target(Identity("claude", "laptop", "claude", "depot"), session_id=7,
                 session_code=code, agent_id=agent_id, session_ended=ended)


class PourDeLHumain(unittest.TestCase):
    """Rest of V2b: the "pour" of a message from the human, someone else's agent."""

    def test_session_close_d_autrui_sans_machine(self):
        e = _refus(smsg.target_for, 5, _cible(ended="hier"), [_Ligne(None)], to_self=False)
        self.assertEqual(e.body["error"], "session_close")
        self.assertNotIn("laptop", repr(e.body))

    def test_pas_participant_d_autrui_sans_machine(self):
        e = _refus(smsg.target_for, 5, _cible(), [], to_self=False)
        self.assertEqual(e.body["error"], "pas_participant")
        self.assertNotIn("laptop", repr(e.body))

    def test_a_soi_inchange(self):
        e = _refus(smsg.target_for, 5, _cible(ended="hier"), [_Ligne(None)])
        self.assertIn("claude@laptop", repr(e.body))
        self.assertEqual(_refus(smsg.target_for, 5, _cible(), [_Ligne(None)]), None)
        self.assertEqual(smsg.target_for(5, _cible(), [_Ligne(None)]), (20, 7))


class _Ligne:
    def __init__(self, session_id):
        self.session_id = session_id


class Mandat(unittest.TestCase):
    """Rest of V2b: the mandate lifting line carries the event's name."""

    def test_formes(self):
        self.assertEqual(FR.mandate_lifted_line("c@m#x", "left the thread"),
                         "Mandate lifted: c@m#x, who held it, left the thread. "
                         "The mandate is now open (floating).")
        self.assertEqual(FR.mandate_lifted_line("c", "was removed from the thread by Clara"),
                         "Mandate lifted: c, who held it, was removed from the thread by Clara. "
                         "The mandate is now open (floating).")


class SignatureCloture(unittest.TestCase):
    """Rest of V2b: closing a question is signed with the human's name."""

    def test_nom_affiche(self):
        h = {"name": "clara", "machine": "sentinel", "display_name": "Clara"}
        self.assertEqual(DG.human_signature(h), "Clara")

    def test_sans_nom_affiche_le_handle(self):
        self.assertEqual(DG.human_signature({"name": "clara", "machine": "sentinel",
                                              "display_name": None}), "clara@agora")
        # a human is addressed `name@agora`, not through their machine.
        self.assertEqual(DG.human_signature({"name": "clara", "machine": "sentinel"}),
                         "clara@agora")


class CodeMort(unittest.TestCase):
    """Code without a caller is removed."""

    def test_retires(self):
        from sentinel_agora.v2.domain import sharing
        from sentinel_agora.v2.services import thread_views
        for nom in ("participant_vu", "recents_vus", "ariane_vue"):
            self.assertFalse(hasattr(sharing, nom), nom)
        self.assertFalse(hasattr(thread_views, "handles_de"))


if __name__ == "__main__":
    unittest.main()
