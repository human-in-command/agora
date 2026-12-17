package connector

import (
	"fmt"

	"agora/connector/internal/pyjson"
)

// rejectedByOwner: the result of an action the owner's decision refuses. The
// decision code lets the interface write its own sentence (#971); the detail
// says the tool, the gesture and who can do it for any reader that only has
// the text.
func rejectedByOwner(tool string) *pyjson.Object {
	return pyjson.O("status", "rejected",
		"detail", fmt.Sprintf("tool %s excluded by its owner on this machine: only the owner can include it again in Odea's Machines view (Use)", tool),
		"reason_code", IsExcluded)
}
