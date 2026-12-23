// Package domain defines Cadence's core, dependency-free value types, workflow
// invariants, Jira key formatting, word-boundary discipline suggestion, and
// @mention parsing.
package domain

import (
	"fmt"
	"regexp"
	"strings"
)

// IssueStatus represents an issue's stage in the SDLC workflow.
// Approval != Completion: QA PASS sets StatusApproved; only the merge worker
// sets StatusDone after recording a verified merged_sha.
type IssueStatus string

const (
	StatusBacklog    IssueStatus = "backlog"
	StatusTodo       IssueStatus = "todo"
	StatusInProgress IssueStatus = "in_progress"
	StatusInReview   IssueStatus = "in_review"
	StatusApproved   IssueStatus = "approved"
	StatusMerging    IssueStatus = "merging"
	StatusDone       IssueStatus = "done"
	StatusEscalated  IssueStatus = "escalated"
	StatusCanceled   IssueStatus = "canceled"
)

func ValidIssueStatus(s IssueStatus) bool {
	switch s {
	case StatusBacklog, StatusTodo, StatusInProgress, StatusInReview,
		StatusApproved, StatusMerging, StatusDone, StatusEscalated, StatusCanceled:
		return true
	default:
		return false
	}
}

// MergeState tracks the durable merge queue state independently of display column.
type MergeState string

const (
	MergeNone    MergeState = "none"
	MergeQueued  MergeState = "queued"
	MergeMerging MergeState = "merging"
	MergeMerged  MergeState = "merged"
	MergeFailed  MergeState = "failed"
)

// IssueType matches Enterprise Jira issue types.
type IssueType string

const (
	IssueTypeStory   IssueType = "story"
	IssueTypeTask    IssueType = "task"
	IssueTypeBug     IssueType = "bug"
	IssueTypeSpike   IssueType = "spike"
	IssueTypeSubtask IssueType = "subtask"
)

func ValidIssueType(t IssueType) bool {
	switch t {
	case IssueTypeStory, IssueTypeTask, IssueTypeBug, IssueTypeSpike, IssueTypeSubtask:
		return true
	default:
		return false
	}
}

// Priority matches Jira priority levels.
type Priority string

const (
	PriorityHighest Priority = "highest"
	PriorityHigh    Priority = "high"
	PriorityMedium  Priority = "medium"
	PriorityLow     Priority = "low"
	PriorityLowest  Priority = "lowest"
)

func ValidPriority(p Priority) bool {
	switch p {
	case PriorityHighest, PriorityHigh, PriorityMedium, PriorityLow, PriorityLowest:
		return true
	default:
		return false
	}
}

// AgentRole governs what workflow transitions an agent may perform.
type AgentRole string

const (
	RoleLead      AgentRole = "lead"
	RoleDeveloper AgentRole = "developer"
	RoleReviewer  AgentRole = "reviewer"
)

func ValidAgentRole(r AgentRole) bool {
	switch r {
	case RoleLead, RoleDeveloper, RoleReviewer:
		return true
	default:
		return false
	}
}

// CanAgentTransition checks whether an agent with role r may move an issue
// from -> to. Developers cannot self-approve or mark done; reviewers cannot
// claim implementation work directly.
func CanAgentTransition(r AgentRole, from, to IssueStatus) bool {
	switch r {
	case RoleLead:
		return true
	case RoleDeveloper:
		if to == StatusApproved || to == StatusDone || to == StatusMerging {
			return false
		}
		return (from == StatusBacklog || from == StatusTodo) && to == StatusInProgress ||
			from == StatusInProgress && (to == StatusInReview || to == StatusEscalated || to == StatusTodo)
	case RoleReviewer:
		if to == StatusDone || to == StatusMerging {
			return false
		}
		// Reviewers can review in_review issues, and can also claim/submit their
		// own QA/Security-owned stories (ownership & no-self-approval enforced in service).
		return (from == StatusInReview && (to == StatusApproved || to == StatusInProgress || to == StatusEscalated)) ||
			((from == StatusBacklog || from == StatusTodo) && to == StatusInProgress) ||
			(from == StatusInProgress && (to == StatusInReview || to == StatusEscalated || to == StatusTodo))
	default:
		return false
	}
}

// Discipline classifies the primary engineering domain of an issue or agent.
type Discipline string

const (
	DisciplineGeneral   Discipline = "general"
	DisciplineBackend   Discipline = "backend"
	DisciplineFrontend  Discipline = "frontend"
	DisciplineFullstack Discipline = "fullstack"
	DisciplineDevOps    Discipline = "devops"
	DisciplineData      Discipline = "data"
	DisciplineQA        Discipline = "qa"
	DisciplineSecurity  Discipline = "security"
	DisciplineDocs      Discipline = "docs"
)

func ValidDiscipline(d Discipline) bool {
	switch d {
	case DisciplineGeneral, DisciplineBackend, DisciplineFrontend, DisciplineFullstack,
		DisciplineDevOps, DisciplineData, DisciplineQA, DisciplineSecurity, DisciplineDocs:
		return true
	default:
		return false
	}
}

// AutonomyMode controls whether approved issues auto-enqueue for merge.
type AutonomyMode string

const (
	AutonomyManual    AutonomyMode = "manual"
	AutonomyRiskGated AutonomyMode = "risk_gated"
	AutonomyFullAuto  AutonomyMode = "full_auto"
)

func ValidAutonomyMode(m AutonomyMode) bool {
	switch m {
	case AutonomyManual, AutonomyRiskGated, AutonomyFullAuto:
		return true
	default:
		return false
	}
}

// CommentKind categorizes typed comments in issue_comments.
type CommentKind string

const (
	CommentRegular    CommentKind = "comment"
	CommentDirective  CommentKind = "directive"
	CommentHandoff    CommentKind = "handoff"
	CommentQAVerdict  CommentKind = "qa_verdict"
	CommentSystem     CommentKind = "system"
	CommentEscalation CommentKind = "escalation"
)

// Word-boundary discipline patterns (fixing Shepherd v1's substring bug where
// "ci" matched "specific" and "decision", skewing devops outcomes).
var disciplinePatterns = []struct {
	discipline Discipline
	pattern    *regexp.Regexp
}{
	{DisciplineSecurity, regexp.MustCompile(`(?i)\b(security|auth|oauth|csrf|xss|encryption|credential|secret|rbac|cve)\b`)},
	{DisciplineDevOps, regexp.MustCompile(`(?i)\b(devops|docker|dockerfile|kubernetes|k8s|terraform|github actions|ci/cd|ci|cd|deploy|deployment|helm|pipeline)\b`)},
	{DisciplineData, regexp.MustCompile(`(?i)\b(migration|migrations|schema|sql|sqlite|postgres|database|query|index|etl)\b`)},
	{DisciplineQA, regexp.MustCompile(`(?i)\b(e2e|playwright|regression|qa|test suite|load test|fuzz)\b`)},
	{DisciplineFrontend, regexp.MustCompile(`(?i)\b(frontend|react|css|tailwind|ui|ux|component|modal|drawer|layout|responsive|button|board|kanban)\b`)},
	{DisciplineBackend, regexp.MustCompile(`(?i)\b(backend|api|endpoint|handler|service|grpc|webhook|worker|queue|server|middleware)\b`)},
	{DisciplineDocs, regexp.MustCompile(`(?i)\b(docs|documentation|readme|guide|changelog|runbook)\b`)},
}

// SuggestDiscipline suggests a default discipline from title + description using
// strict word boundaries. Callers persist the chosen discipline explicitly.
func SuggestDiscipline(title, description string) Discipline {
	text := title + " " + description
	for _, entry := range disciplinePatterns {
		if entry.pattern.MatchString(text) {
			return entry.discipline
		}
	}
	return DisciplineGeneral
}

var (
	projectKeyRegex = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	slugCleanRegex  = regexp.MustCompile(`[^a-z0-9]+`)
	mentionRegex    = regexp.MustCompile(`(?:^|[\s(])@([A-Za-z0-9][A-Za-z0-9._-]{0,47})`)
)

// NormalizeProjectKey uppercases and validates a Jira-style project key (e.g. CORE, PAY, APP2).
func NormalizeProjectKey(raw string) (string, error) {
	key := strings.ToUpper(strings.TrimSpace(raw))
	if !projectKeyRegex.MatchString(key) {
		return "", fmt.Errorf("project key %q must be 2-10 uppercase letters/digits starting with a letter", raw)
	}
	return key, nil
}

// FormatIssueKey formats an iconic Jira issue key like "CORE-42".
func FormatIssueKey(projectKey string, number int64) string {
	return fmt.Sprintf("%s-%d", strings.ToUpper(projectKey), number)
}

// Slugify turns a title into a safe lowercase git branch/slug segment.
func Slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = slugCleanRegex.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	if s == "" {
		return "item"
	}
	return s
}

// IssueBranchName derives the deterministic Git branch for an issue (e.g. "cadence/core-42-add-oauth").
func IssueBranchName(projectKey string, number int64, title string) string {
	return fmt.Sprintf("cadence/%s-%d-%s", strings.ToLower(projectKey), number, Slugify(title))
}

// EpicBranchName derives the deterministic consolidated integration branch for an epic.
func EpicBranchName(projectKey string, number int64, title string) string {
	return fmt.Sprintf("epic/%s-e%d-%s", strings.ToLower(projectKey), number, Slugify(title))
}

// ExtractMentions parses deduplicated @handle mentions from comment text in order.
func ExtractMentions(body string) []string {
	matches := mentionRegex.FindAllStringSubmatch(body, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		handle := strings.TrimRight(m[1], ".,;:!?")
		lower := strings.ToLower(handle)
		if handle == "" || seen[lower] {
			continue
		}
		seen[lower] = true
		out = append(out, handle)
	}
	return out
}
