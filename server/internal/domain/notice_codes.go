package domain

// NoticeCode is the closed list of the notices the server decides about a session, a
// candidate or a capability. The server sends the code; the screen writes the sentence
// in the language of the person, so rewording a sentence never breaks its translation.
type NoticeCode string

const (
	// NoticeNoPushDeliverer: a live session that no connector delivers to.
	NoticeNoPushDeliverer NoticeCode = "no_push_deliverer"
	// NoticeNoOpenOrSpawn: an agent with no open session that cannot be launched on its host.
	NoticeNoOpenOrSpawn NoticeCode = "no_open_or_spawn"
	// NoticeNoActiveConnector: a capability nobody declared because no connector is active.
	NoticeNoActiveConnector NoticeCode = "no_active_connector"
	// NoticeNoConnectorHost: a machine capability of a host without a connector.
	NoticeNoConnectorHost NoticeCode = "no_connector_host"
	// NoticeNoMachineReadsAccount: no enrolled machine reads the account's quotas.
	NoticeNoMachineReadsAccount NoticeCode = "no_machine_reads_account"
	// NoticeSessionEnded: a capability of a session that has ended.
	NoticeSessionEnded NoticeCode = "session_ended"
	// NoticeNotDeclared: a capability the connector did not declare.
	NoticeNotDeclared NoticeCode = "not_declared"
	// NoticeNoAccountAttached: an account capability of a session with no account.
	NoticeNoAccountAttached NoticeCode = "no_account_attached"
	// NoticeToolToConfirm: the owner has not accepted the detected tool yet.
	NoticeToolToConfirm NoticeCode = "tool_to_confirm"
	// NoticeToolExcluded: the owner has excluded the tool.
	NoticeToolExcluded NoticeCode = "tool_excluded"
)

// NoticeCodeFromConnectorReason returns the code a connector sent as the whole reason of
// an absent capability (the tool decisions), or "" for any other text.
func NoticeCodeFromConnectorReason(reason string) NoticeCode {
	switch NoticeCode(reason) {
	case NoticeToolToConfirm:
		return NoticeToolToConfirm
	case NoticeToolExcluded:
		return NoticeToolExcluded
	default:
		return ""
	}
}

// AllNoticeCodes is the closed list of notice codes, in declaration order. The screens
// write one sentence for each (`NOTICE_CODES` in `web/js/i18n-pure.js`, pinned by a front test).
func AllNoticeCodes() []NoticeCode {
	return []NoticeCode{
		NoticeNoPushDeliverer, NoticeNoOpenOrSpawn, NoticeNoActiveConnector, NoticeNoConnectorHost,
		NoticeNoMachineReadsAccount, NoticeSessionEnded, NoticeNotDeclared, NoticeNoAccountAttached,
		NoticeToolToConfirm, NoticeToolExcluded,
	}
}
