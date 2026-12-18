package domain

// IsNewLoginAddress reports whether a successful sign-in comes from an
// address the account has never used before, when the account already has a
// sign-in history. The first successful sign-in ever is the baseline that
// establishes the known addresses: it is never "new" (#1039).
func IsNewLoginAddress(hasPriorSuccessful bool, addressSeenBefore bool) bool {
	return hasPriorSuccessful && !addressSeenBefore
}
