"""A thread's scheduled wake-ups, part 1. Pure rules (`domain/reveils.py`): parsing of the
command's durations and dates (`agora reveil … --dans 30m | --a 14:00 | --le 09/10 14:00
[--toutes 20m] --jusqu-a <date|duration>`), next due time, catch-up after a stop (a single
occurrence), automatic stop, texts of the thread line (`domain/events.py`, `reveil` event).
Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_reveils.py
"""

import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import wakeups as R  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402

UTC = timezone.utc
# 08/10/2026 18:00 UTC = 20:00 in Paris (summer time, UTC+2).
NOW = datetime(2026, 10, 8, 18, 0, tzinfo=UTC)


def paris(*a):
    return datetime(*a, tzinfo=R.PARIS).astimezone(UTC)


class Durees(unittest.TestCase):

    def test_unites(self):
        for v, s in (("30m", 1800), ("30min", 1800), ("30 min", 1800), ("2h", 7200),
                     ("1h30", 5400), ("1h30m", 5400), ("3j", 3 * 86400), ("3d", 3 * 86400),
                     ("2sem", 14 * 86400), ("6mois", 180 * 86400), ("2ans", 730 * 86400),
                     ("1an", 365 * 86400), ("2a", 730 * 86400), ("1j2h", 93600),
                     ("1H", 3600), ("15mins", 900), ("2hours", 7200), ("1hour", 3600),
                     ("3days", 3 * 86400), ("1day", 86400), ("2weeks", 14 * 86400),
                     ("1wk", 7 * 86400), ("6mo", 180 * 86400), ("1month", 30 * 86400),
                     ("6months", 180 * 86400), ("2y", 730 * 86400), ("1year", 365 * 86400),
                     ("2years", 730 * 86400), ("1d2h", 93600)):
            with self.subTest(v=v):
                self.assertEqual(R.analyser_duration(v), s)

    def test_refus(self):
        for v in ("", "30", "abc", "30s", "0m", "1h30x", "-5m", "m"):
            with self.subTest(v=v):
                with self.assertRaises(RefusDomaine) as cm:
                    R.analyser_duration(v, "dans")
                self.assertEqual(cm.exception.status, 422)
                self.assertEqual(cm.exception.body["fields"][0]["name"], "dans")

    def test_lisible(self):
        self.assertEqual(R.readable_duration(60), "1 min")
        self.assertEqual(R.readable_duration(1200), "20 min")
        self.assertEqual(R.readable_duration(3600), "1 h")
        self.assertEqual(R.readable_duration(5400), "1 h 30")
        self.assertEqual(R.readable_duration(86400), "1 j")
        self.assertEqual(R.readable_duration(93600), "1 j 2 h")
        self.assertEqual(R.readable_duration(90), "1 min")  # the minute, not the second


class Dates(unittest.TestCase):

    def test_heure_du_jour_ou_demain(self):
        # 20:00 in Paris: 21:30 is tonight, 14:00 is tomorrow.
        self.assertEqual(R.analyser_hour("21:30", NOW), paris(2026, 10, 8, 21, 30))
        self.assertEqual(R.analyser_hour("14:00", NOW), paris(2026, 10, 9, 14, 0))
        self.assertEqual(R.analyser_hour("14h", NOW), paris(2026, 10, 9, 14, 0))
        self.assertEqual(R.analyser_hour("9h05", NOW), paris(2026, 10, 9, 9, 5))
        # The exact current time is already past: tomorrow.
        self.assertEqual(R.analyser_hour("20:00", NOW), paris(2026, 10, 9, 20, 0))

    def test_formes_de_date(self):
        attendu = paris(2026, 10, 9, 14, 0)
        for v in ("2026-10-09 14:00", "2026-10-09T14:00", "09/10 14:00", "09/10/2026 14:00",
                  "9/10 14h", "09/10/2026T14:00"):
            with self.subTest(v=v):
                self.assertEqual(R.analyser_date(v, NOW, "le"), attendu)

    def test_jour_mois_sans_annee_passe_a_l_an_prochain(self):
        self.assertEqual(R.analyser_date("01/02 10:00", NOW, "le"), paris(2027, 2, 1, 10, 0))

    def test_date_sans_heure(self):
        with self.assertRaises(RefusDomaine) as cm:
            R.analyser_date("09/10", NOW, "le")
        self.assertIn("time", cm.exception.body["why"])
        # For an end: the end of the day.
        self.assertEqual(R.analyser_date("09/10", NOW, "jusqu_a", end_of_day=True),
                         paris(2026, 10, 9, 23, 59))
        self.assertEqual(R.analyser_date("2028-10-08", NOW, "jusqu_a", end_of_day=True),
                         paris(2028, 10, 8, 23, 59))

    def test_dates_invalides(self):
        for v in ("31/02 10:00", "2026-13-01 10:00", "demain", "25:00", "09/10 24:10", ""):
            with self.subTest(v=v):
                with self.assertRaises(RefusDomaine):
                    R.analyser_date(v, NOW, "le")

    def test_changement_d_heure(self):
        # 25/10/2026: switch to winter time; 10:00 in Paris = 09:00 UTC.
        self.assertEqual(R.analyser_date("26/10 10:00", NOW, "le"),
                         datetime(2026, 10, 26, 9, 0, tzinfo=UTC))

    def test_fin_duree_ou_date(self):
        self.assertEqual(R.analyser_end("3h", NOW), NOW + timedelta(hours=3))
        self.assertEqual(R.analyser_end("2ans", NOW), NOW + timedelta(days=730))
        self.assertEqual(R.analyser_end("23:00", NOW), paris(2026, 10, 8, 23, 0))
        self.assertEqual(R.analyser_end("09/10 18:00", NOW), paris(2026, 10, 9, 18, 0))


class Planifier(unittest.TestCase):

    def test_une_fois_dans(self):
        p = R.planifier(NOW, dans="30m")
        self.assertEqual((p.premier, p.intervalle_s, p.fin),
                         (NOW + timedelta(minutes=30), None, NOW + timedelta(minutes=30)))

    def test_une_fois_jusqu_a_ignore(self):
        # Without --toutes, the end is the only due time.
        p = R.planifier(NOW, a="21:00", jusqu_a="2ans")
        self.assertEqual(p.fin, p.premier)

    def test_periodique(self):
        p = R.planifier(NOW, dans="20m", toutes="20m", jusqu_a="3h")
        self.assertEqual(p.intervalle_s, 1200)
        self.assertEqual(p.fin, NOW + timedelta(hours=3))
        self.assertEqual(R.max_count(p.premier, p.intervalle_s, p.fin), 9)

    def test_tres_lointain_admis(self):
        # No arbitrary limit: one minute for two years.
        p = R.planifier(NOW, dans="1m", toutes="1m", jusqu_a="2ans")
        self.assertEqual(p.intervalle_s, 60)

    def test_refus(self):
        cas = [
            ({}, "dans|a|le"),
            ({"dans": "5m", "a": "21:00"}, "dans|a|le"),
            ({"dans": "5m", "toutes": "20m"}, "jusqu_a"),
            ({"le": "01/10/2026 10:00"}, "le"),  # past
            ({"dans": "5m", "toutes": "30s", "jusqu_a": "1h"}, "toutes"),
            ({"dans": "2h", "toutes": "20m", "jusqu_a": "1h"}, "jusqu_a"),  # end before
        ]
        for kw, champ in cas:
            with self.subTest(kw=kw):
                with self.assertRaises(RefusDomaine) as cm:
                    R.planifier(NOW, **kw)
                self.assertEqual(cm.exception.body["fields"][0]["name"], champ)


class Echeances(unittest.TestCase):

    P = NOW
    I = 1200
    FIN = NOW + timedelta(hours=1)  # 4 occurrences: +0, +20, +40, +60

    def test_suivante_a_l_heure(self):
        self.assertEqual(R.following(self.P, self.I, self.FIN, self.P),
                         self.P + timedelta(minutes=20))

    def test_suivante_unique(self):
        self.assertIsNone(R.following(self.P, None, self.P, self.P))

    def test_derniere(self):
        self.assertIsNone(R.following(self.P, self.I, self.FIN, self.P + timedelta(minutes=60)))
        self.assertEqual(R.max_count(self.P, self.I, self.FIN), 4)

    def test_rattrapage_une_seule_occurrence(self):
        # 50 min stop: we play once (at +50), the next is on the grid after now (+60), not three in a
        # row.
        maintenant = self.P + timedelta(minutes=50)
        self.assertEqual(R.following(self.P, self.I, self.FIN, maintenant),
                         self.P + timedelta(minutes=60))

    def test_rattrapage_apres_la_fin(self):
        # The service stayed down beyond the end: one catch-up occurrence, and it is the last.
        self.assertIsNone(R.following(self.P, self.I, self.FIN, self.FIN + timedelta(hours=5)))

    def test_retard(self):
        self.assertIsNone(R.readable_delay(self.P, self.P + timedelta(seconds=59)))
        self.assertIsNone(R.readable_delay(self.P, self.P + timedelta(seconds=119)))
        self.assertEqual(R.readable_delay(self.P, self.P + timedelta(minutes=25)), "25 min")


class Arret(unittest.TestCase):

    def test_raisons(self):
        self.assertIsNone(R.shutdown_of("ouvert", 2))
        self.assertIsNone(R.shutdown_of("ouvert", 1))
        self.assertEqual(R.shutdown_of("ferme", 2), "fil_ferme")
        self.assertEqual(R.shutdown_of("archive", 2), "fil_archive")
        self.assertEqual(R.shutdown_of("ouvert", 0), "sans_destinataire")
        # The closed thread takes precedence over the absence of a recipient.
        self.assertEqual(R.shutdown_of("ferme", 0), "fil_ferme")


class Textes(unittest.TestCase):

    def test_occurrence_livree(self):
        d = {"quoi": "occurrence", "n": 3, "texte": "regarder le run CI", "qui": "forge@sentinel",
             "livre_a": 2, "prochain": "20:40", "retard": None}
        self.assertEqual(ev.texte("reveil", d),
                         "⏰ Wake-up 3: regarder le run CI — delivered to 2 sessions; "
                         "next at 20:40; set by forge@sentinel")

    def test_occurrence_personne(self):
        d = {"quoi": "occurrence", "n": 1, "texte": "t", "qui": "x@y", "livre_a": 0,
             "prochain": None, "retard": "25 min"}
        self.assertEqual(ev.texte("reveil", d),
                         "⏰ Wake-up 1: t — no one listening; late by 25 min; "
                         "last occurrence; set by x@y")

    def test_une_session(self):
        d = {"quoi": "occurrence", "n": 1, "texte": "t", "qui": "x@y", "livre_a": 1,
             "prochain": None, "retard": None}
        self.assertIn("delivered to 1 session;", ev.texte("reveil", d))

    def test_pose_et_arret(self):
        self.assertEqual(
            ev.texte("reveil", {"quoi": "pose", "n": 2, "texte": "t", "qui": "x@y",
                                "cadence": "une fois, à 21:00"}),
            "⏰ Wake-up 2 set by x@y: t — une fois, à 21:00")
        self.assertEqual(ev.texte("reveil", {"quoi": "arret", "n": 2, "raison": "fil fermé"}),
                         "⏰ Wake-up 2 stopped: fil fermé")

    def test_cadence(self):
        p = R.planifier(NOW, dans="20m", toutes="20m", jusqu_a="3h")
        self.assertEqual(R.cadence(p, NOW),
                         "toutes les 20 min, de 20:20 à 23:00 (9 occurrences au plus)")
        self.assertEqual(R.cadence(R.planifier(NOW, a="14:00"), NOW), "une fois, le 09/10 14:00")

    def test_cadence_lointaine_dit_l_annee(self):
        p = R.planifier(NOW, dans="1j", toutes="1j", jusqu_a="2ans")
        self.assertEqual(R.cadence(p, NOW),
                         "chaque jour, de 09/10 20:00 à 07/10/2028 20:00 (730 occurrences au plus)")

    def test_periodes(self):
        self.assertEqual(R.readable_period(60), "chaque minute")
        self.assertEqual(R.readable_period(1200), "toutes les 20 min")
        self.assertEqual(R.readable_period(3600), "chaque heure")
        self.assertEqual(R.readable_period(5400), "toutes les 1 h 30")
        self.assertEqual(R.readable_period(7200), "toutes les 2 h")
        self.assertEqual(R.readable_period(86400), "chaque jour")
        self.assertEqual(R.readable_period(7 * 86400), "tous les 7 jours")
        self.assertEqual(R.readable_period(93600), "toutes les 1 j 2 h")

    def test_evenement_en_base(self):
        from sentinel_agora.v2.db.messages import EVENTS_IN_DB
        self.assertIn("reveil", ev.EVENEMENTS)
        self.assertEqual(ev.EVENEMENTS, EVENTS_IN_DB)


class Schema(unittest.TestCase):
    """v49: the table is born from the block of the 48 -> 49 migration, fresh database included; its
    CHECKs follow the rules (schema text only: no database opened).
    """

    def test_la_base_neuve_passe_par_le_bloc_v49(self):
        from sentinel_agora.v2.db import wakeups, schema
        # v50 comes after (test_secrets.py).
        v49 = "".join(s + ";\n" for s in wakeups.SQL_V49)
        self.assertTrue(schema.full_sql_v49().endswith(v49))
        self.assertIn(schema.full_sql_v49(), schema.full_sql())
        self.assertIn("reveils", schema.TABLES)

    def test_les_check_suivent_les_regles(self):
        from sentinel_agora.v2.db import wakeups
        table = " ".join(wakeups.SQL_V49[0].split())
        # the v49 text: 300; v55 rebuilds it at the ceiling of a message (test_reveils_521.py)
        self.assertIn("CHECK (length(texte) BETWEEN 1 AND 300)", table)
        self.assertIn(f"intervalle_s >= {R.INTERVAL_MIN_S}", table)
        etats = ",".join(f"'{e}'" for e in R.STATES)
        self.assertIn(f"CHECK (etat IN ({etats}))", table)

    def test_la_base_neuve_a_l_evenement_dans_son_check(self):
        from sentinel_agora.v2.db import messages, schema
        self.assertIn("'reveil'", messages.MESSAGES_TABLE)
        self.assertEqual(messages.check_events_of(messages.MESSAGES_TABLE),
                         messages.EVENTS_IN_DB)
        self.assertIn(messages.MESSAGES_TABLE, schema.full_sql())

    def test_la_fraicheur_epargne_un_fil_a_reveil(self):
        from sentinel_agora.v2.db import wakeups
        self.assertEqual(wakeups.wakeup_active("t.id"),
                         "NOT EXISTS (SELECT 1 FROM wakeups rv WHERE rv.thread_id = t.id "
                         "AND rv.state = 'actif')")


if __name__ == "__main__":
    unittest.main()
