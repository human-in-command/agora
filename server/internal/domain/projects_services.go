package domain

import (
	"fmt"
	"strings"

	"agora/shared/apiv3"
)

// Thread sheet state, published services, exposure and mandates.

// -- Thread sheet sharing ----------------------------------------------------

// ProjectShowableSheet projects only the showable fields of a sheet version,
// stripping all internal directory metadata.
func ProjectShowableSheet(v *RepositorySheetVersion) ShowableSheet {
	if v == nil {
		return ShowableSheet{
			WhatToAsk:  []string{},
			OutOfScope: []string{},
		}
	}
	wta := make([]string, len(v.WhatToAsk))
	copy(wta, v.WhatToAsk)
	oos := make([]string, len(v.OutOfScope))
	copy(oos, v.OutOfScope)
	return ShowableSheet{
		Title:            v.Title,
		Mission:          v.Mission,
		Purpose:          v.Purpose,
		WhatToAsk:        wta,
		Responsibilities: v.Responsibilities,
		OutOfScope:       oos,
	}
}

// ComputeThreadSheetState computes a sheet's visibility state in a thread.
func ComputeThreadSheetState(showableOutside bool, explicitState string, needsHumanApproval bool) string {
	if !showableOutside {
		return "not_showable"
	}
	switch explicitState {
	case "hidden":
		return "hidden"
	case "approved":
		return "approved"
	}
	if needsHumanApproval {
		return "pending"
	}
	return "approved"
}

// NormalizeThreadSheetAction maps an operator visibility action to "approved" or "hidden".
func NormalizeThreadSheetAction(action string) (string, *Refusal) {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "approve", "show":
		return "approved", nil
	case "hide":
		return "hidden", nil
	default:
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid thread sheet visibility action.",
			"Send action 'approve', 'show', or 'hide'.",
			apiv3.FieldProblem{Name: "action", Problem: "must be approve, show, or hide"},
		)
	}
}

// -- Published services & exposure audit -------------------------------------

var (
	validAudienceKinds = map[string]bool{"team": true, "link": true, "agents": true, "humans": true}
	validBindScopes    = map[string]bool{"public": true, "lan": true, "loopback": true, "private": true, "unknown": true}
)

// ValidateServiceFields validates and normalizes published service fields.
func ValidateServiceFields(publicName, description, audienceKind, audienceTarget string) (string, string, string, string, *Refusal) {
	name := strings.TrimSpace(publicName)
	desc := strings.TrimSpace(description)
	kind := strings.ToLower(strings.TrimSpace(audienceKind))
	target := strings.TrimSpace(audienceTarget)

	var problems []apiv3.FieldProblem
	if name == "" {
		problems = append(problems, apiv3.FieldProblem{Name: "public_name", Problem: "public_name is required"})
	} else if len(name) > ServiceNameMax {
		problems = append(problems, apiv3.FieldProblem{Name: "public_name", Problem: fmt.Sprintf("at most %d characters", ServiceNameMax)})
	}
	if len(desc) > ServiceDescMax {
		problems = append(problems, apiv3.FieldProblem{Name: "description", Problem: fmt.Sprintf("at most %d characters", ServiceDescMax)})
	}
	if !validAudienceKinds[kind] {
		problems = append(problems, apiv3.FieldProblem{Name: "audience_kind", Problem: "must be team, link, agents, or humans"})
	}
	if (kind == "team" || kind == "link") && target == "" {
		problems = append(problems, apiv3.FieldProblem{Name: "audience_target", Problem: fmt.Sprintf("required for audience_kind '%s'", kind)})
	} else if len(target) > ServiceTargetMax {
		problems = append(problems, apiv3.FieldProblem{Name: "audience_target", Problem: fmt.Sprintf("at most %d characters", ServiceTargetMax)})
	}
	if len(problems) > 0 {
		return "", "", "", "", InvalidInput(
			apiv3.CodeInvalidField,
			"One or more service fields are invalid.",
			"Fix the invalid service fields and retry.",
			problems...,
		)
	}
	return name, desc, kind, target, nil
}

// NormalizeServicePublishAction validates the publish action for a service.
func NormalizeServicePublishAction(action string) (string, *Refusal) {
	act := strings.ToLower(strings.TrimSpace(action))
	if act == "" {
		act = "publish"
	}
	switch act {
	case "publish", "withdraw", "update_audience":
		return act, nil
	default:
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid service publish action.",
			"Send action 'publish', 'withdraw', or 'update_audience'.",
			apiv3.FieldProblem{Name: "action", Problem: "must be publish, withdraw, or update_audience"},
		)
	}
}

// NormalizeExposurePayload validates and normalizes collector-measured service exposure.
func NormalizeExposurePayload(in ServiceExposure) (ServiceExposure, *Refusal) {
	scope := strings.ToLower(strings.TrimSpace(in.BindScope))
	if scope == "" {
		if in.Public {
			scope = "public"
		} else {
			scope = "private"
		}
	}
	if !validBindScopes[scope] {
		return ServiceExposure{}, InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid bind_scope.",
			"Use public, lan, loopback, private, or unknown.",
			apiv3.FieldProblem{Name: "bind_scope", Problem: "invalid bind_scope"},
		)
	}
	pub := in.Public || scope == "public"
	seen := make(map[string]struct{})
	endpoints := make([]string, 0, len(in.Endpoints))
	for _, raw := range in.Endpoints {
		if len(endpoints) >= ExposureEndpointsMax {
			break
		}
		val := strings.TrimSpace(raw)
		if len(val) > ExposureEndpointMax {
			val = val[:ExposureEndpointMax]
		}
		if val == "" {
			continue
		}
		key := strings.ToLower(val)
		if _, dup := seen[key]; !dup {
			seen[key] = struct{}{}
			endpoints = append(endpoints, val)
		}
	}
	notes := strings.TrimSpace(in.Notes)
	if len(notes) > ExposureNotesMax {
		notes = notes[:ExposureNotesMax]
	}
	return ServiceExposure{
		Public:       pub,
		AuthRequired: in.AuthRequired,
		BindScope:    scope,
		Endpoints:    endpoints,
		Notes:        notes,
	}, nil
}

// AuditServiceExposure checks measured exposure against declared audience.
func AuditServiceExposure(exp *ServiceExposure, audienceKind, audienceTarget string) *ServiceExposureAudit {
	if exp == nil {
		return nil
	}
	isPublic := exp.Public || exp.BindScope == "public"
	if isPublic && !exp.AuthRequired && validAudienceKinds[audienceKind] {
		targetLabel := fmt.Sprintf(" (%s)", audienceKind)
		if audienceTarget != "" {
			targetLabel = fmt.Sprintf(" (%s: %s)", audienceKind, audienceTarget)
		}
		return &ServiceExposureAudit{
			DangerousGap: true,
			Severity:     "high",
			Code:         "public_unauthenticated_exposure",
			Summary:      "Publicly reachable without authentication while declared audience is restricted" + targetLabel + ".",
		}
	}
	return &ServiceExposureAudit{
		DangerousGap: false,
		Severity:     "ok",
		Code:         "ok",
		Summary:      "Measured exposure is consistent with the declared audience.",
	}
}

// -- Repository mandates -----------------------------------------------------

// ValidateMandateFields validates a repository mandate scope and exceptions.
func ValidateMandateFields(scope, exceptions string) (string, string, *Refusal) {
	cleanScope := strings.TrimSpace(scope)
	cleanExc := strings.TrimSpace(exceptions)
	var problems []apiv3.FieldProblem
	if cleanScope == "" {
		problems = append(problems, apiv3.FieldProblem{Name: "scope", Problem: "scope is required"})
	} else if len(cleanScope) > MandateScopeMax {
		problems = append(problems, apiv3.FieldProblem{Name: "scope", Problem: fmt.Sprintf("at most %d characters", MandateScopeMax)})
	}
	if len(cleanExc) > MandateExceptionsMax {
		problems = append(problems, apiv3.FieldProblem{Name: "exceptions", Problem: fmt.Sprintf("at most %d characters", MandateExceptionsMax)})
	}
	if len(problems) > 0 {
		return "", "", InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid repository mandate fields.",
			"Provide a non-empty scope and optional exceptions within length limits.",
			problems...,
		)
	}
	return cleanScope, cleanExc, nil
}

// ProjectExternalService strips a published service down to its external catalog view.
// It never carries the repository linkage, exposure measurements, exposure audit or
// internal author metadata.
func ProjectExternalService(s PublishedService) PublishedService {
	return PublishedService{
		ID:             s.ID,
		PublicName:     s.PublicName,
		Description:    s.Description,
		AudienceKind:   s.AudienceKind,
		AudienceTarget: s.AudienceTarget,
		State:          s.State,
		PublishedAt:    s.PublishedAt,
		External:       true,
	}
}
