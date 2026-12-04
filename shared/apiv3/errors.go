package apiv3

// FieldProblem describes a single field validation error inside an ErrorResponse.
type FieldProblem struct {
	Name    string `json:"name"`
	Problem string `json:"problem"`
}

// ErrorResponse is the canonical JSON envelope returned for API v3 refusals
// and unexpected server errors.
type ErrorResponse struct {
	Error       RefusalCode    `json:"error"`
	Why         string         `json:"why"`
	WhatToDo    string         `json:"what_to_do"`
	Resource    string         `json:"resource,omitempty"`
	ID          any            `json:"id,omitempty"`
	Fields      []FieldProblem `json:"fields,omitempty"`
	RetryAfterS int            `json:"retry_after_s,omitempty"`
	Details     map[string]any `json:"details,omitempty"`
}

// NewErrorResponse builds a canonical ErrorResponse with the three required
// fields populated.
func NewErrorResponse(code RefusalCode, why, whatToDo string) ErrorResponse {
	return ErrorResponse{
		Error:    code,
		Why:      why,
		WhatToDo: whatToDo,
	}
}

// WithResource returns a copy of the ErrorResponse annotated with a resource
// kind and optional identifier.
func (e ErrorResponse) WithResource(resource string, id any) ErrorResponse {
	e.Resource = resource
	e.ID = id
	return e
}

// WithFields returns a copy of the ErrorResponse with field-level validation
// details attached.
func (e ErrorResponse) WithFields(fields ...FieldProblem) ErrorResponse {
	if len(fields) == 0 {
		return e
	}
	copied := make([]FieldProblem, len(fields))
	copy(copied, fields)
	e.Fields = copied
	return e
}

// WithDetails returns a copy of the ErrorResponse with structured details attached.
func (e ErrorResponse) WithDetails(details map[string]any) ErrorResponse {
	if len(details) == 0 {
		return e
	}
	copied := make(map[string]any, len(details))
	for k, v := range details {
		copied[k] = v
	}
	e.Details = copied
	return e
}
