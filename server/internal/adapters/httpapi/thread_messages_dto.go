package httpapi

// messageItemResponse is one message of a page of messages on the wire. Fields
// follow the sorted JSON names, the order the former map encoder used. The
// fields marked omitempty are absent unless the message has them.
type messageItemResponse struct {
	Attachment       *messageAttachmentResponse `json:"attachment,omitempty"`
	Author           *agentIdentityResponse     `json:"author"`
	Carrier          bool                       `json:"carrier"`
	Content          string                     `json:"content"`
	CreatedAt        string                     `json:"created_at"`
	Deleted          bool                       `json:"deleted"`
	DeletedAt        *string                    `json:"deleted_at"`
	DeletedBy        *string                    `json:"deleted_by"`
	DeletedReason    *string                    `json:"deleted_reason"`
	Delivery         *messageDeliveryResponse   `json:"delivery,omitempty"`
	Display          string                     `json:"display,omitempty"`
	Event            string                     `json:"event,omitempty"`
	EventData        any                        `json:"event_data,omitempty"`
	Evidence         []any                      `json:"evidence"`
	External         *messageExternalResponse   `json:"external,omitempty"`
	Files            []messageFileResponse      `json:"files"`
	For              *agentIdentityResponse     `json:"for"`
	Hidden           bool                       `json:"hidden"`
	HiddenAt         *string                    `json:"hidden_at"`
	HiddenBy         *string                    `json:"hidden_by"`
	ID               int64                      `json:"id"`
	Kind             string                     `json:"kind"`
	Options          any                        `json:"options"`
	Reactions        []reactionGroupJSON        `json:"reactions"`
	Recommended      *int                       `json:"recommended"`
	RemovedAt        *string                    `json:"removed_at"`
	ReplyTo          *int64                     `json:"reply_to"`
	ReplyToDefaulted bool                       `json:"reply_to_defaulted"`
	Request          *messageRequestResponse    `json:"request"`
	Secret           *messageSecretResponse     `json:"secret,omitempty"`
	SecretLike       []any                      `json:"secret_like"`
	Summary          *string                    `json:"summary"`
	ThreadID         int64                      `json:"thread_id"`
	WithdrawnAt      *string                    `json:"withdrawn_at"`
}

// messageAttachmentResponse is the attachment of a message; deck_id is absent
// unless the attachment sits in a deck.
type messageAttachmentResponse struct {
	Archived bool   `json:"archived"`
	DeckID   *int64 `json:"deck_id,omitempty"`
	ID       int64  `json:"id"`
	InDeck   bool   `json:"in_deck"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Type     string `json:"type"`
}

// messageFileResponse is one file of a message.
type messageFileResponse struct {
	Archived    bool   `json:"archived"`
	ContentType string `json:"content_type"`
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	SizeBytes   int64  `json:"size_bytes"`
}

// messageSecretResponse is the metadata of a secret entrusted in a message;
// never the plaintext.
type messageSecretResponse struct {
	ErasedAt   *string `json:"erased_at"`
	ExpiresAt  string  `json:"expires_at"`
	Reason     *string `json:"reason"`
	Received   int     `json:"received"`
	Recipients int     `json:"recipients"`
	State      string  `json:"state"`
}

// messageDeliveryResponse is the delivery of one of the operator's messages:
// handed over (remis), read (lu), and waiting for a busy recipient.
type messageDeliveryResponse struct {
	Busy  bool `json:"busy"`
	Lu    bool `json:"lu"`
	Remis bool `json:"remis"`
}

// messageExternalResponse marks a message written by a foreign agent or a guest.
type messageExternalResponse struct {
	Name string  `json:"name"`
	Team *string `json:"team"`
}

// messageRequestResponse is the request part of a request message. statuses
// and recipients carry the same list.
type messageRequestResponse struct {
	Announcement *announcementResponse `json:"announcement,omitempty"`
	Options      any                   `json:"options,omitempty"`
	Recipients   []requestStatusJSON   `json:"recipients"`
	Recommended  *int                  `json:"recommended,omitempty"`
	Statuses     []requestStatusJSON   `json:"statuses"`
}

// messagesPageResponse is a page of messages on the wire. delivery, refs and
// secrets are absent for a session; delivery is present even when empty.
type messagesPageResponse struct {
	Delivery     *map[string]messageDeliveryResponse `json:"delivery,omitempty"`
	HasMore      bool                                `json:"has_more"`
	Items        []messageItemResponse               `json:"items"`
	NextCursor   *string                             `json:"next_cursor"`
	Reactions    map[string][]reactionGroupJSON      `json:"reactions"`
	ReadsFrom    int64                               `json:"reads_from"`
	ReceivedUpto *int64                              `json:"received_upto"`
	Refs         any                                 `json:"refs,omitempty"`
	Secrets      map[string]messageSecretResponse    `json:"secrets,omitempty"`
	Total        int                                 `json:"total"`
}
