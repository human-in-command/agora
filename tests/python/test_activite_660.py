"""Session activity and tokens: the pure domain."""

import unittest
from datetime import datetime, timedelta, timezone

from sentinel_agora.v2.domain import activity as da

T0 = datetime(2026, 10, 12, 16, 0, 30, tzinfo=timezone.utc)
CAPS = {"poste": {"presentes": {da.CAP_ACTIVITY: {"fiabilite": "observe", "via": "registre"},
                                da.CAP_TOKENS: {"fiabilite": "observe"}},
                  "absentes": {}}}


class Lecture(unittest.TestCase):
    def test_activite_valide(self):
        a = da.read_activity({"etat": "attend", "detail": "dialog open",
                              "depuis": "2026-10-12T16:00:00Z"})
        self.assertEqual(a, da.Activity("attend", "dialog open", "2026-10-12T16:00:00.000000Z"))
        self.assertIsNone(da.read_activity(None))

    def test_job_de_fond_n_est_pas_un_tour(self):
        # Claude Code `shell` (turn over, job in the background), sent « inactif · job de fond » by the
        # connector.
        a = da.read_activity({"etat": "inactif", "detail": "job de fond",
                              "depuis": "2026-10-19T19:18:08Z"})
        self.assertEqual(a, da.Activity("inactif", "job de fond", "2026-10-19T19:18:08.000000Z"))
        self.assertEqual(da.read_activity({"etat": "travaille", "detail": "tour"}),
                         da.Activity("travaille", "tour", None))
        self.assertEqual(da.credited_work("inactif", "2026-10-19T19:18:08.000000Z",
                                            da.parse("2026-10-19T19:19:00Z")), {})

    def test_activite_refusee(self):
        for bloc in ({"etat": "occupee"}, {"etat": "travaille", "detail": "Bash(git push)"},
                     {"etat": "travaille", "detail": "x" * 41},
                     {"etat": "travaille", "depuis": "hier"}):
            with self.assertRaises(da.InvalidActivity, msg=bloc):
                da.read_activity(bloc)

    def test_tokens(self):
        t = da.read_tokens({"entree": 1, "sortie": 2, "cache_lu": 3, "cache_ecrit": 4})
        self.assertEqual(t, da.Tokens(1, 2, 3, 4, None))
        self.assertEqual(t.vue(), {"entree": 1, "sortie": 2, "cache_lu": 3, "cache_ecrit": 4})
        for bloc in ({"entree": -1, "sortie": 0, "cache_lu": 0, "cache_ecrit": 0},
                     {"entree": True, "sortie": 0, "cache_lu": 0, "cache_ecrit": 0},
                     {"sortie": 0, "cache_lu": 0, "cache_ecrit": 0}):
            with self.assertRaises(da.InvalidActivity, msg=bloc):
                da.read_tokens(bloc)


class Capacites(unittest.TestCase):
    def test_bloc_sans_sa_capacite(self):
        act = da.Activity("travaille")
        tk = da.Tokens(1, 1, 1, 1)
        self.assertIsNone(da.capability_refusal(act, tk, CAPS))
        sans = {"poste": {"presentes": {da.CAP_ACTIVITY: {"fiabilite": "observe"}}}}
        r = da.capability_refusal(act, tk, sans)
        self.assertEqual(r["code"], "capacite_non_declaree")
        self.assertIn(da.CAP_TOKENS, r["raison"])
        self.assertEqual(da.capability_refusal(None, None, CAPS)["code"], "envoi_vide")
        self.assertEqual(da.capability_refusal(act, None, None)["code"], "capacite_non_declaree")

    def test_fiabilite_de_la_declaration(self):
        self.assertEqual(da.capability_declared(CAPS, da.CAP_ACTIVITY), "observe")
        self.assertIsNone(da.capability_declared({"poste": "x"}, da.CAP_ACTIVITY))


class Ecarts(unittest.TestCase):
    def test_premier_envoi_verse_tout(self):
        # without a base, the base is zero.
        self.assertEqual(da.gaps(None, da.Tokens(5, 6, 7, 8, 9)), da.Tokens(5, 6, 7, 8, 9))
        self.assertIsNone(da.gaps(None, da.Tokens(5, 6, 7, 8)).requetes)

    def test_ecart(self):
        e = da.gaps(da.Tokens(10, 20, 30, 40, 2), da.Tokens(15, 20, 90, 41, 3))
        self.assertEqual(e, da.Tokens(5, 0, 60, 1, 1))

    def test_requetes_inconnues(self):
        self.assertIsNone(da.gaps(da.Tokens(1, 1, 1, 1), da.Tokens(2, 2, 2, 2, 9)).requetes)

    def test_compteur_qui_recule_refait_la_base(self):
        self.assertIsNone(da.gaps(da.Tokens(10, 20, 30, 40), da.Tokens(10, 5, 30, 40)))
        self.assertIsNone(da.gaps(da.Tokens(1, 1, 1, 1, 9), da.Tokens(1, 1, 1, 1, 2)))


class Minutes(unittest.TestCase):
    def test_minute(self):
        self.assertEqual(da.minute(T0), "2026-10-12T16:00Z")

    def test_repartir_sur_deux_minutes(self):
        self.assertEqual(da.distribute(T0, T0 + timedelta(seconds=60)),
                         {"2026-10-12T16:00Z": 30, "2026-10-12T16:01Z": 30})

    def test_repartir_borne(self):
        r = da.distribute(T0, T0 + timedelta(hours=1))
        self.assertEqual(sum(r.values()), da.WORK_MAX_S)
        self.assertEqual(da.distribute(T0, T0), {})

    def test_travail_credite_seulement_si_elle_travaillait(self):
        le = "2026-10-12T16:00:30.000000Z"
        fin = T0 + timedelta(seconds=20)
        self.assertEqual(da.credited_work("travaille", le, fin), {"2026-10-12T16:00Z": 20})
        self.assertEqual(da.credited_work("inactif", le, fin), {})
        self.assertEqual(da.credited_work(None, None, fin), {})

    def test_lignes(self):
        lignes = da.minute_lines({"2026-10-12T16:00Z": 20}, da.Tokens(5, 1, 0, 0, None),
                                   T0 + timedelta(seconds=40))
        self.assertEqual(lignes, {
            "2026-10-12T16:00Z": {"travail_s": 20},
            "2026-10-12T16:01Z": {"entree": 5, "sortie": 1, "cache_lu": 0, "cache_ecrit": 0,
                                  "requetes": 0}})
        self.assertEqual(da.minute_lines({}, da.Tokens(0, 0, 0, 0), T0), {})

    def test_tranches(self):
        lignes = [{"minute": "2026-10-12T16:00Z", "travail_s": 30, "entree": 1},
                  {"minute": "2026-10-12T16:04Z", "travail_s": 60, "sortie": 2},
                  {"minute": "2026-10-12T16:05Z", "travail_s": 10},
                  {"minute": "2026-10-12T15:59Z", "travail_s": 99}]
        t = da.slices(lignes, T0, T0 + timedelta(minutes=10), 5)
        self.assertEqual([x["debut"] for x in t], ["2026-10-12T16:00Z", "2026-10-12T16:05Z"])
        self.assertEqual((t[0]["travail_s"], t[0]["entree"], t[0]["sortie"]), (90, 1, 2))
        self.assertEqual(t[1]["travail_s"], 10)


class Vue(unittest.TestCase):
    def row(self, le):
        return {"activite_etat": "travaille", "activite_detail": "tour",
                "activite_depuis": "2026-10-12T15:59:00.000000Z", "activite_le": le,
                "ended_at": None, "capacites": CAPS}

    def test_fraiche(self):
        v = da.activity_view(self.row("2026-10-12T16:00:00.000000Z"), T0)
        self.assertEqual((v["etat"], v["detail"], v["age_s"], v["perimee"], v["fiabilite"]),
                         ("travaille", "tour", 30, False, "observe"))

    def test_perimee_dit_inconnu(self):
        v = da.activity_view(self.row("2026-10-12T15:40:00.000000Z"), T0)
        self.assertEqual((v["etat"], v["detail"], v["perimee"]), ("inconnu", None, True))

    def test_jamais_dite(self):
        self.assertIsNone(da.activity_view({"activite_etat": None}, T0))
        self.assertIsNone(da.tokens_view({"tokens_le": None}))

    def test_tokens(self):
        v = da.tokens_view({"tokens_entree": 1, "tokens_sortie": 2, "tokens_cache_lu": 3,
                           "tokens_cache_ecrit": 4, "tokens_requetes": None,
                           "tokens_le": "2026-10-12T16:00:00.000000Z"})
        self.assertEqual(v, {"entree": 1, "sortie": 2, "cache_lu": 3, "cache_ecrit": 4,
                             "le": "2026-10-12T16:00:00.000000Z"})


if __name__ == "__main__":
    unittest.main()
