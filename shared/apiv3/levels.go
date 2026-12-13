package apiv3

// LevelGuide describes each launch level, in one line. It is the single source of the
// levels of `agora spawn --level`: the server quotes it in the refusal asking an agent for
// a level, and the connector's help (connector/grammaire.json) must carry the same text
// (checked by a connector test).
const LevelGuide = "basic: monitoring, triage, simple checks, fixing an identified bug, implementing a clear and bounded spec (1–3 files), docs, targeted tests, read-only audits; " +
	"standard: well-scoped work, writing or execution from clear instructions; " +
	"advanced: steering, design, UX/UI, demanding creation, complex problems; " +
	"expert: critical decisions, very hard problems; " +
	"max: out-of-category, never chosen by Agora: only on the human's explicit request (an agent cites that message with --approved-by)"
