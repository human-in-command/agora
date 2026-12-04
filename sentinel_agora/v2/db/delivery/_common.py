"""The only helper shared by several files of this package: the SQL filter "this
delivery entry is mine" (whole agent, or this precise session), used by
`boite.py` (`inbox_ariane`, `pending_count`) and by `ariane.py` (`ariane_page`,
which reads by polling).
"""

BREADCRUMBS_MINE = "b.to_agent = ? AND (b.to_session IS NULL OR b.to_session = ?)"
