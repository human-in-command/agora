package domain

// Reasons a connected machine offers no launch (#1039): the machine is
// reachable, so saying "no machine connected" would be false — the line
// names the machine and what it still lacks instead.
const (
	LaunchBlockerConnectedNoAgent = "connected_no_agent"
	LaunchBlockerConnectedNoTool  = "connected_no_accepted_tool"
)

// LaunchMachineBlocker returns why a machine cannot launch anything, or ""
// when it can (hasOffer) or the blocker is not a connected machine at all
// (offline: nothing true to say beyond absence). installations counts the
// machine's declared tools, accepted or still awaiting the owner's decision.
func LaunchMachineBlocker(alive bool, installations int, hasOffer bool) string {
	if hasOffer || !alive {
		return ""
	}
	if installations <= 0 {
		return LaunchBlockerConnectedNoAgent
	}
	return LaunchBlockerConnectedNoTool
}
