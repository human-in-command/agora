package domain

import "strings"

// AccountPosition says when Agora takes a subscription on its own: first, after the first
// ones are exhausted, or only when a person or an agent names its tool or model. It never
// opens what a mark (ZDR, supervised) or a suspension closes.
type AccountPosition string

const (
	PositionFirst AccountPosition = "first"
	PositionAfter AccountPosition = "after"
	PositionNamed AccountPosition = "named"
)

// ParseAccountPosition reads a position; false when it is not one.
func ParseAccountPosition(raw string) (AccountPosition, bool) {
	switch p := AccountPosition(raw); p {
	case PositionFirst, PositionAfter, PositionNamed:
		return p, true
	}
	return "", false
}

// order sorts positions: the lower, the earlier taken. No position said: first.
func (p AccountPosition) order() int {
	switch p {
	case PositionNamed:
		return 2
	case PositionAfter:
		return 1
	}
	return 0
}

// ProviderPositions gives the position of each provider. It holds per provider, like a
// suspension; accounts that would differ follow the most reserved one.
func ProviderPositions(accounts []ToolAccount) map[string]AccountPosition {
	out := make(map[string]AccountPosition)
	for _, acc := range accounts {
		prov := strings.ToLower(strings.TrimSpace(acc.Provider))
		if acc.Position.order() > out[prov].order() {
			out[prov] = acc.Position
		}
	}
	return out
}

// ComparePositions is negative when left is taken before right.
func (a Arbiter) ComparePositions(left, right string) int {
	return a.Positions[left].order() - a.Positions[right].order()
}
