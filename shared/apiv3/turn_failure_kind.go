package apiv3

import (
	"fmt"
	"strings"
)

// TurnFailureKind classifies a failed turn. The connector derives it once from
// the tool's error and sends it with the turn-failure report; the server
// validates it against this closed list and never re-classifies the text.
type TurnFailureKind string

const (
	TurnFailureOther     TurnFailureKind = "other"
	TurnFailureModelGone TurnFailureKind = "model_gone" // the provider withdrew the model: no retry
	TurnFailureSignIn    TurnFailureKind = "sign_in"    // the tool must be signed in again
	TurnFailureQuota     TurnFailureKind = "quota"      // quota / credit exhausted
	TurnFailureNetwork   TurnFailureKind = "network"    // timeout, connection, DNS
)

// ParseTurnFailureKind validates raw against the closed list. An empty raw
// (an older connector sends none) is "other"; an unknown non-empty value is a
// connector bug and is refused.
func ParseTurnFailureKind(raw string) (TurnFailureKind, error) {
	switch k := TurnFailureKind(strings.ToLower(strings.TrimSpace(raw))); k {
	case "":
		return TurnFailureOther, nil
	case TurnFailureOther, TurnFailureModelGone, TurnFailureSignIn, TurnFailureQuota, TurnFailureNetwork:
		return k, nil
	default:
		return "", fmt.Errorf("unknown turn failure kind %q (closed list: other, model_gone, sign_in, quota, network)", raw)
	}
}
