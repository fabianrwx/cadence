package notify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/fabianrwx/cadence/internal/domain"
	"github.com/fabianrwx/cadence/internal/events"
	"github.com/fabianrwx/cadence/internal/secret"
	"github.com/fabianrwx/cadence/internal/store"
)

func TestAdversarial_WebhookURLValidationBlocksSSRF(t *testing.T) {
	t.Setenv("CADENCE_ALLOW_INSECURE_HOSTS", "")
	badURLs := []string{
		"http://hooks.slack.com/services/T0/B0/XX",
		"file:///etc/passwd",
		"https://169.254.169.254/latest/meta-data",
		"https://metadata.google.internal/computeMetadata/v1/",
		"https://127.0.0.1:8080/internal/git-credential",
		"https://localhost/api/projects",
		"https://10.0.0.5/admin",
		"https://192.168.1.1/hook",
	}
	for _, u := range badURLs {
		if _, err := ValidateWebhookURL(u); err == nil {
			t.Fatalf("CRITICAL: expected ValidateWebhookURL to reject SSRF/insecure URL %q", u)
		}
	}

	if f, err := ValidateWebhookURL("https://hooks.slack.com/services/T1/B1/SEC"); err != nil || f != "slack" {
		t.Fatalf("expected slack format, got %q err=%v", f, err)
	}
	if f, err := ValidateWebhookURL("https://discord.com/api/webhooks/123/abc"); err != nil || f != "discord" {
		t.Fatalf("expected discord format, got %q err=%v", f, err)
	}
	if f, err := ValidateWebhookURL("https://ops.example.com/cadence-hook"); err != nil || f != "json" {
		t.Fatalf("expected json format, got %q err=%v", f, err)
	}
}

func TestWebhookSignedDeliveryRedirectBlockAndDispatcher(t *testing.T) {
	t.Setenv("CADENCE_ALLOW_INSECURE_HOSTS", "true")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const signingSecret = "whsec_test_hmac_secret_123"
	var verified atomic.Bool
	var receivedEvent atomic.Value
	doneCh := make(chan struct{}, 2)

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		wantSig := SignPayload(signingSecret, body)
		if r.Header.Get("X-Cadence-Signature-256") == wantSig && strings.Contains(string(body), "WHK") {
			verified.Store(true)
			receivedEvent.Store(r.Header.Get("X-Cadence-Event"))
		}
		w.WriteHeader(http.StatusOK)
		select {
		case doneCh <- struct{}{}:
		default:
		}
	}))
	defer receiver.Close()

	// Redirect server must NOT be followed (prevents redirect SSRF).
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, receiver.URL, http.StatusFound)
	}))
	defer redirector.Close()
	if res, err := Deliver(ctx, redirector.URL, signingSecret, Message{Event: EventTestPing, ProjectKey: "WHK", Title: "Ping", Summary: "Test"}); err == nil || res.StatusCode != http.StatusFound {
		t.Fatalf("expected redirect webhook to be rejected without following, got res=%+v err=%v", res, err)
	}

	// Direct signed delivery succeeds with verified HMAC signature.
	res, err := Deliver(ctx, receiver.URL, signingSecret, Message{
		Event:      EventTestPing,
		ProjectKey: "WHK",
		Title:      "Test Ping",
		Summary:    "Hello Cadence",
	})
	if err != nil || !res.OK || res.StatusCode != 200 {
		t.Fatalf("Deliver failed: res=%+v err=%v", res, err)
	}
	if !verified.Load() || receivedEvent.Load() != EventTestPing {
		t.Fatalf("HMAC signature or event header verification failed")
	}

	// Dispatcher listens on EventBus and delivers needs_human asynchronously.
	verified.Store(false)
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	encKey, _ := secret.DeriveKey("notify-test-key")
	ct, err := secret.Encrypt(signingSecret, encKey)
	if err != nil {
		t.Fatal(err)
	}
	proj, err := st.CreateProject(ctx, store.Project{
		ID:                     uuid.NewString(),
		Key:                    "WHK",
		Slug:                   "whk",
		Name:                   "Webhook Test",
		WebhookURL:             receiver.URL,
		WebhookSecretEncrypted: ct,
		WebhookEvents:          []string{EventNeedsHuman},
	})
	if err != nil {
		t.Fatal(err)
	}

	bus := events.NewBus()
	d := NewDispatcher(st, bus, encKey)
	d.Start(ctx)
	time.Sleep(30 * time.Millisecond)

	// Drain previous signal from direct Deliver call.
	for len(doneCh) > 0 {
		<-doneCh
	}

	bus.Publish(events.Event{
		Type:      "issue.updated",
		ProjectID: proj.ID,
		EntityID:  "iss-1",
		Payload: store.Issue{
			ID:          "iss-1",
			Key:         "WHK-1",
			Title:       "Needs human approval",
			Status:      domain.StatusEscalated,
			NeedsHuman:  true,
			HumanReason: "Migration touches users table",
		},
	})

	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for async webhook delivery")
	}
	if !verified.Load() || receivedEvent.Load() != EventNeedsHuman {
		t.Fatalf("expected verified needs_human webhook delivery, got event=%v", receivedEvent.Load())
	}
}
