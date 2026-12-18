package apiv3

import "strings"

// RefusalCode is a stable, machine-readable API v3 error code.
// Values are lowercase snake_case strings aligned with the v3 compatibility
// dictionary.
type RefusalCode string

// Core HTTP, authentication, authorization, and validation refusal codes.
const (
	CodeInternalError          RefusalCode = "internal_error"
	CodeHTTPError              RefusalCode = "http_error"
	CodeNotFound               RefusalCode = "not_found"
	CodeMethodNotAllowed       RefusalCode = "method_not_allowed"
	CodeUnsupportedContentType RefusalCode = "unsupported_content_type"
	CodeHTTPSRequired          RefusalCode = "https_required"
	CodeTooManyRequests        RefusalCode = "too_many_requests"
	CodeLocked                 RefusalCode = "locked"
	CodeExpired                RefusalCode = "expired"
	CodeStaleVersion           RefusalCode = "stale_version"
	CodeRollback               RefusalCode = "rollback"

	// Validation & input bounds.
	CodeInvalidField    RefusalCode = "invalid_field"
	CodeInvalidFields   RefusalCode = "invalid_fields"
	CodeInvalidSince    RefusalCode = "invalid_since"
	CodeAfterOutOfRange RefusalCode = "after_out_of_range"
	CodeLineTooLong     RefusalCode = "line_too_long"
	CodeInputChanged    RefusalCode = "input_changed"
	CodeInputTruncated  RefusalCode = "input_truncated"
	CodeReasonRequired  RefusalCode = "reason_required"
	// An agent's spawn names no level, tool, model nor effort / imposes a tool, model or effort.
	CodeLevelRequired        RefusalCode = "level_required"
	CodeChoiceReasonRequired RefusalCode = "choice_reason_required"
	CodeResultRequired       RefusalCode = "result_required"
	CodeTargetRequired       RefusalCode = "target_required"
	CodeAmbiguousTarget      RefusalCode = "ambiguous_target"

	// Authentication, tokens, codes, and passkeys.
	CodeAccessDenied            RefusalCode = "access_denied"
	CodeGatewayPermissionDenied RefusalCode = "gateway_permission_denied"
	CodeMissingToken            RefusalCode = "missing_token"
	CodeUnknownToken            RefusalCode = "unknown_token"
	CodeTokenRevoked            RefusalCode = "token_revoked"
	CodeExpiredToken            RefusalCode = "expired_token"
	CodeInvalidGrant            RefusalCode = "invalid_grant"
	CodeAuthorizationPend       RefusalCode = "authorization_pending"
	CodeSlowDown                RefusalCode = "slow_down"
	CodeWrongCode               RefusalCode = "wrong_code"
	CodeWrongInterfaceCode      RefusalCode = "wrong_interface_code"
	CodeCodeExpired             RefusalCode = "code_expired"
	CodeCodeUsed                RefusalCode = "code_used"
	CodeCodeNotSet              RefusalCode = "code_not_set"
	CodeCodeTooShort            RefusalCode = "code_too_short"
	CodeMalformedCode           RefusalCode = "malformed_code"
	CodeUnreadableCode          RefusalCode = "unreadable_code"
	CodeUnknownCode             RefusalCode = "unknown_code"
	CodeCodesExhausted          RefusalCode = "codes_exhausted"
	CodeTooManyCodes            RefusalCode = "too_many_codes"
	CodeInterfaceLocked         RefusalCode = "interface_locked"
	CodeInterfaceOnly           RefusalCode = "interface_only"
	CodeInterfaceHeaderMiss     RefusalCode = "interface_header_missing"
	CodeUIOnly                  RefusalCode = "ui_only"
	CodeConnectorOnly           RefusalCode = "connector_only"
	CodeCollectorOnly           RefusalCode = "collector_only"
	CodeSessionsOnly            RefusalCode = "sessions_only"
	CodeHumanOnly               RefusalCode = "human_only"
	CodeOperatorOutsideLAN      RefusalCode = "operator_outside_lan"
	CodeSetupAlreadyDone        RefusalCode = "setup_already_done"
	CodePasskeyAlreadySet       RefusalCode = "passkey_already_set"
	CodePasskeyUnavailable      RefusalCode = "passkey_unavailable"
	CodePasskeyRejected         RefusalCode = "passkey_rejected"
	CodeCeremonyExpired         RefusalCode = "ceremony_expired"
	CodeLastAuthFactor          RefusalCode = "last_auth_factor"

	// Identities, roles, organizations, teams, and invitations.
	CodeNotPlatformAdmin     RefusalCode = "not_platform_admin"
	CodeNotOrganizationAdmin RefusalCode = "not_organization_admin"
	CodeNotOperator          RefusalCode = "not_operator"
	CodeNotOwner             RefusalCode = "not_owner"
	CodeNotMember            RefusalCode = "not_member"
	CodeNotAgent             RefusalCode = "not_agent"
	CodeUnknownOrganization  RefusalCode = "unknown_organization"
	CodeOtherOrganization    RefusalCode = "other_organization"
	CodeOrganizationSuspend  RefusalCode = "organization_suspended"
	CodeUnknownTeam          RefusalCode = "unknown_team"
	CodeTeamNotEmpty         RefusalCode = "team_not_empty"
	CodeTeamAccess           RefusalCode = "team_access"
	CodeOutOfScope           RefusalCode = "out_of_scope"
	CodeUnknownAgent         RefusalCode = "unknown_agent"
	CodeAmbiguousAgent       RefusalCode = "ambiguous_agent"
	CodeForeignAgent         RefusalCode = "foreign_agent"
	CodeIncompleteIdentity   RefusalCode = "incomplete_identity"
	CodeUnreadableAddress    RefusalCode = "unreadable_address"
	CodeNoVersion            RefusalCode = "no_version"
	CodeUnknownBinary        RefusalCode = "unknown_binary"
	CodeCorruptBinary        RefusalCode = "corrupt_binary"
	CodeInvalidManifest      RefusalCode = "invalid_manifest"
	CodeAddressTaken         RefusalCode = "address_taken"
	CodeIdentifierRequired   RefusalCode = "identifier_required"
	CodeIdentifierTaken      RefusalCode = "identifier_taken"
	CodeDisplayNameTaken     RefusalCode = "display_name_taken"
	CodeNameTaken            RefusalCode = "name_taken"
	CodeNameTakenOnMachine   RefusalCode = "name_taken_on_machine"
	CodeRoleTaken            RefusalCode = "role_taken"
	CodeRoleTooHigh          RefusalCode = "role_too_high"
	CodeLastAdmin            RefusalCode = "last_admin"
	CodeLastOwner            RefusalCode = "last_owner"
	CodeAlreadyMember        RefusalCode = "already_member"
	CodeInvitationPending    RefusalCode = "invitation_pending"
	CodeInvitationUsed       RefusalCode = "invitation_used"
	CodeInvitationExpired    RefusalCode = "invitation_expired"
	CodeInvitationRevoked    RefusalCode = "invitation_revoked"
	CodeUnknownInvitation    RefusalCode = "unknown_invitation"
	CodeAccountDisabled      RefusalCode = "account_disabled"
	CodeUnknownAccount       RefusalCode = "unknown_account"
	CodeInvalidAccount       RefusalCode = "invalid_account"

	// Threads, participants, messages, pre-flight, and mandates.
	CodeThreadClosed            RefusalCode = "thread_closed"
	CodeThreadArchived          RefusalCode = "thread_archived"
	CodeThreadInviteOnly        RefusalCode = "thread_invite_only"
	CodeThreadNotOperable       RefusalCode = "thread_not_operable"
	CodePersonalThread          RefusalCode = "personal_thread"
	CodeAlreadyOpen             RefusalCode = "already_open"
	CodeAlreadyClosed           RefusalCode = "already_closed"
	CodeAlreadyParticipant      RefusalCode = "already_participant"
	CodeNotParticipant          RefusalCode = "not_participant"
	CodeNotAParticipant         RefusalCode = "not_a_participant"
	CodeNotEnoughParticipants   RefusalCode = "not_enough_participants"
	CodeLastParticipant         RefusalCode = "last_participant"
	CodeNotCreator              RefusalCode = "not_creator"
	CodeNotAuthor               RefusalCode = "not_author"
	CodeNotMandateHolder        RefusalCode = "not_mandate_holder"
	CodeNotCreatorNorMandate    RefusalCode = "not_creator_nor_mandate_holder"
	CodeCreatorNotRemovable     RefusalCode = "creator_not_removable"
	CodeHumanNotRemovable       RefusalCode = "human_not_removable"
	CodeOperatorNotRemovable    RefusalCode = "operator_not_removable"
	CodeHumanRequired           RefusalCode = "human_required"
	CodeHumanNotParticipant     RefusalCode = "human_not_participant"
	CodeAmbiguousHuman          RefusalCode = "ambiguous_human"
	CodeBroadcastRemoved        RefusalCode = "broadcast_removed"
	CodeMessageErased           RefusalCode = "message_erased"
	CodeOwnMessage              RefusalCode = "own_message"
	CodeUnknownReplyTo          RefusalCode = "unknown_reply_to"
	CodeNotReceived             RefusalCode = "not_received"
	CodePendingRequests         RefusalCode = "pending_requests"
	CodeLaunchChainRunning      RefusalCode = "launch_chain_running"
	CodeNoChainCandidate        RefusalCode = "no_chain_candidate"
	CodeConfirmationRequired    RefusalCode = "confirmation_required"
	CodeSelfContainedConfirmReq RefusalCode = "self_contained_confirmation_required"
	CodeMandateFixed            RefusalCode = "mandate_fixed"
	CodeMandateChanged          RefusalCode = "mandate_changed"
	CodeMandateStillHeld        RefusalCode = "mandate_still_held"
	CodeMandateWithoutParticip  RefusalCode = "mandate_without_participation"
	CodeFixedMandateNoHolder    RefusalCode = "fixed_mandate_without_holder"
	CodeQuestionAlreadyOpen     RefusalCode = "question_already_open"
	CodeEmptyAnswer             RefusalCode = "empty_answer"
	CodeAlreadyDecided          RefusalCode = "already_decided"
	CodeAlreadyDone             RefusalCode = "already_done"
	CodeAlreadyTaken            RefusalCode = "already_taken"
	CodeAlreadyWithdrawn        RefusalCode = "already_withdrawn"
	CodeAlreadyRemoved          RefusalCode = "already_removed"
	CodeAlreadyRevoked          RefusalCode = "already_revoked"
	CodeAlreadyResolved         RefusalCode = "already_resolved"
	CodeNotTaken                RefusalCode = "not_taken"
	CodeNotTaker                RefusalCode = "not_taker"
	CodeNoRecipient             RefusalCode = "no_recipient"
	CodeRecipientRequired       RefusalCode = "recipient_required"
	CodeRecipientNotParticipant RefusalCode = "recipient_not_participant"
	CodeRecipientWithoutAccess  RefusalCode = "recipient_without_access"
	CodeSelfTarget              RefusalCode = "self_target"

	// Sessions, machines, handoffs, wakeups, and repositories.
	CodeSessionRequired  RefusalCode = "session_required"
	CodeMissingSession   RefusalCode = "missing_session"
	CodeUnknownSession   RefusalCode = "unknown_session"
	CodeSessionAmbiguous RefusalCode = "session_ambiguous"
	CodeSessionClosed    RefusalCode = "session_closed"
	CodeSessionEnded     RefusalCode = "session_ended"
	// CodeSessionWaking answers a gesture aimed at a sleeping session that a
	// wake-up has already claimed: it is not "already ended", it is coming back.
	CodeSessionWaking           RefusalCode = "session_waking"
	CodeForeignSession          RefusalCode = "foreign_session"
	CodeOtherSession            RefusalCode = "other_session"
	CodeTooManySessions         RefusalCode = "too_many_sessions"
	CodeMachineRequired         RefusalCode = "machine_required"
	CodeMachineExists           RefusalCode = "machine_exists"
	CodeMachineActive           RefusalCode = "machine_active"
	CodeMachineRetired          RefusalCode = "machine_retired"
	CodeMachineDiffers          RefusalCode = "machine_differs"
	CodeMachineMismatch         RefusalCode = "machine_mismatch"
	CodeInvalidMachine          RefusalCode = "invalid_machine"
	CodeOtherMachine            RefusalCode = "other_machine"
	CodeNoMachine               RefusalCode = "no_machine"
	CodeConnectorSlow           RefusalCode = "connector_slow"
	CodeActionsDisabled         RefusalCode = "actions_disabled"
	CodeHandoffInProgress       RefusalCode = "handoff_in_progress"
	CodeNoHandoff               RefusalCode = "no_handoff"
	CodeEmptyHandoffNote        RefusalCode = "empty_handoff_note"
	CodeWakeFinished            RefusalCode = "wake_finished"
	CodeRepositoryExists        RefusalCode = "repository_exists"
	CodeRepositoryNotAllowed    RefusalCode = "repository_not_allowed"
	CodeRepositoryNeedsApproval RefusalCode = "repository_needs_approval"
	CodeRepositoryNotApproved   RefusalCode = "repository_not_approved"
	CodeNotRepositorySession    RefusalCode = "not_repository_session"
	CodeSheetPreflightFailed    RefusalCode = "sheet_preflight_failed"

	// Spaces.
	CodeSpaceIsDefault RefusalCode = "space_is_default"
	CodeSpaceInUse     RefusalCode = "space_in_use"
	CodeSpaceKeyTaken  RefusalCode = "space_key_taken"

	// Documents, decks, and attachments.
	CodeDocumentArchived            RefusalCode = "document_archived"
	CodeDocumentAttachment          RefusalCode = "document_attachment"
	CodeBlockArchived               RefusalCode = "block_archived"
	CodeBlockDecided                RefusalCode = "block_decided"
	CodeSectionTooLong              RefusalCode = "section_too_long"
	CodeReviewStarted               RefusalCode = "review_started"
	CodeEmptyRound                  RefusalCode = "empty_round"
	CodeInvalidChoices              RefusalCode = "invalid_choices"
	CodeNotSameAccount              RefusalCode = "not_same_account"
	CodeCannotDetachOrigin          RefusalCode = "cannot_detach_origin"
	CodeCannotArchiveAttached       RefusalCode = "cannot_archive_attached"
	CodeDeckReadOnly                RefusalCode = "deck_readonly"
	CodeOriginHasGuest              RefusalCode = "origin_has_guest"
	CodeGuestThreadHumanOnly        RefusalCode = "guest_thread_human_only"
	CodeClosedOriginAttachForbidden RefusalCode = "closed_origin_attach_forbidden"
	CodeAlreadyOrigin               RefusalCode = "already_origin"
	CodeAgentsDocInHumanThread      RefusalCode = "agents_doc_in_human_thread"
	CodeFileNotAttachable           RefusalCode = "file_not_attachable"
	CodeAttachmentMissing           RefusalCode = "attachment_missing"
	CodeAttachmentWithdrawn         RefusalCode = "attachment_withdrawn"
	CodeAttachmentTooLarge          RefusalCode = "attachment_too_large"
	CodeEmptyAttachment             RefusalCode = "empty_attachment"
	CodeThumbnailUnavailable        RefusalCode = "thumbnail_unavailable"
	CodeEmptySecret                 RefusalCode = "empty_secret"
	CodeSecretConsumed              RefusalCode = "secret_consumed"
	CodeSecretExpired               RefusalCode = "secret_expired"

	// Tool inventory decisions of the human owner: why a launch cannot use a
	// tool the owner controls. The code owns the reason; the tool and the
	// machine travel as data; the interface writes the sentence.
	CodeToolToConfirm RefusalCode = "tool_to_confirm"
	CodeToolExcluded  RefusalCode = "tool_excluded"

	// A first thread asked to start in the starter folder, on a machine whose connector
	// cannot prepare it (too old, or without git): the tool and the machine travel as
	// data; the interface writes the sentence.
	CodeStarterUnavailable RefusalCode = "starter_unavailable"

	// A spawn that asks for no model, on a tool that knows none it may run.
	CodeNoUsableModel RefusalCode = "no_usable_model"

	// A spawn aimed at a subscription with no credit left (#912): the
	// interface writes its sentence from the structured details.
	CodeAccountExhausted RefusalCode = "account_exhausted"
)

// NormalizeLaunchReasonCode returns the canonical code of a launch refusal the
// interface translates (trimmed, lowercase), or "" when raw is none of them.
func NormalizeLaunchReasonCode(raw string) RefusalCode {
	switch RefusalCode(strings.ToLower(strings.TrimSpace(raw))) {
	case CodeToolToConfirm:
		return CodeToolToConfirm
	case CodeToolExcluded:
		return CodeToolExcluded
	case CodeStarterUnavailable:
		return CodeStarterUnavailable
	case CodeNoUsableModel:
		return CodeNoUsableModel
	case CodeRepositoryNeedsApproval:
		return CodeRepositoryNeedsApproval
	case CodeRepositoryNotApproved:
		return CodeRepositoryNotApproved
	case CodeAccountExhausted:
		return CodeAccountExhausted
	}
	return ""
}
