package domain

// Closed lists of the document objects: blocks and their remarks. Same rules as
// the messaging lists: untyped constants, X(s) for a stored value, Valid for input.

// RemarkAnchorState tells whether the passage a remark is anchored on still reads
// the same in its block (computed, never stored).
type RemarkAnchorState string

// AllRemarkAnchorStates returns every remark anchor state.
func AllRemarkAnchorStates() []RemarkAnchorState {
	return []RemarkAnchorState{AnchorStateIntact, AnchorStateFound, AnchorStateModified}
}

// Valid reports whether s is one of the closed list.
func (s RemarkAnchorState) Valid() bool { return inList(s, AllRemarkAnchorStates()) }

// BlockVersionOperation is the change a block version records
// (block_versions.operation).
type BlockVersionOperation string

// Block version operations.
const (
	BlockVersionAdd     = "add"
	BlockVersionEdit    = "edit"
	BlockVersionMove    = "move"
	BlockVersionArchive = "archive"
	BlockVersionStatus  = "status"
	BlockVersionRestore = "restore"
)

// AllBlockVersionOperations returns every block version operation.
func AllBlockVersionOperations() []BlockVersionOperation {
	return []BlockVersionOperation{
		BlockVersionAdd, BlockVersionEdit, BlockVersionMove,
		BlockVersionArchive, BlockVersionStatus, BlockVersionRestore,
	}
}

// Valid reports whether o is one of the closed list.
func (o BlockVersionOperation) Valid() bool { return inList(o, AllBlockVersionOperations()) }

// HumanSecretState is the lifecycle state of an Agent-to-Human secret.
type HumanSecretState string

// Human secret lifecycle states.
const (
	HumanSecretStateAvailable = "available"
	HumanSecretStateConsumed  = "consumed"
	HumanSecretStateDestroyed = "destroyed"
	HumanSecretStateExpired   = "expired"
)

// AllHumanSecretStates returns every human secret lifecycle state.
func AllHumanSecretStates() []HumanSecretState {
	return []HumanSecretState{
		HumanSecretStateAvailable,
		HumanSecretStateConsumed,
		HumanSecretStateDestroyed,
		HumanSecretStateExpired,
	}
}

// Valid reports whether s is one of the closed list.
func (s HumanSecretState) Valid() bool { return inList(s, AllHumanSecretStates()) }

// GatewayPermission is the capability mode of a guest gateway.
type GatewayPermission string

// AllGatewayPermissions returns every gateway permission mode.
func AllGatewayPermissions() []GatewayPermission {
	return []GatewayPermission{
		GatewayPermissionReadWrite,
		GatewayPermissionReadOnly,
		GatewayPermissionWriteOnly,
		GatewayPermissionReadAsk,
	}
}

// Valid reports whether p is one of the closed list.
func (p GatewayPermission) Valid() bool { return inList(p, AllGatewayPermissions()) }

// GatewayHistoryScope describes whether prior thread history is visible through
// a guest gateway.
type GatewayHistoryScope string

// Gateway history scopes.
const (
	GatewayHistoryScopeAll           = "all"
	GatewayHistoryScopeSinceCreation = "since_creation"
)

// AllGatewayHistoryScopes returns every gateway history scope.
func AllGatewayHistoryScopes() []GatewayHistoryScope {
	return []GatewayHistoryScope{GatewayHistoryScopeAll, GatewayHistoryScopeSinceCreation}
}

// Valid reports whether s is one of the closed list.
func (s GatewayHistoryScope) Valid() bool { return inList(s, AllGatewayHistoryScopes()) }

// GatewayProposalAction is the action requested by a gateway proposal
// (gateway_proposals.action).
type GatewayProposalAction string

// AllGatewayProposalActions returns every gateway proposal action.
func AllGatewayProposalActions() []GatewayProposalAction {
	return []GatewayProposalAction{
		GatewayProposalActionCreate,
		GatewayProposalActionRearm,
		GatewayProposalActionExtend,
		GatewayProposalActionRevoke,
	}
}

// Valid reports whether a is one of the closed list.
func (a GatewayProposalAction) Valid() bool { return inList(a, AllGatewayProposalActions()) }

// GatewayProposalWireState is the wire state of a gateway proposal response:
// a stored "pending" proposal is emitted as "pending_approval".
type GatewayProposalWireState string

// Gateway proposal wire states.
const (
	GatewayProposalWirePending  = "pending_approval"
	GatewayProposalWireApproved = "approved"
	GatewayProposalWireRejected = "rejected"
)

// AllGatewayProposalWireStates returns every gateway proposal wire state.
func AllGatewayProposalWireStates() []GatewayProposalWireState {
	return []GatewayProposalWireState{
		GatewayProposalWirePending,
		GatewayProposalWireApproved,
		GatewayProposalWireRejected,
	}
}

// Valid reports whether s is one of the closed list.
func (s GatewayProposalWireState) Valid() bool { return inList(s, AllGatewayProposalWireStates()) }
