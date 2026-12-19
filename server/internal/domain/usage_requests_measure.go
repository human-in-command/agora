package domain

// RequestsMeasure says whether a session's tool reports its model calls. A tool that
// reports tokens without a request counter (its connector leaves the counter out) is
// NotReported: the usage screens read that as "not measured", never as zero calls.
type RequestsMeasure string

// The closed list of RequestsMeasure values.
const (
	// RequestsMeasured: the tool reports its model calls; zero means no call.
	RequestsMeasured RequestsMeasure = "measured"
	// RequestsNotReported: the tool never reported a call counter; the count says nothing.
	RequestsNotReported RequestsMeasure = "not_reported"
)

// RequestsMeasureOf reads the declaration the tool made through its reports: the
// session's request counter was received (reported) or never was.
func RequestsMeasureOf(reported bool) RequestsMeasure {
	if reported {
		return RequestsMeasured
	}
	return RequestsNotReported
}
