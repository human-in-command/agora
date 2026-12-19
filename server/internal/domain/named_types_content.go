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
