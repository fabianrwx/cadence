package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/github"
	"github.com/fabianrwx/cadence/internal/hostallow"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/store"
	"github.com/fabianrwx/cadence/internal/vcs"
)

// SyncGitHubResult summarizes one bidirectional GitHub synchronization pass.
type SyncGitHubResult struct {
	ImportedIssues  int      `json:"imported_issues"`
	SkippedExisting int      `json:"skipped_existing"`
	ImportedReviews int      `json:"imported_reviews"`
	WokenAgents     int      `json:"woken_agents"`
	SyncedAt        string   `json:"synced_at"`
	Notes           []string `json:"notes,omitempty"`
}

// SetGitHubBaseURL overrides the GitHub REST API base URL (for tests or GHE).
func (s *Service) SetGitHubBaseURL(baseURL string) {
	s.githubBaseURL = strings.TrimSpace(baseURL)
}

// SyncProjectGitHub runs one bidirectional GitHub sync pass outside any DB tx:
//  1. Imports open GitHub issues matching project.GitHubSyncLabel (idempotent)
//     and posts an acknowledgment comment back on GitHub.
//  2. Pulls unprocessed CHANGES_REQUESTED PR reviews & inline diff comments on
//     open consolidated Epic PRs and wakes the responsible developer agent.
func (s *Service) SyncProjectGitHub(ctx context.Context, projKeyOrID, actorID string) (SyncGitHubResult, error) {
	proj, err := s.store.GetProjectByKeyOrID(ctx, projKeyOrID)
	if err != nil {
		return SyncGitHubResult{}, err
	}
	owner, repo, isGH := vcs.ParseGitHubOwnerRepo(proj.RepoURL)
	if !isGH {
		return SyncGitHubResult{}, fmt.Errorf("%w: project repo_url must be a GitHub repository URL (e.g. https://github.com/owner/repo.git)", ErrValidation)
	}
	host := hostallow.HostFromRepoURL(proj.RepoURL)
	if host != "" && !hostallow.Contains(proj.AllowedHosts, host) {
		return SyncGitHubResult{}, fmt.Errorf("%w: repository host %q is not in project's allowed_hosts", ErrValidation, host)
	}
	if proj.GitCredentialEncrypted == "" {
		return SyncGitHubResult{}, fmt.Errorf("%w: a GitHub PAT must be configured under Project Settings → Git & Credentials", ErrValidation)
	}
	if len(s.encKey) != 32 {
		return SyncGitHubResult{}, fmt.Errorf("%w: credential encryption key not configured", ErrValidation)
	}
	token, err := secret.Decrypt(proj.GitCredentialEncrypted, s.encKey)
	if err != nil || strings.TrimSpace(token) == "" {
		return SyncGitHubResult{}, fmt.Errorf("decrypt git credential: %w", err)
	}

	gh := github.NewClient(strings.TrimSpace(token), s.githubBaseURL)
	res := SyncGitHubResult{SyncedAt: time.Now().UTC().Format(time.RFC3339)}

	// 1. Inbound GitHub Issue import.
	ghIssues, err := gh.ListIssues(ctx, owner, repo, proj.GitHubSyncLabel)
	if err != nil {
		return SyncGitHubResult{}, fmt.Errorf("%w: %v", ErrGitOperation, err)
	}
	for _, gi := range ghIssues {
		if _, existingErr := s.store.GetIssueByGitHubNumber(ctx, proj.ID, gi.Number); existingErr == nil {
			res.SkippedExisting++
			continue
		} else if !errors.Is(existingErr, store.ErrNotFound) {
			return SyncGitHubResult{}, existingErr
		}

		issueType := domain.IssueTypeStory
		labels := make([]string, 0, len(gi.Labels)+1)
		labels = append(labels, "github")
		for _, lb := range gi.Labels {
			name := strings.TrimSpace(lb.Name)
			if name != "" {
				labels = append(labels, name)
				if strings.EqualFold(name, "bug") {
					issueType = domain.IssueTypeBug
				}
			}
		}

		var desc strings.Builder
		if strings.TrimSpace(gi.Body) != "" {
			desc.WriteString(strings.TrimSpace(gi.Body))
			desc.WriteString("\n\n---\n")
		}
		fmt.Fprintf(&desc, "Imported from GitHub Issue #%d (%s) opened by @%s.", gi.Number, gi.HTMLURL, gi.User.Login)

		created, createErr := s.store.CreateIssue(ctx, store.Issue{
			ID:                uuid.NewString(),
			ProjectID:         proj.ID,
			IssueType:         issueType,
			Title:             strings.TrimSpace(gi.Title),
			Description:       desc.String(),
			Priority:          domain.PriorityMedium,
			Status:            domain.StatusTodo,
			Ready:             true,
			Labels:            labels,
			GitHubIssueNumber: gi.Number,
			GitHubIssueURL:    gi.HTMLURL,
		})
		if createErr != nil {
			if strings.Contains(createErr.Error(), "UNIQUE") {
				res.SkippedExisting++
				continue
			}
			return SyncGitHubResult{}, createErr
		}
		res.ImportedIssues++
		s.bus.Publish(events.Event{Type: "issue.created", ProjectID: proj.ID, EntityID: created.ID, Payload: created})

		// Post best-effort acknowledgment comment back to GitHub so reporters see Cadence tracking.
		ack := fmt.Sprintf("🤖 Tracked in **Cadence** as **%s** (`%s` · status: `To Do`). Updates and PR links will be posted here automatically.", created.Key, created.IssueType)
		if cErr := gh.CreateIssueComment(ctx, owner, repo, gi.Number, ack); cErr != nil {
			res.Notes = append(res.Notes, fmt.Sprintf("imported %s (GH #%d), comment failed: %v", created.Key, gi.Number, cErr))
		}
	}

	// 2. Inbound PR Review Feedback Loop for open Epic PRs.
	epics, err := s.store.ListEpics(ctx, proj.ID, proj.Key)
	if err != nil {
		return SyncGitHubResult{}, err
	}
	issues, err := s.store.ListIssues(ctx, proj.ID)
	if err != nil {
		return SyncGitHubResult{}, err
	}
	agents, err := s.store.ListAgents(ctx, proj.ID)
	if err != nil {
		return SyncGitHubResult{}, err
	}
	agentByID := make(map[string]store.Agent, len(agents))
	var fallbackDev store.Agent
	for _, a := range agents {
		agentByID[a.ID] = a
		if fallbackDev.ID == "" && a.Enabled && a.Role == domain.RoleDeveloper {
			fallbackDev = a
		}
	}

	for _, ep := range epics {
		if ep.Status != "pr_open" || ep.PRNumber <= 0 {
			continue
		}
		// Pick the target issue in this epic to receive PR feedback comments.
		var targetIssue *store.Issue
		for i := range issues {
			if issues[i].EpicID == ep.ID && issues[i].Status != domain.StatusCanceled {
				targetIssue = &issues[i]
			}
		}
		if targetIssue == nil {
			continue
		}
		dev := fallbackDev
		if targetIssue.AssignedAgentID != "" {
			if assigned, ok := agentByID[targetIssue.AssignedAgentID]; ok && assigned.Enabled {
				dev = assigned
			}
		}
		mentionPrefix := ""
		if dev.Handle != "" {
			mentionPrefix = "@" + dev.Handle + " "
		}

		// Pull CHANGES_REQUESTED top-level reviews.
		if reviews, rErr := gh.ListPullRequestReviews(ctx, owner, repo, ep.PRNumber); rErr == nil {
			for _, rev := range reviews {
				if !strings.EqualFold(rev.State, "CHANGES_REQUESTED") || strings.TrimSpace(rev.Body) == "" {
					continue
				}
				extID := fmt.Sprintf("pr:%d:review:%d", ep.PRNumber, rev.ID)
				isNew, mErr := s.store.MarkGitHubFeedbackProcessed(ctx, proj.ID, extID, "pr_review", targetIssue.ID)
				if mErr != nil || !isNew {
					continue
				}
				body := fmt.Sprintf("%s**GitHub PR #%d — Changes Requested by @%s**\n\n%s\n\nPlease address this review feedback in the worktree, run tests, and push updated commits.",
					mentionPrefix, ep.PRNumber, rev.User.Login, strings.TrimSpace(rev.Body))
				if _, cErr := s.AddComment(ctx, proj.Key, targetIssue.Key, "", AddCommentInput{Body: body}); cErr == nil {
					res.ImportedReviews++
					if dev.Handle != "" {
						res.WokenAgents++
					}
				}
			}
		}

		// Pull inline diff review comments.
		if comments, cErr := gh.ListPullRequestReviewComments(ctx, owner, repo, ep.PRNumber); cErr == nil {
			for _, cm := range comments {
				if strings.TrimSpace(cm.Body) == "" {
					continue
				}
				extID := fmt.Sprintf("pr:%d:comment:%d", ep.PRNumber, cm.ID)
				isNew, mErr := s.store.MarkGitHubFeedbackProcessed(ctx, proj.ID, extID, "pr_review_comment", targetIssue.ID)
				if mErr != nil || !isNew {
					continue
				}
				lineNum := cm.Line
				if lineNum <= 0 {
					lineNum = cm.OrigLine
				}
				body := fmt.Sprintf("%s**GitHub PR #%d inline review by @%s** (`%s:%d`):\n\n%s",
					mentionPrefix, ep.PRNumber, cm.User.Login, cm.Path, lineNum, strings.TrimSpace(cm.Body))
				if _, addErr := s.AddComment(ctx, proj.Key, targetIssue.Key, "", AddCommentInput{
					Body:       body,
					FilePath:   cm.Path,
					LineNumber: lineNum,
				}); addErr == nil {
					res.ImportedReviews++
					if dev.Handle != "" {
						res.WokenAgents++
					}
				}
			}
		}
	}

	if err := s.store.TouchProjectGitHubSynced(ctx, proj.ID, res.SyncedAt); err != nil {
		return SyncGitHubResult{}, err
	}
	if auditErr := s.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ProjectID: proj.ID,
		ActorType: "user",
		ActorID:   actorID,
		Action:    "github_sync",
		Host:      host,
		Result:    "allowed",
		Reason:    fmt.Sprintf("imported=%d issues, reviews=%d, woken=%d", res.ImportedIssues, res.ImportedReviews, res.WokenAgents),
	}); auditErr != nil {
		return SyncGitHubResult{}, fmt.Errorf("record github sync audit: %w", auditErr)
	}

	s.bus.Publish(events.Event{Type: "project.updated", ProjectID: proj.ID, EntityID: proj.ID})
	return res, nil
}
