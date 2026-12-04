"""A frictionless machine enrollment: PURE tests of the server rules. Neither database, nor
server, nor network.

- a malformed installation code is said (character, length) instead of "unknown" (part 5);
- a machine's name judged before validation: free, exists, bound (part 4);
- a token only revokes itself if it belongs to a machine (part 1);
- the `pas_de_poste` refusal says the real reason, and the interface shows it;
- the enrollment card knows it is about replacing a machine (part 4).

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_enrolement_532.py   (from the repository root)
"""

import unittest
from datetime import datetime, timedelta, timezone

from sentinel_agora.v2.domain import installation as R
from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.errors import AgoraError
from sentinel_agora.v2.services import machines as msvc

NOW = datetime(2026, 10, 9, 16, 30, tzinfo=timezone.utc)


class CodeMalForme(unittest.TestCase):
    def test_le_caractere_est_nomme(self):
        self.assertIn("« ~ »", R.default_code("YMF8-KRET~"))
        self.assertIn("« 0 »", R.default_code("YMF0-KRET"))

    def test_la_longueur_est_dite(self):
        self.assertIn("7 caractères au lieu de 8", R.default_code("YMF8-KRE"))
        self.assertIn("vide", R.default_code(""))
        self.assertIn("vide", R.default_code(None))

    def test_un_bon_code_n_a_pas_de_defaut(self):
        for c in ("YMF8-KRET", "ymf8 kret", "YMF8KRET"):
            self.assertIsNone(R.default_code(c), c)
            self.assertEqual(R.canonical(c), "YMF8KRET")


class EtatDuNom(unittest.TestCase):
    def test_trois_etats(self):
        self.assertEqual(R.state_name(linked=None, active_token_row=False), "libre")
        self.assertEqual(R.state_name(linked=None, active_token_row=True), "existe")
        self.assertEqual(R.state_name(linked="p52", active_token_row=True), "liee")
        self.assertEqual(R.state_name(linked="p52", active_token_row=False), "liee")


class RevocationDeSoi(unittest.TestCase):
    def test_une_machine_se_revoque(self):
        self.assertIsNone(msvc.self_revocation_refusal("machine", False))

    def test_jamais_l_operateur_ni_l_interface(self):
        for kind, op in (("machine", True), ("interface", True), ("application", False),
                         ("interface", False)):
            e = msvc.self_revocation_refusal(kind, op)
            self.assertIsInstance(e, AgoraError, (kind, op))
            self.assertEqual(e.status, 403)


def _inst(machine="nomade", outil="claude-code", vu=NOW, presentes=(dl.TYPE_TERMINATE,),
          absentes=None, depots=("nomad-control",), proprietaire=1):
    return {"id": 9, "machine": machine, "machine_id": 5, "outil": outil, "mesure_le": vu,
            "proprietaire": proprietaire,
            "capacites": {"presentes": {p: {} for p in presentes},
                          "absentes": absentes if absentes is not None else {
                              dl.TYPE_LAUNCH: "binaire claude introuvable (PATH du connecteur, "
                                              "ou « binaire » de sa configuration)"},
                          "depots": list(depots)}}


def _raison(inst, **kw):
    return dl.no_offer_reason(inst, NOW, 90, lambda v: v, kw.get("machines"),
                                machine=kw.get("machine", "nomade"),
                                outil=kw.get("outil", "claude-code"))


class PasDePoste(unittest.TestCase):
    """Beta test: the connector of a machine was alive, but « binaire claude introuvable »; the
    refusal said « aucun service de poste vivant ».
    """

    def test_capacite_absente_avec_sa_raison(self):
        r = _raison(_inst())
        self.assertIn("vivant", r)
        self.assertIn("binaire claude introuvable", r)
        self.assertIn("agora etat", r)
        self.assertNotIn("aucun service de poste vivant", r)

    def test_poste_muet(self):
        r = _raison(_inst(vu=NOW - timedelta(minutes=12)))
        self.assertIn("ne s'est pas manifesté depuis 12 min", r)
        r = _raison(_inst(vu=None))
        self.assertIn("ne s'est jamais manifesté", r)

    def test_outil_inconnu_sur_ce_poste(self):
        r = _raison(None)
        self.assertIn("claude-code", r)
        self.assertIn("nomade", r)
        self.assertIn("aucun connecteur", r)

    def test_rien_a_lancer(self):
        r = _raison(_inst(presentes=(dl.TYPE_LAUNCH,), absentes={}, depots=()))
        self.assertIn("aucun projet", r)

    def test_le_refus_cite_la_raison(self):
        offre_none = dict(actif=True, offer=None, machine="nomade",
                          outil="claude-code", depot="d", role="r", brief="",
                          thread_state="ouvert", brief_max=32000)
        with self.assertRaises(dl.Refusal) as c:
            dl.check_launch(**offre_none, without_offer="claude-code sur nomade : X")
        self.assertEqual(c.exception.code, "pas_de_poste")
        self.assertIn("claude-code sur nomade : X", c.exception.why_text)
        # Without a known reason: the former text.
        with self.assertRaises(dl.Refusal) as c:
            dl.check_launch(**offre_none)
        self.assertIn("no live host service", c.exception.why_text)


class Indisponibles(unittest.TestCase):
    def test_les_postes_qui_ne_lancent_pas_et_pourquoi(self):
        sentinel = {**_inst(machine="sentinel", presentes=(dl.TYPE_LAUNCH, dl.TYPE_TERMINATE),
                            absentes={}), "id": 1}
        nomade = _inst()
        insts = [sentinel, nomade]
        offers = dl.offers(insts, NOW, 90, lambda v: v)
        self.assertEqual([o.machine for o in offers], ["sentinel"])
        ind = dl.indisponibles(1, insts, offers, NOW, 90, lambda v: v)
        self.assertEqual(len(ind), 1)
        self.assertEqual((ind[0]["machine"], ind[0]["outil"]), ("nomade", "claude-code"))
        self.assertIn("binaire claude introuvable", ind[0]["raison"])

    def test_seulement_les_siens(self):
        insts = [_inst(proprietaire=2)]
        self.assertEqual(dl.indisponibles(1, insts, [], NOW, 90, lambda v: v), [])
        self.assertEqual(dl.indisponibles(None, insts, [], NOW, 90, lambda v: v), [])

    def test_un_outil_jamais_declare_n_est_pas_liste(self):
        # An installation without capabilities (tool detected, never declared): nothing to say.
        insts = [{**_inst(), "capacites": None}]
        self.assertEqual(dl.indisponibles(1, insts, [], NOW, 90, lambda v: v), [])


class CarteEnrolement(unittest.TestCase):
    def _e(self):
        return {"user_code": "ABCDEF", "machine_name": "p52", "kind": "machine",
                "state": "en_attente", "requested_at": "2026-10-09T16:00:00Z",
                "expires_at": "2026-10-09T16:10:00Z", "requested_ip": "192.168.1.20",
                "polls_count": 3, "decided_by": None, "decided_at": None,
                "decision_note": None, "replace_active": 0, "delivered_at": None,
                "compte": "clara"}  # the account the machine will belong to

    def test_machine_active_signalee(self):
        v = msvc.enrollment_view(self._e(), NOW, active_machine="2026-09-25T10:00:00Z")
        self.assertEqual(v["machine_active"], "2026-09-25T10:00:00Z")
        self.assertEqual(v["compte"], "clara")
        v = msvc.enrollment_view(self._e(), NOW)
        self.assertIsNone(v["machine_active"])


if __name__ == "__main__":
    unittest.main()
