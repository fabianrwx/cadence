// Package notify delivers outbound Slack, Discord, and HMAC-SHA256-signed
// JSON webhooks for high-signal human-in-the-loop Cadence events.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/hostallow"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/store"
)

const (
	EventNeedsHuman   = "needs_human"
	EventMergeFailed  = "merge_failed"
	EventEpicPROpened = "epic_pr_opened"
	EventBudgetAlert  = "budget_alert"
	EventTestPing     = "test_ping"
)

var validEvents = map[string]bool{
	EventNeedsHuman:   true,
	EventMergeFailed:  true,
	EventEpicPROpened: true,
	EventBudgetAlert:  true,
}

// NormalizeEvents validates and deduplicates webhook event subscriptions.
func NormalizeEvents(in []string) ([]string, error) {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		ev := strings.ToLower(strings.TrimSpace(raw))
		if ev == "" {
			continue
		}
		if !validEvents[ev] {
			return nil, fmt.Errorf("notify: unsupported webhook event %q", ev)
		}
		if !seen[ev] {
			seen[ev] = true
			out = append(out, ev)
		}
	}
	return out, nil
}

// DetectFormat identifies Slack, Discord, or generic JSON webhook targets.
func DetectFormat(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "json"
	}
	host := strings.ToLower(u.Hostname())
	p := strings.ToLower(u.Path)
	switch {
	case host == "hooks.slack.com" || host == "hooks.slack-gov.com":
		return "slack"
	case (host == "discord.com" || host == "discordapp.com") && strings.HasPrefix(p, "/api/webhooks/"):
		return "discord"
	default:
		return "json"
	}
}

// ValidateWebhookURL enforces https:// (http:// only with CADENCE_ALLOW_INSECURE_HOSTS=true)
// and blocks cloud metadata / private IP SSRF targets by default.
func ValidateWebhookURL(rawURL string) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", errors.New("notify: webhook URL is required")
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("notify: invalid webhook URL %q", rawURL)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !hostallow.InsecureEnabled() {
			return "", fmt.Errorf("notify: webhook URL must use https:// (set %s=true for local http testing)", hostallow.InsecureEnv)
		}
	default:
		return "", fmt.Errorf("notify: unsupported webhook URL scheme %q (only https)", scheme)
	}

	host := strings.ToLower(u.Hostname())
	if host == "" || host == "metadata.google.internal" || host == "169.254.169.254" {
		return "", fmt.Errorf("notify: webhook target host %q is forbidden", host)
	}
	if !hostallow.InsecureEnabled() {
		if host == "localhost" {
			return "", errors.New("notify: localhost webhook target rejected unless insecure hosts enabled")
		}
		if ip := net.ParseIP(host); ip != nil {
			if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
				return "", fmt.Errorf("notify: private/loopback webhook IP %q rejected", host)
			}
		}
	}
	return DetectFormat(rawURL), nil
}

// Message describes one outbound Cadence notification.
type Message struct {
	Event      string `json:"event"`
	ProjectKey string `json:"project_key"`
	EntityID   string `json:"entity_id,omitempty"`
	IssueKey   string `json:"issue_key,omitempty"`
	Title      string `json:"title"`
	Summary    string `json:"summary"`
	URL        string `json:"url,omitempty"`
	Severity   string `json:"severity,omitempty"` // "info" | "warning" | "error" | "success"
	Timestamp  string `json:"timestamp"`
}

// DeliveryResult summarizes one HTTP webhook delivery attempt.
type DeliveryResult struct {
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code"`
	Format     string `json:"format"`
	DeliveryID string `json:"delivery_id"`
}

// SignPayload computes sha256=<hex> HMAC-SHA256 signature for payload.
func SignPayload(secretKey string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secretKey))
	_, _ = mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func formatBody(format string, msg Message) ([]byte, error) {
	if msg.Timestamp == "" {
		msg.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	switch format {
	case "slack":
		header := fmt.Sprintf("[%s] %s", msg.ProjectKey, msg.Title)
		text := header + "\n" + msg.Summary
		if msg.URL != "" {
			text += "\n" + msg.URL
		}
		return json.Marshal(map[string]any{
			"text": text,
			"blocks": []map[string]any{
				{
					"type": "section",
					"text": map[string]string{
						"type": "mrkdwn",
						"text": fmt.Sprintf("*%s*\n%s", header, msg.Summary),
					},
				},
			},
		})
	case "discord":
		color := 0x0052CC
		switch msg.Severity {
		case "error":
			color = 0xDE350B
		case "warning":
			color = 0xFF8B00
		case "success":
			color = 0x00875A
		}
		embed := map[string]any{
			"title":       fmt.Sprintf("[%s] %s", msg.ProjectKey, msg.Title),
			"description": msg.Summary,
			"color":       color,
			"timestamp":   msg.Timestamp,
		}
		if msg.URL != "" {
			embed["url"] = msg.URL
		}
		return json.Marshal(map[string]any{
			"content": fmt.Sprintf("[%s] %s", msg.ProjectKey, msg.Title),
			"embeds":  []any{embed},
		})
	default:
		return json.Marshal(msg)
	}
}

// Deliver sends one formatted, optionally HMAC-signed webhook HTTP POST without
// following cross-host redirects.
func Deliver(ctx context.Context, webhookURL, signingSecret string, msg Message) (DeliveryResult, error) {
	format, err := ValidateWebhookURL(webhookURL)
	if err != nil {
		return DeliveryResult{}, err
	}
	body, err := formatBody(format, msg)
	if err != nil {
		return DeliveryResult{}, err
	}
	deliveryID := uuid.NewString()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(webhookURL), bytes.NewReader(body))
	if err != nil {
		return DeliveryResult{}, fmt.Errorf("notify: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "cadence-webhook/1.0")
	req.Header.Set("X-Cadence-Event", msg.Event)
	req.Header.Set("X-Cadence-Delivery", deliveryID)
	if strings.TrimSpace(signingSecret) != "" {
		req.Header.Set("X-Cadence-Signature-256", SignPayload(strings.TrimSpace(signingSecret), body))
	}

	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return DeliveryResult{Format: format, DeliveryID: deliveryID}, fmt.Errorf("notify: deliver webhook: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))

	res := DeliveryResult{
		OK:         resp.StatusCode >= 200 && resp.StatusCode < 300,
		StatusCode: resp.StatusCode,
		Format:     format,
		DeliveryID: deliveryID,
	}
	if !res.OK {
		return res, fmt.Errorf("notify: webhook returned HTTP %d", resp.StatusCode)
	}
	return res, nil
}

// Dispatcher listens to Cadence's EventBus and delivers configured per-project
// outbound webhooks asynchronously.
type Dispatcher struct {
	store  *store.Store
	bus    *events.Bus
	encKey []byte
}

func NewDispatcher(st *store.Store, bus *events.Bus, encKey []byte) *Dispatcher {
	return &Dispatcher{store: st, bus: bus, encKey: encKey}
}

func (d *Dispatcher) Start(ctx context.Context) {
	ch, unsub := d.bus.Subscribe("")
	go func() {
		defer unsub()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				if ev.ProjectID == "" {
					continue
				}
				go d.handleEvent(ctx, ev)
			}
		}
	}()
}

func (d *Dispatcher) handleEvent(ctx context.Context, ev events.Event) {
	proj, err := d.store.GetProjectByKeyOrID(ctx, ev.ProjectID)
	if err != nil || strings.TrimSpace(proj.WebhookURL) == "" {
		return
	}

	msg, ok := buildEventMessage(proj, ev)
	if !ok || !containsEvent(proj.WebhookEvents, msg.Event) {
		return
	}

	var signingSecret string
	if proj.WebhookSecretEncrypted != "" && len(d.encKey) == 32 {
		if pt, decErr := secret.Decrypt(proj.WebhookSecretEncrypted, d.encKey); decErr == nil {
			signingSecret = pt
		}
	}

	deliverCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	res, err := Deliver(deliverCtx, proj.WebhookURL, signingSecret, msg)
	result := "allowed"
	reason := fmt.Sprintf("delivered %s (%s, HTTP %d)", msg.Event, res.Format, res.StatusCode)
	if err != nil {
		result = "error"
		reason = fmt.Sprintf("webhook %s failed: %v", msg.Event, err)
	}
	_ = d.store.RecordAuditEvent(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		ProjectID: proj.ID,
		ActorType: "system",
		ActorID:   "webhook-dispatcher",
		Action:    "webhook_deliver",
		Host:      hostallow.HostFromRepoURL(proj.WebhookURL),
		Result:    result,
		Reason:    reason,
	})
}

func containsEvent(list []string, target string) bool {
	for _, item := range list {
		if strings.EqualFold(strings.TrimSpace(item), target) {
			return true
		}
	}
	return false
}

func buildEventMessage(proj store.Project, ev events.Event) (Message, bool) {
	now := time.Now().UTC().Format(time.RFC3339)
	switch ev.Type {
	case "issue.updated":
		iss, ok := ev.Payload.(store.Issue)
		if !ok {
			return Message{}, false
		}
		if iss.MergeState == domain.MergeFailed {
			return Message{
				Event:      EventMergeFailed,
				ProjectKey: proj.Key,
				EntityID:   iss.ID,
				IssueKey:   iss.Key,
				Title:      fmt.Sprintf("Merge failed on %s: %s", iss.Key, iss.Title),
				Summary:    firstNonEmptyStr(iss.HumanReason, "Merge queue test/integration check failed."),
				Severity:   "error",
				Timestamp:  now,
			}, true
		}
		if iss.NeedsHuman || iss.Status == domain.StatusEscalated {
			return Message{
				Event:      EventNeedsHuman,
				ProjectKey: proj.Key,
				EntityID:   iss.ID,
				IssueKey:   iss.Key,
				Title:      fmt.Sprintf("Human attention needed on %s: %s", iss.Key, iss.Title),
				Summary:    firstNonEmptyStr(iss.HumanReason, "Issue escalated to Needs Review inbox."),
				Severity:   "warning",
				Timestamp:  now,
			}, true
		}
	case "pre_qa.failed":
		iss, ok := ev.Payload.(store.Issue)
		if !ok {
			return Message{}, false
		}
		return Message{
			Event:      EventMergeFailed,
			ProjectKey: proj.Key,
			EntityID:   iss.ID,
			IssueKey:   iss.Key,
			Title:      fmt.Sprintf("Pre-QA verification failed on %s", iss.Key),
			Summary:    fmt.Sprintf("Deterministic build/test check failed on %s (%s). Returned to developer without wasting a QA run.", iss.Key, iss.Title),
			Severity:   "warning",
			Timestamp:  now,
		}, true
	case "epic.updated":
		ep, ok := ev.Payload.(store.Epic)
		if !ok || ep.Status != "pr_open" || ep.PRURL == "" {
			return Message{}, false
		}
		return Message{
			Event:      EventEpicPROpened,
			ProjectKey: proj.Key,
			EntityID:   ep.ID,
			Title:      fmt.Sprintf("Epic PR opened for %s: %s", ep.Key, ep.Title),
			Summary:    fmt.Sprintf("Consolidated Pull Request #%d is ready for review: %s", ep.PRNumber, ep.PRURL),
			URL:        ep.PRURL,
			Severity:   "success",
			Timestamp:  now,
		}, true
	case "budget.alert":
		return Message{
			Event:      EventBudgetAlert,
			ProjectKey: proj.Key,
			EntityID:   ev.EntityID,
			Title:      fmt.Sprintf("Budget alert triggered in %s", proj.Key),
			Summary:    "An issue or project reached its configured USD budget threshold.",
			Severity:   "warning",
			Timestamp:  now,
		}, true
	}
	return Message{}, false
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
