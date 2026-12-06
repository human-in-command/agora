"""Wake-ups programmable "for a human": days of the week (`chaque lundi a 09:00`), end by number
of occurrences (`fois`), long text (a preset), plain preview before validation. Neither
database nor server.

- **Pure rules** (`domain/reveils.py`): `analyser_jours`, `planifier` (`chaque`, `fois`),
  `suivante` / `nombre_max` with `jours`, `cadence`, `valider_texte(maximum)`, `apercu`.
- **Models**: any new field between connector, interface and server goes through `PoseBody`
  (extra="forbid"): `chaque`, `fois`; `ApercuBody` without text.
- **v55 schema**: `reveils` rebuilt (`jours` column, wide text), schema text only.
- **Front / server agreement**: the body of `corpsCreation` (reveils-pur.js, replayed by node)
  passes the model AND the parsing.
- **Agents**: `grammaire.json` carries `--chaque` and `--fois`.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_reveils_521.py
"""

import json
import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.domain import wakeups as R  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.routes import wakeups as route  # noqa: E402
from sentinel_agora.v2.services import wakeups as S  # noqa: E402

UTC = timezone.utc
# Thursday 08/10/2026 18:00 UTC = 20:00 in Paris (summer time).
NOW = datetime(2026, 10, 8, 18, 0, tzinfo=UTC)
GRAMMAIRE = ICI / "connector" / "grammaire.json"


def paris(*a):
    return datetime(*a, tzinfo=R.PARIS).astimezone(UTC)


def champ(f, *a, **k):
    try:
        f(*a, **k)
    except RefusDomaine as e:
        return e.body["fields"][0]["name"] if "fields" in e.body else e.body
    return None


class Jours(unittest.TestCase):
    def test_noms(self):
        for v, att in (("lun", (1,)), ("Lundi", (1,)), ("lundi mercredi", (1, 3)),
                       ("lun,mer,ven", (1, 3, 5)), ("mer, lun", (1, 3)),
                       ("lun et jeu", (1, 4)), ("dim", (7,)), ("samedi", (6,)),
                       ("lun lun", (1,)), ("mar,jeu", (2, 4)),
                       ("mon", (1,)), ("Monday", (1,)), ("mon,wed,fri", (1, 3, 5)),
                       ("mon and thu", (1, 4)), ("tue,thu,sat,sun", (2, 4, 6, 7)),
                       ("thursday", (4,)), ("friday", (5,))):
            self.assertEqual(R.analyser_days(v), att, v)

    def test_mots_groupes(self):
        self.assertEqual(R.analyser_days("jours"), (1, 2, 3, 4, 5, 6, 7))
        self.assertEqual(R.analyser_days("tous"), (1, 2, 3, 4, 5, 6, 7))
        self.assertEqual(R.analyser_days("ouvres"), (1, 2, 3, 4, 5))
        self.assertEqual(R.analyser_days("semaine"), (1, 2, 3, 4, 5))
        self.assertEqual(R.analyser_days("weekend"), (6, 7))
        self.assertEqual(R.analyser_days("lun,weekend"), (1, 6, 7))
        self.assertEqual(R.analyser_days("every day"), (1, 2, 3, 4, 5, 6, 7))
        self.assertEqual(R.analyser_days("daily"), (1, 2, 3, 4, 5, 6, 7))
        self.assertEqual(R.analyser_days("weekdays"), (1, 2, 3, 4, 5))
        self.assertEqual(R.analyser_days("mon,weekends"), (1, 6, 7))

    def test_refus(self):
        for v in ("", None, "foo", "lun,foo", "lundi 9h"):
            with self.assertRaises(RefusDomaine, msg=repr(v)):
                R.analyser_days(v)
        self.assertEqual(champ(R.analyser_days, "foo"), "chaque")

    def test_csv_aller_retour(self):
        self.assertEqual(R.days_csv((1, 3)), "1,3")
        self.assertEqual(R.days_of_csv("1,3"), (1, 3))
        self.assertIsNone(R.days_of_csv(None))
        self.assertIsNone(R.days_of_csv(""))

    def test_lisible(self):
        self.assertEqual(R.readable_days((1,)), "every Monday")
        self.assertEqual(R.readable_days((1, 4)), "every Monday and Thursday")
        self.assertEqual(R.readable_days((1, 3, 5)), "every Monday, Wednesday and Friday")
        self.assertEqual(R.readable_days((1, 2, 3, 4, 5)), "every weekday")
        self.assertEqual(R.readable_days((6, 7)), "every weekend")
        self.assertEqual(R.readable_days((1, 2, 3, 4, 5, 6, 7)), "every day")


class Planifier(unittest.TestCase):
    def test_chaque_lundi_fois(self):
        p = R.planifier(NOW, a="09:00", chaque="lun", fois=3)
        self.assertEqual(p.jours, (1,))
        self.assertIsNone(p.intervalle_s)
        self.assertEqual(p.premier, paris(2026, 10, 12, 9, 0))
        self.assertEqual(p.fin, paris(2026, 10, 26, 9, 0))
        self.assertEqual(R.max_count(p.premier, p.intervalle_s, p.fin, p.jours), 3)

    def test_chaque_jusqu_a_une_date(self):
        p = R.planifier(NOW, a="09:00", chaque="lun,jeu", jusqu_a="30/11")
        self.assertEqual(p.premier, paris(2026, 10, 12, 9, 0))
        self.assertEqual(p.fin, paris(2026, 11, 30, 23, 59))
        # Mondays 12/10 … 30/11 = 8; Thursdays 15/10 … 26/11 = 7
        self.assertEqual(R.max_count(p.premier, p.intervalle_s, p.fin, p.jours), 15)

    def test_premiere_occurrence_aujourd_hui_ou_la_semaine_suivante(self):
        # Thursday 20:00 in Paris: 21:00 is still to come, 19:00 is past.
        self.assertEqual(R.planifier(NOW, a="21:00", chaque="jeu", fois=1).premier,
                         paris(2026, 10, 8, 21, 0))
        self.assertEqual(R.planifier(NOW, a="19:00", chaque="jeu", fois=1).premier,
                         paris(2026, 10, 15, 19, 0))

    def test_changement_d_heure_garde_l_heure_de_paris(self):
        p = R.planifier(NOW, a="09:00", chaque="lun", fois=4)  # 12, 19, 26/10, 02/11
        self.assertEqual(p.fin, paris(2026, 11, 2, 9, 0))
        # 26/10 (after the switch to winter time on the 25th): 09:00 Paris = 08:00 UTC
        t = R.following(p.premier, p.intervalle_s, p.fin, paris(2026, 10, 19, 9, 1), p.jours)
        self.assertEqual(t, datetime(2026, 10, 26, 8, 0, tzinfo=UTC))

    def test_toutes_avec_fois(self):
        p = R.planifier(NOW, dans="20m", toutes="20m", fois=4)
        self.assertEqual(p.fin, NOW + timedelta(minutes=20 + 3 * 20))
        self.assertEqual(R.max_count(p.premier, p.intervalle_s, p.fin), 4)
        un = R.planifier(NOW, dans="20m", toutes="20m", fois=1)
        self.assertEqual(un.fin, un.premier)

    def test_refus(self):
        cas = [
            (dict(chaque="lun", fois=2), "a"),                       # the time is needed
            (dict(a="09:00", chaque="lun"), "jusqu_a"),              # an end
            (dict(a="09:00", chaque="lun", fois=2, jusqu_a="3h"), "jusqu_a"),
            (dict(dans="5m", chaque="lun", fois=2), "dans|a|le"),    # no "dans"
            (dict(le="09/10 14:00", chaque="lun", fois=2), "dans|a|le"),
            (dict(a="09:00", chaque="lun", toutes="20m", fois=2), "toutes"),
            (dict(a="09:00", chaque="foo", fois=2), "chaque"),
            (dict(dans="20m", toutes="20m", fois=2, jusqu_a="3h"), "jusqu_a"),
            (dict(dans="20m", toutes="20m"), "jusqu_a"),
            (dict(dans="20m", fois=3), "fois"),                      # fois without repetition
            (dict(dans="20m", toutes="20m", fois=0), "fois"),
            (dict(dans="20m", toutes="20m", fois=-2), "fois"),
            (dict(dans="20m", toutes="20m", fois="x"), "fois"),
            (dict(a="09:00", chaque="lun", jusqu_a="2h"), "jusqu_a"),  # end before the first
        ]
        for kw, att in cas:
            self.assertEqual(champ(R.planifier, NOW, **kw), att, kw)

    def test_fois_en_texte_accepte(self):
        # the command passes « 8 »: the server reads an integer
        p = R.planifier(NOW, dans="20m", toutes="20m", fois="3")
        self.assertEqual(R.max_count(p.premier, p.intervalle_s, p.fin), 3)

    def test_l_existant_ne_change_pas(self):
        p = R.planifier(NOW, dans="20m", toutes="20m", jusqu_a="3h")
        self.assertIsNone(p.jours)
        self.assertEqual(R.max_count(p.premier, p.intervalle_s, p.fin), 9)


class Suivante(unittest.TestCase):
    def setUp(self):
        self.p = R.planifier(NOW, a="09:00", chaque="lun,mer", fois=5)
        # Mon 12, Wed 14, Mon 19, Wed 21, Mon 26/10

    def suiv(self, apres):
        p = self.p
        return R.following(p.premier, p.intervalle_s, p.fin, apres, p.jours)

    def test_la_serie(self):
        self.assertEqual(self.p.fin, paris(2026, 10, 26, 9, 0))
        self.assertEqual(self.suiv(self.p.premier), paris(2026, 10, 14, 9, 0))
        self.assertEqual(self.suiv(paris(2026, 10, 14, 9, 0)), paris(2026, 10, 19, 9, 0))
        self.assertEqual(self.suiv(paris(2026, 10, 21, 9, 0)), paris(2026, 10, 26, 9, 0))

    def test_derniere(self):
        self.assertIsNone(self.suiv(paris(2026, 10, 26, 9, 0)))
        self.assertIsNone(self.suiv(paris(2026, 11, 20, 9, 0)))

    def test_avant_la_premiere(self):
        self.assertEqual(self.suiv(NOW), self.p.premier)

    def test_rattrapage_une_seule_occurrence(self):
        # service stopped from Monday 12 to Friday 16: the next is Monday 19
        self.assertEqual(self.suiv(paris(2026, 10, 16, 10, 0)), paris(2026, 10, 19, 9, 0))


class Lisible(unittest.TestCase):
    def test_cadence_chaque(self):
        p = R.planifier(NOW, a="09:00", chaque="lun", jusqu_a="30/11")
        self.assertEqual(R.cadence(p, NOW),
                         "every Monday at 09:00, from 12/10 09:00 to 30/11 23:59 "
                         "(at most 8 occurrences)")

    def test_cadence_chaque_une_occurrence(self):
        p = R.planifier(NOW, a="09:00", chaque="lun,jeu", fois=1)
        self.assertEqual(R.cadence(p, NOW),
                         "every Monday and Thursday at 09:00, from 12/10 09:00 to 12/10 09:00 "
                         "(at most 1 occurrence)")

    def test_cadence_inchangee_pour_toutes(self):
        p = R.planifier(NOW, dans="20m", toutes="20m", jusqu_a="3h")
        self.assertEqual(R.cadence(p, NOW),
                         "every 20 min, from 20:20 to 23:00 (at most 9 occurrences)")

    def test_apercu(self):
        p = R.planifier(NOW, a="09:00", chaque="lun", fois=3)
        a = R.preview(p, NOW)
        self.assertEqual(a["cadence"], R.cadence(p, NOW))
        self.assertEqual(a["premier"], "12/10 09:00")
        self.assertEqual(a["fin"], "26/10 09:00")
        self.assertEqual(a["nombre"], 3)
        self.assertEqual(a["resume"], "every Monday at 09:00, from 12/10 09:00 to 26/10 09:00 "
                                      "(at most 3 times)")

    def test_apercu_une_fois(self):
        a = R.preview(R.planifier(NOW, dans="30m"), NOW)
        self.assertEqual(a["nombre"], 1)
        self.assertEqual(a["resume"], "once, at 20:30")
        self.assertEqual(a["premier"], "20:30")

    def test_apercu_toutes(self):
        a = R.preview(R.planifier(NOW, dans="20m", toutes="20m", jusqu_a="3h"), NOW)
        self.assertEqual(a["nombre"], 9)
        self.assertEqual(a["resume"], "every 20 min, from 20:20 to 23:00 (at most 9 times)")


class Texte(unittest.TestCase):
    def test_une_ligne_comme_avant(self):
        self.assertEqual(R.validate_body("  regarder   le run "), "regarder le run")

    def test_un_preset_garde_ses_lignes(self):
        self.assertEqual(R.validate_body("Où ça en est ?\n\n\n\n- a  b\r\n- c  "),
                         "Où ça en est ?\n\n- a b\n- c")

    def test_plafond_donne_par_l_appelant(self):
        self.assertEqual(len(R.validate_body("x" * 5000, 32000)), 5000)
        self.assertEqual(champ(R.validate_body, "x" * 5001, 5000), "texte")
        self.assertEqual(champ(R.validate_body, " \n "), "texte")

    def test_plafond_par_defaut_est_celui_du_message(self):
        self.assertEqual(R.BODY_MAX, 32000)
        self.assertGreaterEqual(R.BODY_BASE_MAX, R.BODY_MAX)


LIGNE = {
    "numero": 2, "thread_id": 99, "texte": "t", "etat": "actif",
    "premier_a": "2026-10-12T07:00:00.000000Z", "intervalle_s": None,
    "jours": "1,3", "fin_a": "2026-10-26T08:00:00.000000Z",
    "prochain_a": "2026-10-12T07:00:00.000000Z", "fois": 0, "dernier_a": None,
    "dernier_livre_a": None, "pose_par_nom": "clara", "pose_par_machine": "sentinel",
    "pose_par_agent": 3, "pose_par_code": None, "pose_le": "2026-10-08T18:00:00.000000Z",
    "fin_raison": None, "fini_le": None,
}


class Vue(unittest.TestCase):
    def test_la_vue_porte_les_jours_et_le_compte(self):
        v = S.vue(LIGNE, set(), NOW)
        self.assertEqual(v["jours"], [1, 3])
        self.assertEqual(v["fois_max"], 5)
        self.assertTrue(v["cadence"].startswith("every Monday and Wednesday at 09:00"))

    def test_sans_jours(self):
        v = S.vue({**LIGNE, "jours": None, "intervalle_s": 1200,
                   "fin_a": "2026-10-12T09:00:00.000000Z"}, set(), NOW)
        self.assertIsNone(v["jours"])


class Modeles(unittest.TestCase):
    def test_pose_accepte_chaque_et_fois(self):
        b = route.SetBody(body="t", to="09:00", every="lun,mer", times=8)
        d = b.model_dump()
        self.assertEqual((d["every"], d["times"]), ("lun,mer", 8))
        self.assertIsNone(route.SetBody(body="t", **{"in": "5m"}).model_dump()["times"])

    def test_champ_inconnu_toujours_refuse(self):
        with self.assertRaises(ValidationError):
            route.SetBody(body="t", semaine="lun", **{"in": "5m"})

    def test_fois_est_un_entier_positif(self):
        for v in (0, -1, "x", 2.5):
            with self.assertRaises(ValidationError, msg=repr(v)):
                route.SetBody(body="t", every_interval="5m", times=v, **{"in": "5m"})

    def test_un_texte_de_preset_passe_le_modele(self):
        route.SetBody(body="x" * 32000, **{"in": "5m"})

    def test_l_apercu_n_a_pas_besoin_de_texte(self):
        b = route.PreviewBody(to="09:00", every="lun", times=3)
        self.assertEqual(b.model_dump()["every"], "lun")
        with self.assertRaises(ValidationError):
            route.PreviewBody(inconnu=1, **{"in": "5m"})

    def test_la_route_d_apercu_existe(self):
        r = next((x for x in route.router.routes
                  if x.path == "/api/v3/ui/threads/{thread_id}/wakeups/preview"
                  and "POST" in x.methods), None)
        self.assertIsNotNone(r)
        self.assertIn(r.status_code, (None, 200))
        self.assertEqual([p.field_info.annotation for p in r.dependant.body_params],
                         [route.PreviewBody])

    def test_champs_de_pose_et_d_apercu_se_recouvrent(self):
        self.assertEqual(set(route.SetBody.model_fields) - {"body"},
                         set(route.PreviewBody.model_fields) - {"body"})


class Schema(unittest.TestCase):
    def test_version_et_chaine(self):
        from sentinel_agora.v2.db import wakeups, schema
        self.assertEqual(schema.VERSION, 100)  # v75 follows v74, v76 follows v75, v77 follows v76, v78 follows v77, v79 follows v78, v80 follows v79; v81 (for whom); v85 (creator_absent, "without me"); v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)
        bloc = "".join(s + ";\n" for s in wakeups.SQL_V55)
        self.assertTrue(schema.full_sql_v55().endswith(bloc))
        self.assertTrue(schema.full_sql_v54().startswith(schema.full_sql_v53()))
        self.assertEqual(schema.full_sql_v55(), schema.full_sql_v54() + bloc)

    def test_la_table_reconstruite(self):
        from sentinel_agora.v2.db import wakeups
        table = " ".join(wakeups.SQL_V55[0].split())
        self.assertIn("jours", table)
        self.assertIn(f"CHECK (length(texte) BETWEEN 1 AND {R.BODY_BASE_MAX})", table)
        self.assertIn(f"intervalle_s >= {R.INTERVAL_MIN_S}", table)
        etats = ",".join(f"'{e}'" for e in R.STATES)
        self.assertIn(f"CHECK (etat IN ({etats}))", table)
        sql = " ".join(wakeups.SQL_V55)
        self.assertIn("INSERT INTO", sql)
        self.assertIn("DROP TABLE reveils", sql)
        self.assertIn("RENAME TO reveils", sql)
        self.assertIn("ix_reveils_echeance", sql)

    def test_le_texte_de_la_base_couvre_celui_du_message(self):
        self.assertGreaterEqual(R.BODY_BASE_MAX, 32000)


class Agents(unittest.TestCase):
    def cmd(self):
        g = json.loads(GRAMMAIRE.read_text(encoding="utf-8"))
        return next(x for x in g["commandes"] if x["nom"] == "reveil")

    def test_la_grammaire_porte_chaque_et_fois(self):
        opts = {o["nom"]: o for o in self.cmd()["opts"]}
        self.assertEqual(opts["chaque"]["drapeaux"], ["--chaque"])
        self.assertEqual(opts["chaque"]["type"], "texte")
        self.assertEqual(opts["fois"]["drapeaux"], ["--fois"])
        self.assertEqual(opts["fois"]["type"], "entier")

    def test_le_texte_suit_le_plafond_du_message(self):
        texte = next(a for a in self.cmd()["args"] if a["nom"] == "texte")
        self.assertEqual(texte.get("max"), 32000)

    def test_l_aide_dit_les_nouveautes(self):
        c = self.cmd()
        tout = json.dumps(c, ensure_ascii=False)
        for mot in ("--chaque", "--fois", "mon"):
            self.assertIn(mot, tout, mot)


if __name__ == "__main__":
    unittest.main()
