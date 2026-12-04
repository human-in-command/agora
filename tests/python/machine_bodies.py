"""Bodies written in the old spelling, as a connector sends them, translated by the route rules
the way the adapter hands them to the routes of the new contract.
"""

from sentinel_agora.v2.compat import routes as v3
from sentinel_agora.v2.routes import machines


def host_body(body):
    """The body of `PUT /v2/poste/installations`."""
    return v3.rule("PUT", machines.INSTALLATIONS).request.to_new(body)


def installation(body):
    """One installation of that body, through the route's model."""
    return machines.InstallationIn(**host_body({"installations": [body]})["installations"][0])


def launch_body(body):
    """The body of `POST /v2/threads/{id}/sessions`."""
    return v3.rule("POST", machines.LAUNCH).request.to_new(body)
