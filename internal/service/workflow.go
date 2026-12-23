package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/auth"
	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/intelligence"
	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/internal/vcs"
)

// RotateProjectAPIToken mints a new per-project API/MCP token, persists only
// its SHA-256 digest, and returns the raw token once for the user or .mcp.json.
func (s *Service) RotateProjectAPIToken(ctx context.Context, projKeyOrID string) (string, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return "", err
	}
	raw, hashed, err := auth.NewOpaqueToken()
	if err != nil {
		return "", err
	}
	if err := s.store.UpdateProjectAPITokenHash(ctx, proj.ID, hashed); err != nil {
		return "", err
	}
	return raw, nil
}

// AuthenticateProjectToken resolves a project from its raw Bearer/?token= API token.
func (s *Service) AuthenticateProjectToken(ctx context.Context, rawToken string) (store.Project, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return store.Project{}, ErrUnauthorized
	}
	proj, err := s.store.GetProjectByAPITokenHash(ctx, auth.HashToken(rawToken))
	if err != nil {
		return store.Project{}, ErrUnauthorized
	}
	return proj, nil
}

// ClaimIssue atomically claims a backlog/todo issue for an agent via CAS.
func (s *Service) ClaimIssue(ctx context.Context, projKeyOrID, issueKeyOrID, agentHandle string) (store.Issue, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return store.Issue{}, err
	}
	iss, err := s.store.GetIssue(ctx, proj.ID, issueKeyOrID)
	if err != nil {
		return store.Issue{}, err
	}
	if iss.Status != domain.StatusBacklog && iss.Status != domain.StatusTodo {
		return store.Issue{}, fmt.Errorf("%w: issue %s is %s (must be backlog or todo to claim)", store.ErrConflict, iss.Key, iss.Status)
	}
	ag, err := s.store.GetAgentByHandle(ctx, proj.ID, strings.TrimPrefix(agentHandle, "@"))
	if err != nil {
		return store.Issue{}, fmt.Errorf("%w: agent @%s not found in project", ErrValidation, agentHandle)
	}
	if !domain.CanAgentTransition(ag.Role, iss.Status, domain.StatusInProgress) {
		return store.Issue{}, fmt.Errorf("%w: role %s cannot claim implementation issue", ErrForbidden, ag.Role)
	}

	prev := iss.Status
	iss.Status = domain.StatusInProgress
	iss.AssignedAgentID = ag.ID
	if iss.AssignedBy == "" {
		iss.AssignedBy = "auto"
	}
	updated, err := s.store.UpdateIssue(ctx, iss, prev)
	if err != nil {
		return store.Issue{}, err
	}
	_ = s.store.RecordHistory(ctx, store.IssueHistory{
		ID:           uuid.NewString(),
		ProjectID:    proj.ID,
		IssueID:      updated.ID,
		ActorAgentID: ag.ID,
		Field:        "status",
		OldValue:     string(prev),
		NewValue:     string(updated.Status),
	})
	s.bus.Publish(events.Event{Type: "issue.updated", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
	return updated, nil
}

// SubmitForReview enforces the non-empty branch handoff guard and transitions
// an in_progress issue to in_review via CAS.
func (s *Service) SubmitForReview(ctx context.Context, projKeyOrID, issueKeyOrID, agentHandle, summary string) (store.Issue, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return store.Issue{}, err
	}
	iss, err := s.store.GetIssue(ctx, proj.ID, issueKeyOrID)
	if err != nil {
		return store.Issue{}, err
	}
	if iss.Status != domain.StatusInProgress {
		return store.Issue{}, fmt.Errorf("%w: issue %s must be in_progress to submit for review (currently %s)", store.ErrConflict, iss.Key, iss.Status)
	}

	var actorAgentID string
	if strings.TrimSpace(agentHandle) != "" {
		ag, err := s.store.GetAgentByHandle(ctx, proj.ID, strings.TrimPrefix(agentHandle, "@"))
		if err != nil {
			return store.Issue{}, fmt.Errorf("%w: agent @%s not found", ErrValidation, agentHandle)
		}
		if !domain.CanAgentTransition(ag.Role, iss.Status, domain.StatusInReview) {
			return store.Issue{}, fmt.Errorf("%w: role %s cannot submit for review", ErrForbidden, ag.Role)
		}
		if ag.Role == domain.RoleReviewer && iss.AssignedAgentID != ag.ID {
			return store.Issue{}, fmt.Errorf("%w: reviewer @%s may only submit their own assigned QA/security issues for review", ErrForbidden, ag.Handle)
		}
		actorAgentID = ag.ID
	}

	// Non-empty handoff guard: reject zero-commit branches before wasting QA cycles.
	if proj.RootDir != "" && iss.BranchName != "" {
		target := proj.DefaultBranch
		if iss.EpicID != "" {
			if epics, eErr := s.store.ListEpics(ctx, proj.ID, proj.Key); eErr == nil {
				for _, ep := range epics {
					if ep.ID == iss.EpicID && ep.IntegrationBranch != "" {
						target = ep.IntegrationBranch
						break
					}
				}
			}
		}
		if rejected, empty := vcs.CheckHandoffBranch(ctx, proj.RootDir, iss.BranchName, target); empty {
			_, _ = s.store.CreateComment(ctx, store.IssueComment{
				ID:            uuid.NewString(),
				ProjectID:     proj.ID,
				IssueID:       iss.ID,
				AuthorAgentID: actorAgentID,
				Kind:          domain.CommentSystem,
				Body:          "Handoff rejected: " + rejected.Message(),
			})
			return store.Issue{}, fmt.Errorf("%w: %s", ErrValidation, rejected.Message())
		}
	}

	iss.Status = domain.StatusInReview
	updated, err := s.store.UpdateIssue(ctx, iss, domain.StatusInProgress)
	if err != nil {
		return store.Issue{}, err
	}
	if strings.TrimSpace(summary) != "" {
		_, _ = s.store.CreateComment(ctx, store.IssueComment{
			ID:            uuid.NewString(),
			ProjectID:     proj.ID,
			IssueID:       updated.ID,
			AuthorAgentID: actorAgentID,
			Kind:          domain.CommentHandoff,
			Body:          strings.TrimSpace(summary),
		})
	}
	_ = s.store.RecordHistory(ctx, store.IssueHistory{
		ID:           uuid.NewString(),
		ProjectID:    proj.ID,
		IssueID:      updated.ID,
		ActorAgentID: actorAgentID,
		Field:        "status",
		OldValue:     string(domain.StatusInProgress),
		NewValue:     string(domain.StatusInReview),
	})
	s.bus.Publish(events.Event{Type: "issue.updated", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
	return updated, nil
}

// SubmitQAVerdict enforces independent verification (developers / the assigned
// implementer cannot self-approve) and Approval != Completion:
//   - PASS -> status=approved (+ merge_state=queued or needs_human=true) and marks verified acceptance criteria done
//   - CHANGES_REQUESTED -> increments review_rounds, updates any verified criteria, and returns to in_progress or escalates at cap.
func (s *Service) SubmitQAVerdict(ctx context.Context, projKeyOrID, issueKeyOrID, reviewerHandle, verdict, feedback string, verifiedCriteriaIDs ...string) (store.Issue, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return store.Issue{}, err
	}
	iss, err := s.store.GetIssue(ctx, proj.ID, issueKeyOrID)
	if err != nil {
		return store.Issue{}, err
	}
	if iss.Status != domain.StatusInReview {
		return store.Issue{}, fmt.Errorf("%w: issue %s is %s (must be in_review for QA verdict)", store.ErrConflict, iss.Key, iss.Status)
	}

	ag, err := s.store.GetAgentByHandle(ctx, proj.ID, strings.TrimPrefix(reviewerHandle, "@"))
	if err != nil {
		return store.Issue{}, fmt.Errorf("%w: reviewer @%s not found", ErrValidation, reviewerHandle)
	}
	if ag.Role == domain.RoleDeveloper {
		return store.Issue{}, fmt.Errorf("%w: developer role cannot submit QA verdicts", ErrForbidden)
	}
	if iss.AssignedAgentID != "" && iss.AssignedAgentID == ag.ID {
		return store.Issue{}, fmt.Errorf("%w: implementer @%s cannot self-approve their own issue", ErrForbidden, ag.Handle)
	}

	verifiedSet := make(map[string]bool, len(verifiedCriteriaIDs))
	for _, id := range verifiedCriteriaIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			verifiedSet[strings.ToLower(trimmed)] = true
		}
	}

	v := strings.ToUpper(strings.TrimSpace(verdict))
	switch v {
	case "PASS":
		iss.Status = domain.StatusApproved
		if proj.AutonomyMode == domain.AutonomyManual {
			iss.NeedsHuman = true
			iss.HumanReason = fmt.Sprintf("QA approved by @%s — awaiting human merge approval", ag.Handle)
		} else {
			iss.MergeState = domain.MergeQueued
		}
		for i := range iss.AcceptanceCriteria {
			if len(verifiedSet) == 0 || verifiedSet[strings.ToLower(iss.AcceptanceCriteria[i].ID)] || verifiedSet[strings.ToLower(strings.TrimSpace(iss.AcceptanceCriteria[i].Text))] {
				iss.AcceptanceCriteria[i].Done = true
			}
		}
	case "CHANGES_REQUESTED":
		iss.ReviewRounds++
		if len(verifiedSet) > 0 {
			for i := range iss.AcceptanceCriteria {
				if verifiedSet[strings.ToLower(iss.AcceptanceCriteria[i].ID)] || verifiedSet[strings.ToLower(strings.TrimSpace(iss.AcceptanceCriteria[i].Text))] {
					iss.AcceptanceCriteria[i].Done = true
				} else {
					iss.AcceptanceCriteria[i].Done = false
				}
			}
		}
		if proj.MaxReworkRounds > 0 && iss.ReviewRounds >= proj.MaxReworkRounds {
			iss.Status = domain.StatusEscalated
			iss.NeedsHuman = true
			iss.HumanReason = fmt.Sprintf("QA rework cap reached (%d/%d rounds): %s", iss.ReviewRounds, proj.MaxReworkRounds, strings.TrimSpace(feedback))
		} else {
			iss.Status = domain.StatusInProgress
		}
	default:
		return store.Issue{}, fmt.Errorf("%w: verdict must be PASS or CHANGES_REQUESTED", ErrValidation)
	}

	updated, err := s.store.UpdateIssue(ctx, iss, domain.StatusInReview)
	if err != nil {
		return store.Issue{}, err
	}

	_, _ = s.store.CreateComment(ctx, store.IssueComment{
		ID:            uuid.NewString(),
		ProjectID:     proj.ID,
		IssueID:       updated.ID,
		AuthorAgentID: ag.ID,
		Kind:          domain.CommentQAVerdict,
		Body:          fmt.Sprintf("**QA Verdict: %s**\n\n%s", v, strings.TrimSpace(feedback)),
	})
	// Automatically capture recurrence-pruned engineering lesson from QA rejections!
	if v == "CHANGES_REQUESTED" && strings.TrimSpace(feedback) != "" {
		_, _ = intelligence.RecordFailureLesson(
			ctx, s.store, proj.ID, updated.ID, "qa_rejection",
			string(updated.Discipline), updated.BranchName,
			fmt.Sprintf("QA rejection on %s by @%s", updated.Key, ag.Handle),
			strings.TrimSpace(feedback),
		)
	}
	_ = s.store.RecordHistory(ctx, store.IssueHistory{
		ID:           uuid.NewString(),
		ProjectID:    proj.ID,
		IssueID:      updated.ID,
		ActorAgentID: ag.ID,
		Field:        "status",
		OldValue:     string(domain.StatusInReview),
		NewValue:     string(updated.Status),
	})
	s.bus.Publish(events.Event{Type: "issue.updated", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
	return updated, nil
}

// ReportBlocked flags an issue as escalated and requesting human intervention.
func (s *Service) ReportBlocked(ctx context.Context, projKeyOrID, issueKeyOrID, agentHandle, reason string) (store.Issue, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return store.Issue{}, err
	}
	iss, err := s.store.GetIssue(ctx, proj.ID, issueKeyOrID)
	if err != nil {
		return store.Issue{}, err
	}
	var actorAgentID string
	if strings.TrimSpace(agentHandle) != "" {
		if ag, err := s.store.GetAgentByHandle(ctx, proj.ID, strings.TrimPrefix(agentHandle, "@")); err == nil {
			actorAgentID = ag.ID
		}
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return store.Issue{}, errors.New("validation error: blocked reason is required")
	}
	prev := iss.Status
	iss.Status = domain.StatusEscalated
	iss.NeedsHuman = true
	iss.HumanReason = reason
	updated, err := s.store.UpdateIssue(ctx, iss, "")
	if err != nil {
		return store.Issue{}, err
	}
	_, _ = s.store.CreateComment(ctx, store.IssueComment{
		ID:            uuid.NewString(),
		ProjectID:     proj.ID,
		IssueID:       updated.ID,
		AuthorAgentID: actorAgentID,
		Kind:          domain.CommentEscalation,
		Body:          "Blocked: " + reason,
	})
	_ = s.store.RecordHistory(ctx, store.IssueHistory{
		ID:           uuid.NewString(),
		ProjectID:    proj.ID,
		IssueID:      updated.ID,
		ActorAgentID: actorAgentID,
		Field:        "status",
		OldValue:     string(prev),
		NewValue:     string(updated.Status),
	})
	s.bus.Publish(events.Event{Type: "issue.updated", ProjectID: proj.ID, EntityID: updated.ID, Payload: updated})
	return updated, nil
}
