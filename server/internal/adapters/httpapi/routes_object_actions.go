package httpapi

// registerObjectActionRoutes wires the object actions of the CLI and of the
// interface: enrollment, caller identity, request detail, breadcrumbs, machine
// browse, and thread, message, review block and attachment management.
func (rt *Router) registerObjectActionRoutes() {
	// Enrollment installation code verification, exchange, and connector self-revocation.
	rt.mux.HandleFunc("POST /api/v3/enroll/installation", rt.handleEnrollInstallation)
	rt.mux.HandleFunc("POST /api/v3/enroll/installation/verify", rt.handleVerifyEnrollInstallation)
	rt.mux.HandleFunc("POST /api/v3/connector/revoke", rt.handleConnectorRevoke)

	// Caller identity and single request detail.
	rt.mux.HandleFunc("GET /api/v3/me", rt.handleGetMe)
	rt.mux.HandleFunc("GET /api/v3/requests/{message_id}", rt.handleGetRequest)
	rt.mux.HandleFunc("GET /api/v3/ui/requests/{message_id}", rt.handleGetRequest)

	// Breadcrumbs listing.
	rt.mux.HandleFunc("GET /api/v3/breadcrumbs", rt.handleListBreadcrumbs)

	// Remote machine folder browser.
	rt.mux.HandleFunc("POST /api/v3/ui/machines/browse", rt.handleUIMachinesBrowse)

	// Thread management (CLI + UI mirrors).
	for _, prefix := range []string{"/api/v3/threads", "/api/v3/ui/threads"} {
		rt.mux.HandleFunc("PATCH "+prefix+"/{thread_id}", rt.handleRenameThread)
		rt.mux.HandleFunc("PUT "+prefix+"/{thread_id}/goal", rt.handleSetThreadGoal)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/goal", rt.handleSetThreadGoal)
		rt.mux.HandleFunc("PATCH "+prefix+"/{thread_id}/goal", rt.handleSetThreadGoal)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/goal/confirm", rt.handleConfirmThreadGoal)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/decisions", rt.handleCreateDecision)

		// Message soft-delete / hide / unhide.
		rt.mux.HandleFunc("DELETE "+prefix+"/{thread_id}/messages/{message_id}", rt.handleDeleteOrHideMessage)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/messages/{message_id}/hide", rt.handleHideMessage)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/messages/{message_id}/unhide", rt.handleUnhideMessage)

		// Review deck block read and edit.
		rt.mux.HandleFunc("GET "+prefix+"/{thread_id}/blocks/{block_id}", rt.handleGetBlock)
		rt.mux.HandleFunc("PATCH "+prefix+"/{thread_id}/blocks/{block_id}", rt.handlePatchBlock)

		// Attachment archive and restore.
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/attachments/{attachment_id}/archive", rt.handleArchiveAttachment)
		rt.mux.HandleFunc("POST "+prefix+"/{thread_id}/attachments/{attachment_id}/restore", rt.handleRestoreAttachment)
	}

	// Thread access (UI route is already registered in registerUIActionRoutes).
	rt.mux.HandleFunc("PUT /api/v3/threads/{thread_id}/access", rt.handleSetThreadAccess)
}
