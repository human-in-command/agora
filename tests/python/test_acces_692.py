"""A thread's access, `libre` or `invitation`. Pure rules (`domain/access.py`,
`fil_regles.decider_jointure` and `decider_acces`, `invitations.decider_demande_entree`,
`annuaire.entree`), the text of the thread line, the text of the v75 schema, the routes and
the grammar. Neither database nor server.
"""

import dataclasses
import json
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.domain import access as acces, directory, events, thread_rules  # noqa: E402
from sentinel_agora.v2.domain import invitations as di  # noqa: E402
from sentinel_agora.v2.domain import thread_scope as dp  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402

ICI = Path(__file__).resolve().parents[2]
GRAMMAIRE = ICI / "connector" / "grammaire.json"

AGENT = Actor("agent", 1, 10, "a@sentinel")
HUMAIN = Actor("humain", 2, None, "clara@agora", nom="Clara")
OPERATEUR = Actor("operateur", None, None, "sentinel", nom="Clara")
LIBRE = Thread(id=7, type="ferme", state="ouvert", scope="personal", acces="libre")
SUR_INVITATION = dataclasses.replace(LIBRE, acces="invitation")
EQUIPE = dataclasses.replace(LIBRE, scope="team", team_id=3)   # acces=libre, despite the scope


def refus(f, *a, **kw):
    try:
        f(*a, **kw)
    except RefusDomaine as e:
        return e
    return None


def code(f, *a, **kw):
    e = refus(f, *a, **kw)
    return None if e is None else (e.status, e.body["error"])


class Valeurs(unittest.TestCase):
    def test_non_precise(self):
        self.assertIsNone(acces.validate(None))

    def test_les_deux_valeurs(self):
        self.assertEqual(acces.validate("libre"), "libre")
        self.assertEqual(acces.validate(" Invitation "), "invitation")

    def test_valeur_invalide_422(self):
        self.assertEqual(code(acces.validate, "ouvert"), (422, "champ_invalide"))
        self.assertEqual(code(acces.validate, ""), (422, "champ_invalide"))

    def test_defaut_a_la_creation_selon_la_portee(self):
        self.assertEqual(acces.initial(None, "personal"), "libre")
        self.assertEqual(acces.initial("invitation", "personal"), "invitation")
        self.assertEqual(acces.initial("libre", "personal"), "libre")
        self.assertEqual(acces.initial(None, "team"), "invitation")
        self.assertEqual(acces.initial("invitation", "team"), "invitation")

    def test_fil_d_equipe_jamais_libre(self):
        self.assertEqual(code(acces.initial, "libre", "team"), (409, "acces_equipe"))
        self.assertEqual(code(acces.initial, "ouvert", "personal"), (422, "champ_invalide"))

    def test_effectif_tient_compte_de_la_portee(self):
        self.assertEqual(acces.effective_value(LIBRE), "libre")
        self.assertEqual(acces.effective_value(SUR_INVITATION), "invitation")
        self.assertEqual(acces.effective_value(EQUIPE), "invitation")

    def test_un_fil_sans_colonne_reste_sur_invitation(self):
        self.assertEqual(Thread(id=1, type="ferme", state="ouvert").acces, "invitation")
        self.assertEqual(Thread.depuis_row({"id": 1, "type": "ferme", "state": "ouvert"}).acces,
                         "invitation")
        self.assertEqual(Thread.depuis_row({"id": 1, "type": "ferme", "state": "ouvert",
                                         "acces": "libre"}).acces, "libre")


class Jointure(unittest.TestCase):
    def test_agent_rejoint_un_fil_libre(self):
        self.assertTrue(thread_rules.decide_join(AGENT, {"agent"}, LIBRE))

    def test_agent_deja_participant_n_entre_pas_deux_fois(self):
        self.assertFalse(thread_rules.decide_join(AGENT, {"agent", "participant"}, LIBRE))

    def test_fil_sur_invitation_reste_ferme(self):
        e = refus(thread_rules.decide_join, AGENT, {"agent"}, SUR_INVITATION)
        self.assertEqual((e.status, e.body["error"]), (409, "fil_ferme_sur_invitation"))
        self.assertIn("agora request-join 7", e.body["what_to_do"])

    def test_fil_d_equipe_jamais_libre(self):
        self.assertEqual(code(thread_rules.decide_join, AGENT, {"agent"}, EQUIPE),
                         (409, "fil_ferme_sur_invitation"))

    def test_fil_libre_archive_ou_clos(self):
        self.assertEqual(
            code(thread_rules.decide_join, AGENT, {"agent"},
                 dataclasses.replace(LIBRE, state="archive")), (409, "fil_archive"))
        self.assertEqual(
            code(thread_rules.decide_join, AGENT, {"agent"},
                 dataclasses.replace(LIBRE, state="ferme", closed_reason="conclusion")),
            (409, "fil_ferme"))

    def test_l_operateur_n_entre_pas(self):
        self.assertEqual(code(thread_rules.decide_join, OPERATEUR, {"operateur"}, LIBRE),
                         (403, "non_participant"))

    def test_l_humain_comme_avant(self):
        self.assertTrue(thread_rules.decide_join(HUMAIN, {"humain"}, SUR_INVITATION))
        self.assertFalse(thread_rules.decide_join(HUMAIN, {"humain", "participant"}, LIBRE))


class DemandeEntree(unittest.TestCase):
    from datetime import datetime, timezone
    NOW = datetime(2026, 10, 15, 12, 0, tzinfo=timezone.utc)

    def test_fil_libre_pas_de_demande(self):
        self.assertTrue(di.decide_join_request({"agent"}, LIBRE, None, self.NOW, 60))

    def test_fil_sur_invitation_la_demande_suit_son_cours(self):
        self.assertFalse(di.decide_join_request({"agent"}, SUR_INVITATION, None, self.NOW, 60))

    def test_fil_d_equipe_la_demande_suit_son_cours(self):
        self.assertFalse(di.decide_join_request({"agent"}, EQUIPE, None, self.NOW, 60))

    def test_les_gardes_d_avant_restent(self):
        self.assertEqual(code(di.decide_join_request, {"agent", "participant"}, LIBRE, None,
                              self.NOW, 60), (409, "deja_participant"))
        self.assertEqual(code(di.decide_join_request, {"agent"},
                              dataclasses.replace(LIBRE, state="archive"), None, self.NOW, 60),
                         (409, "fil_archive"))


class ValeurEntree(unittest.TestCase):
    PERSO = dp.personal(5)

    def test_libre_quand_on_peut_devenir_participant(self):
        m = dp.Member(5)
        self.assertEqual(directory.entree(self.PERSO, m, False, free=True), "libre")

    def test_sans_libre_demander_comme_avant(self):
        self.assertEqual(directory.entree(self.PERSO, dp.Member(5), False), "demander")

    def test_deja_participant_prime(self):
        self.assertEqual(directory.entree(self.PERSO, dp.Member(5), True, free=True),
                         "participant")

    def test_agent_d_un_autre_proprietaire_jamais_libre(self):
        self.assertEqual(directory.entree(self.PERSO, dp.Member(9), False, free=True),
                         "mise_a_disposition")


class Changement(unittest.TestCase):
    def test_le_createur_change_l_acces(self):
        d = thread_rules.decide_access(AGENT, {"agent", "participant", "createur"},
                                     SUR_INVITATION, "libre")
        self.assertEqual((d["acces"], d["ancien"], d["qui"]), ("libre", "invitation", "a@sentinel"))

    def test_un_humain_participant_change_l_acces(self):
        d = thread_rules.decide_access(HUMAIN, {"humain", "participant"}, LIBRE, "invitation")
        self.assertEqual((d["acces"], d["ancien"]), ("invitation", "libre"))

    def test_un_agent_non_createur_est_refuse(self):
        self.assertEqual(code(thread_rules.decide_access, AGENT, {"agent", "participant"},
                              LIBRE, "invitation"), (403, "pas_createur"))

    def test_un_humain_non_participant_est_refuse(self):
        self.assertEqual(code(thread_rules.decide_access, HUMAIN, {"humain"}, LIBRE, "invitation"),
                         (403, "non_participant"))

    def test_rien_a_changer(self):
        self.assertIsNone(thread_rules.decide_access(
            AGENT, {"agent", "participant", "createur"}, LIBRE, "libre"))

    def test_valeur_invalide(self):
        self.assertEqual(code(thread_rules.decide_access, AGENT,
                              {"agent", "participant", "createur"}, LIBRE, "ouvert"),
                         (422, "champ_invalide"))

    def test_fil_d_equipe_ne_devient_pas_libre(self):
        equipe = dataclasses.replace(EQUIPE, acces="invitation")
        self.assertEqual(code(thread_rules.decide_access, HUMAIN, {"humain", "participant"},
                              equipe, "libre"), (409, "acces_equipe"))

    def test_fil_archive(self):
        self.assertEqual(code(thread_rules.decide_access, AGENT,
                              {"agent", "participant", "createur"},
                              dataclasses.replace(LIBRE, state="archive"), "invitation"),
                         (409, "fil_archive"))


class LigneDuFil(unittest.TestCase):
    def test_textes(self):
        self.assertEqual(
            events.texte("renommage", {"par": "agent", "qui": "a@sentinel", "acces": "libre",
                                       "ancien": "invitation"}),
            "a@sentinel set the thread to open-access")
        self.assertEqual(
            events.texte("renommage", {"par": "humain", "qui": "Clara", "acces": "invitation",
                                       "ancien": "libre"}),
            "Clara set the thread to invite-only")

    def test_la_ligne_ne_reveille_personne(self):
        self.assertTrue(events.sans_livraison("renommage", {"acces": "libre"}))
        # the subject rename is still delivered
        self.assertFalse(events.sans_livraison("renommage", {"ancien": "a", "nouveau": "b"}))

    def test_aucun_nouvel_evenement(self):
        # the CHECK of `messages.event` is frozen: the line reuses `renommage`.
        self.assertIn("renommage", events.EVENEMENTS)


class SchemaV75(unittest.TestCase):
    """The schema text only (the migration is tried by hand on a copy of the database)."""

    def test_version_et_base_neuve(self):
        from sentinel_agora.v2.db import schema, threads
        v75 = "".join(s + ";\n" for s in threads.SQL_V75)
        self.assertIn(v75, schema.full_sql())  # v76 is added after
        self.assertGreaterEqual(schema.VERSION, 75)
        self.assertTrue(callable(schema._migrate_74_75))

    def test_colonne_invitation_par_defaut(self):
        from sentinel_agora.v2.db import threads
        alter = " ".join(threads.SQL_V75[0].split())
        self.assertIn("ALTER TABLE threads ADD COLUMN acces TEXT NOT NULL DEFAULT 'invitation'",
                      alter)
        self.assertIn("CHECK (acces IN ('libre','invitation'))", alter)

    def test_la_migration_chaine_74_vers_75(self):
        import inspect
        from sentinel_agora.v2.db import schema
        src = inspect.getsource(schema.ensure)
        self.assertIn("await _migrate_74_75(con)", src)
        mig = inspect.getsource(schema._migrate_74_75)
        for attendu in ("BEGIN IMMEDIATE", "SQL_V75", "user_version = 75", "ROLLBACK"):
            self.assertIn(attendu, mig)


class Routes(unittest.TestCase):
    def test_routes_agent_et_interface(self):
        from sentinel_agora.v2.routes import threads
        from sentinel_agora.v2.routes.ui import operations
        agent = {(r.path, m) for r in threads.router.routes for m in getattr(r, "methods", ())}
        ui = {(r.path, m) for r in operations.router.routes for m in getattr(r, "methods", ())}
        self.assertIn(("/api/v3/threads/{thread_id}/access", "PUT"), agent)
        self.assertIn(("/api/v3/ui/threads/{thread_id}/access", "PUT"), ui)

    def test_acces_facultatif_a_la_creation(self):
        from sentinel_agora.v2.routes import threads
        from sentinel_agora.v2.routes.ui import operations
        self.assertIsNone(threads.CreateBody(subject="s").access)
        self.assertIsNone(operations.UiThreadBody(subject="s").access)
        self.assertEqual(threads.CreateBody(subject="s", access="invitation").access, "invitation")


class Grammaire(unittest.TestCase):
    def setUp(self):
        d = json.loads(GRAMMAIRE.read_text(encoding="utf-8"))
        self.cmds = {c["nom"]: c for c in d["commandes"]}

    def test_commande_acces(self):
        c = self.cmds["acces"]
        self.assertEqual(c["famille"], "Threads")
        self.assertTrue(c["ecrit"])
        self.assertEqual([a["nom"] for a in c["args"]], ["fil", "acces"])
        self.assertEqual(c["args"][1]["type"], "choix")
        self.assertEqual(c["args"][1]["choix"], ["libre", "invitation"])

    def test_rejoindre_dit_le_nouvel_acces(self):
        self.assertIn("free", self.cmds["rejoindre"]["resume"])

    def test_option_acces_a_l_ouverture(self):
        opt = {o["nom"]: o for o in self.cmds["ouvrir"]["opts"]}["acces"]
        self.assertEqual(opt["choix"], ["libre", "invitation"])


if __name__ == "__main__":
    unittest.main()
