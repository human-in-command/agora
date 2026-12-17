package app

import (
	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// -- Published services ------------------------------------------------------

// liaisonPublishedServices lists the published services visible to one liaison
// session through its team and link audiences.
func (s *ProjectsService) liaisonPublishedServices(ctx context.Context, sessionID int64, now time.Time) ([]domain.PublishedService, error) {
	teamTargets, linkTargets, err := s.repo.ListLiaisonAudiences(ctx, sessionID, now)
	if err != nil {
		return nil, err
	}
	rows, err := s.repo.ListPublishedServicesForAudiences(ctx, teamTargets, linkTargets, 0)
	if err != nil {
		return nil, err
	}
	out := make([]domain.PublishedService, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.ProjectExternalService(r))
	}
	return out, nil
}

// teamAudienceTargets lists the id and name audience targets of the owner's teams.
func (s *ProjectsService) teamAudienceTargets(ctx context.Context, ownerUserID int64) ([]string, error) {
	teams, err := s.repo.ListUserTeams(ctx, ownerUserID)
	if err != nil {
		return nil, err
	}
	var targets []string
	for _, t := range teams {
		targets = append(targets, strconv.FormatInt(t.ID, 10))
		if t.Name != "" {
			targets = append(targets, t.Name)
		}
	}
	return targets, nil
}

// ListServices lists the owner's services (draft, published, withdrawn).
func (s *ProjectsService) ListServices(ctx context.Context, actor domain.Actor, repoID *int64, state string) ([]domain.PublishedService, error) {
	state = strings.ToLower(strings.TrimSpace(state))
	if state != "" && !domain.ValidServiceStates[state] {
		return nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"state must be one of draft, published, withdrawn.",
			"Filter by draft, published, or withdrawn.",
			apiv3.FieldProblem{Name: "state", Problem: "invalid"},
		)
	}
	if actor.Kind == domain.ActorGateway {
		return []domain.PublishedService{}, nil
	}
	liaison, err := s.isLiaison(ctx, actor)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now().UTC()
	if liaison {
		if state != "" && state != "published" {
			return []domain.PublishedService{}, nil
		}
		return s.liaisonPublishedServices(ctx, actor.SessionID, now)
	}
	if actor.UserID <= 0 {
		return []domain.PublishedService{}, nil
	}
	own, err := s.repo.ListPublishedServices(ctx, actor.UserID, repoID, state)
	if err != nil {
		return nil, err
	}
	out := append([]domain.PublishedService{}, own...)
	if repoID == nil && (state == "" || state == "published") {
		targets, err := s.teamAudienceTargets(ctx, actor.UserID)
		if err != nil {
			return nil, err
		}
		ext, err := s.repo.ListPublishedServicesForAudiences(ctx, targets, nil, actor.UserID)
		if err != nil {
			return nil, err
		}
		for _, r := range ext {
			out = append(out, domain.ProjectExternalService(r))
		}
	}
	return out, nil
}

// CreateServiceDraft creates a new service in draft state.
func (s *ProjectsService) CreateServiceDraft(ctx context.Context, actor domain.Actor, in CreateServiceInput) (domain.PublishedService, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, in.RepositoryID)
	if err != nil {
		return domain.PublishedService{}, err
	}
	name, desc, kind, target, ref := domain.ValidateServiceFields(in.PublicName, in.Description, in.AudienceKind, in.AudienceTarget)
	if ref != nil {
		return domain.PublishedService{}, ref
	}
	return s.repo.CreatePublishedService(ctx, domain.PublishedService{
		OwnerUserID:    actor.UserID,
		RepositoryID:   repo.ID,
		PublicName:     name,
		Description:    desc,
		AudienceKind:   kind,
		AudienceTarget: target,
		State:          "draft",
		CreatedAt:      s.clock.Now().UTC(),
		CreatedBy:      actorAuthorLabel(actor),
	})
}

// PublishService lets only the human operator publish, withdraw, or update audience of a service.
func (s *ProjectsService) PublishService(ctx context.Context, actor domain.Actor, serviceID int64, in PublishServiceInput) (domain.PublishedService, error) {
	if ref := domain.CheckHumanOperatorOnly(
		actor,
		apiv3.CodeNotOperator,
		"Only the human operator through the interface can publish or withdraw a service.",
		"Use the web interface to publish, change audience, or withdraw this service.",
	); ref != nil {
		return domain.PublishedService{}, ref
	}
	act, ref := domain.NormalizeServicePublishAction(in.Action)
	if ref != nil {
		return domain.PublishedService{}, ref
	}
	svc, err := s.repo.GetPublishedService(ctx, serviceID)
	if err != nil || svc.OwnerUserID != actor.UserID {
		if err == nil || errors.Is(err, domain.ErrNotFound) {
			return domain.PublishedService{}, domain.NotFound(apiv3.CodeNotFound, "Service not found.", "Check the service identifier.")
		}
		return domain.PublishedService{}, err
	}

	pubName := svc.PublicName
	if in.PublicName != nil {
		pubName = *in.PublicName
	}
	desc := svc.Description
	if in.Description != nil {
		desc = *in.Description
	}
	audKind := svc.AudienceKind
	if in.AudienceKind != nil {
		audKind = *in.AudienceKind
	}
	audTarget := svc.AudienceTarget
	if in.AudienceTarget != nil {
		audTarget = *in.AudienceTarget
	}
	name, cleanDesc, kind, target, ref := domain.ValidateServiceFields(pubName, desc, audKind, audTarget)
	if ref != nil {
		return domain.PublishedService{}, ref
	}

	now := s.clock.Now().UTC()
	svc.PublicName = name
	svc.Description = cleanDesc
	svc.AudienceKind = kind
	svc.AudienceTarget = target
	svc.UpdatedAt = now
	switch act {
	case "publish":
		svc.State = "published"
		svc.PublishedAt = &now
		svc.PublishedBy = actorAuthorLabel(actor)
		svc.WithdrawnAt = nil
		svc.WithdrawnBy = ""
	case "withdraw":
		svc.State = "withdrawn"
		svc.WithdrawnAt = &now
		svc.WithdrawnBy = actorAuthorLabel(actor)
	}
	svc.ExposureAudit = domain.AuditServiceExposure(svc.Exposure, svc.AudienceKind, svc.AudienceTarget)
	return s.repo.UpdatePublishedServiceState(ctx, svc)
}

// ListPublishedServicesForCollector returns published services for the machine exposure collector.
func (s *ProjectsService) ListPublishedServicesForCollector(ctx context.Context, actor domain.Actor) ([]domain.PublishedService, error) {
	if ref := domain.CheckCollectorOnly(actor); ref != nil {
		return nil, ref
	}
	if actor.UserID <= 0 {
		return []domain.PublishedService{}, nil
	}
	return s.repo.ListPublishedServices(ctx, actor.UserID, nil, "published")
}

// WriteServiceExposure records collector-measured exposure and updates the exposure audit.
func (s *ProjectsService) WriteServiceExposure(ctx context.Context, actor domain.Actor, serviceID int64, in ServiceExposureInput) (domain.PublishedService, error) {
	if ref := domain.CheckCollectorOnly(actor); ref != nil {
		return domain.PublishedService{}, ref
	}
	svc, err := s.repo.GetPublishedService(ctx, serviceID)
	if err != nil || svc.OwnerUserID != actor.UserID {
		if err == nil || errors.Is(err, domain.ErrNotFound) {
			return domain.PublishedService{}, domain.NotFound(apiv3.CodeNotFound, "Service not found.", "Check the service identifier.")
		}
		return domain.PublishedService{}, err
	}
	exp, ref := domain.NormalizeExposurePayload(domain.ServiceExposure{
		Public:       in.Public,
		AuthRequired: in.AuthRequired,
		BindScope:    in.BindScope,
		Endpoints:    in.Endpoints,
		Notes:        in.Notes,
	})
	if ref != nil {
		return domain.PublishedService{}, ref
	}
	now := s.clock.Now().UTC()
	measuredAt := now
	if raw := strings.TrimSpace(in.MeasuredAt); raw != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			measuredAt = parsed.UTC()
		} else if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			measuredAt = parsed.UTC()
		}
	}
	audit := domain.AuditServiceExposure(&exp, svc.AudienceKind, svc.AudienceTarget)
	return s.repo.UpdatePublishedServiceExposure(ctx, svc.ID, exp, measuredAt, actor.MachineName, audit, now)
}
