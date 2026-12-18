package httpapi

// registerUIMessagingRoutes registers the posting and answering routes of the web interface.
func (rt *Router) registerUIMessagingRoutes() {
	rt.mux.HandleFunc("POST /api/v3/ui/message", rt.handleUIPostMessage)
	rt.mux.HandleFunc("POST /api/v3/ui/answer", rt.handleUIAnswerQuestion)
	rt.mux.HandleFunc("POST /api/v3/ui/remind", rt.handleUIRemindQuestion)
}
