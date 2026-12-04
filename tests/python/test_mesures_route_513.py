"""The format of the measurements route follows the domain: a field known to the domain but
absent from `MesureIn` gets the whole batch rejected (422, `extra="forbid"`): mesure_du once,
raisonnement another time.
"""
import unittest

from sentinel_agora.v2.domain import metrics as dm
from sentinel_agora.v2.compat import routes as v3
from sentinel_agora.v2.routes.machines import METRICS, MetricIn


class MesureInSuitLeDomaine(unittest.TestCase):
    def test_raisonnement_accepte(self):
        m = MetricIn(model="m", reasoning="high")
        self.assertEqual(m.reasoning, "high")

    def test_tous_les_champs_du_domaine(self):
        champs = set(dm.Metric.__dataclass_fields__) if hasattr(dm, "Metric") else set()
        # The domain still speaks the stored names: each goes through the route's rule.
        shape = v3.rule("PUT", METRICS).request.fields["sessions"][1].item.fields["mesures"][1]
        manquants = {c for c in champs
                     if shape.fields.get(c, (c,))[0] not in MetricIn.model_fields}
        self.assertEqual(manquants, set())


if __name__ == "__main__":
    unittest.main()
