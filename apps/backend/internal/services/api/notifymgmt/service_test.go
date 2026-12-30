package notifymgmt

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/testutil/orgfake"

	"github.com/runwisp/station-backend/internal/platform/secretbox"
)

func newService(t *testing.T, repo Repo) *Service {
	t.Helper()
	key := make([]byte, 32)
	box, err := secretbox.New(key)
	if err != nil {
		t.Fatalf("secretbox: %v", err)
	}
	return New(repoFor{repo: repo}, box, nil, nil)
}

func TestCreateNotifierSealsSecretsAndHidesValues(t *testing.T) {
	repo := orgfake.NewNotifyRepo()
	svc := newService(t, repo)
	ctx := context.Background()

	n, err := svc.CreateNotifier(ctx, CreateNotifierInput{
		OrgID:   "org1",
		Type:    "slack",
		Enabled: true,
		Fields:  map[string]string{"webhook_url": "https://hooks.slack.com/secret", "channel": "#ops"},
	})
	if err != nil {
		t.Fatalf("CreateNotifier: %v", err)
	}
	// The returned object must not leak the secret.
	if n.Secrets != nil || n.SecretEnc != "" {
		t.Fatal("CreateNotifier returned secret material")
	}
	if len(n.SecretKeys) != 1 || n.SecretKeys[0] != "webhook_url" {
		t.Fatalf("SecretKeys = %v, want [webhook_url]", n.SecretKeys)
	}
	if n.Config["channel"] != "#ops" {
		t.Fatalf("config channel = %q", n.Config["channel"])
	}
	// Stored row must have a sealed (non-plaintext) blob.
	stored := repo.Notifiers[n.ID]
	if stored.SecretEnc == "" || stored.SecretEnc == "https://hooks.slack.com/secret" {
		t.Fatalf("stored SecretEnc not sealed: %q", stored.SecretEnc)
	}
}

func TestCreateNotifierMissingRequiredField(t *testing.T) {
	svc := newService(t, orgfake.NewNotifyRepo())
	_, err := svc.CreateNotifier(context.Background(), CreateNotifierInput{
		OrgID:  "org1",
		Type:   "slack",
		Fields: map[string]string{"channel": "#ops"}, // missing webhook_url
	})
	if !errors.Is(err, ErrMissingField) {
		t.Fatalf("err = %v, want ErrMissingField", err)
	}
}

func TestCreateNotifierNtfyTopic(t *testing.T) {
	svc := newService(t, orgfake.NewNotifyRepo())
	create := func(topic string) error {
		_, err := svc.CreateNotifier(context.Background(), CreateNotifierInput{
			OrgID: "org1", Type: "ntfy", Fields: map[string]string{"topic": topic},
		})
		return err
	}
	if err := create("ops/../x"); !errors.Is(err, ErrInvalidField) {
		t.Fatalf("bad topic: err = %v, want ErrInvalidField", err)
	}
	if err := create("ops-alerts_1"); err != nil {
		t.Fatalf("good topic: %v", err)
	}
}

func TestCreateNotifierCredentialShape(t *testing.T) {
	svc := newService(t, orgfake.NewNotifyRepo())
	const key = "0123456789abcdef0123456789ABCDEF"
	hook := "https://hooks.example.com/x"
	for _, c := range []struct {
		typ    string
		fields map[string]string
		ok     bool
	}{
		{"pagerduty", map[string]string{"routing_key": key}, true},
		{"pagerduty", map[string]string{"routing_key": key, "region": "eu"}, true},
		{"pagerduty", map[string]string{"routing_key": key, "region": "moon"}, false},
		{"pagerduty", map[string]string{"routing_key": "u+an-api-key"}, false},
		{"teams", map[string]string{"webhook_url": "https://prod-1.westeurope.logic.azure.com:443/workflows/x?sig=s"}, true},
		{"teams", map[string]string{"webhook_url": "https://acme.webhook.office.com/webhookb2/x"}, false}, // retired connector
		{"webhook", map[string]string{"url": hook, "signing_secret": "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"}, true},
		{"webhook", map[string]string{"url": hook, "signing_secret": "hunter2"}, false},
		{"webhook", map[string]string{"url": hook, "signing_secret": "whsec_aHVudGVyMg=="}, false}, // too short
	} {
		n, err := svc.CreateNotifier(context.Background(), CreateNotifierInput{OrgID: "org1", Type: c.typ, Fields: c.fields})
		if c.ok && err != nil || !c.ok && !errors.Is(err, ErrInvalidField) {
			t.Errorf("%s %v: err = %v, want ok %v", c.typ, c.fields, err, c.ok)
		}
		for _, k := range []string{"routing_key", "webhook_url", "signing_secret", "url"} {
			if _, leaked := n.Config[k]; leaked {
				t.Errorf("%s: %s returned in config", c.typ, k)
			}
		}
	}
}

func TestCreateNotifierRejectsNonHTTPURL(t *testing.T) {
	svc := newService(t, orgfake.NewNotifyRepo())
	create := func(u string) error {
		_, err := svc.CreateNotifier(context.Background(), CreateNotifierInput{
			OrgID: "org1", Type: "webhook", Fields: map[string]string{"url": u},
		})
		return err
	}
	for _, u := range []string{"file:///etc/passwd", "gopher://x", "not a url"} {
		if err := create(u); !errors.Is(err, ErrInvalidField) {
			t.Errorf("%q: err = %v, want ErrInvalidField", u, err)
		}
	}
	if err := create("https://hooks.example.com/x"); err != nil {
		t.Fatalf("good url: %v", err)
	}
}

func TestCreateNotifierRejectsPrivateAddress(t *testing.T) {
	svc := newService(t, orgfake.NewNotifyRepo())
	create := func(typ, field, u string) error {
		fields := map[string]string{field: u}
		if typ == "gotify" {
			fields["token"] = "t"
		}
		_, err := svc.CreateNotifier(context.Background(), CreateNotifierInput{OrgID: "org1", Type: typ, Fields: fields})
		return err
	}
	for _, c := range [][3]string{
		{"webhook", "url", "http://127.0.0.1:9000/hook"},
		{"slack", "webhook_url", "http://localhost/x"},
		{"gotify", "url", "http://192.168.1.10"},
	} {
		if err := create(c[0], c[1], c[2]); !errors.Is(err, ErrInvalidField) {
			t.Errorf("%v: err = %v, want ErrInvalidField", c, err)
		}
	}
	svc.SetAllowPrivate(true)
	if err := create("webhook", "url", "http://127.0.0.1:9000/hook"); err != nil {
		t.Fatalf("allowed private: %v", err)
	}
}

func TestCreateNotifierUnknownType(t *testing.T) {
	svc := newService(t, orgfake.NewNotifyRepo())
	_, err := svc.CreateNotifier(context.Background(), CreateNotifierInput{OrgID: "o", Type: "pager"})
	if !errors.Is(err, ErrInvalidType) {
		t.Fatalf("err = %v, want ErrInvalidType", err)
	}
}

func TestUpdateNotifierPreservesSecretWhenOmitted(t *testing.T) {
	repo := orgfake.NewNotifyRepo()
	svc := newService(t, repo)
	ctx := context.Background()

	created, err := svc.CreateNotifier(ctx, CreateNotifierInput{
		OrgID: "o", Type: "telegram", Enabled: true,
		Fields: map[string]string{"bot_token": "12345:secret", "chat_id": "42"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	sealedBefore := repo.Notifiers[created.ID].SecretEnc

	// Update without supplying bot_token: it must be preserved.
	updated, err := svc.UpdateNotifier(ctx, UpdateNotifierInput{
		OrgID: "o", ID: created.ID, Enabled: false,
		Fields: map[string]string{"chat_id": "99"},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Enabled {
		t.Fatal("enabled not updated")
	}
	if updated.Config["chat_id"] != "99" {
		t.Fatalf("chat_id = %q", updated.Config["chat_id"])
	}
	if len(updated.SecretKeys) != 1 || updated.SecretKeys[0] != "bot_token" {
		t.Fatalf("SecretKeys = %v, want [bot_token]", updated.SecretKeys)
	}
	// The sealed blob changes (re-encrypted) but must still decrypt to the token.
	box := svc.box
	pt, err := box.Open(repo.Notifiers[created.ID].SecretEnc)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if pt == "" || pt == sealedBefore {
		t.Fatalf("preserved secret blob looks wrong: %q", pt)
	}
}

func TestWebhookHeadersAreSecret(t *testing.T) {
	repo := orgfake.NewNotifyRepo()
	svc := newService(t, repo)
	ctx := context.Background()
	const url = "https://hooks.example.com/x"

	created, err := svc.CreateNotifier(ctx, CreateNotifierInput{
		OrgID: "o", Type: "webhook",
		Fields: map[string]string{"url": url, "header.Authorization": "Bearer t", "header.X-Env": "prod"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, ok := created.Config["header.Authorization"]; ok {
		t.Fatalf("header returned in config: %v", created.Config)
	}
	want := []string{"header.Authorization", "header.X-Env", "url"}
	if !slices.Equal(created.SecretKeys, want) {
		t.Fatalf("secret keys = %v, want %v", created.SecretKeys, want)
	}

	// Authorization sent blank keeps its value; X-Env not sent is removed.
	if _, err := svc.UpdateNotifier(ctx, UpdateNotifierInput{
		OrgID: "o", ID: created.ID, Fields: map[string]string{"header.Authorization": ""},
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	got, err := svc.openSecrets(repo.Notifiers[created.ID].SecretEnc)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got, map[string]string{"url": url, "header.Authorization": "Bearer t"}) {
		t.Fatalf("secrets after update = %v", got)
	}
}

// Pointing a channel somewhere else needs its stored secrets entered again:
// otherwise an admin who can't read them could send them to their own server.
func TestUpdateNotifierDestinationChangeNeedsSecrets(t *testing.T) {
	repo := orgfake.NewNotifyRepo()
	svc := newService(t, repo)
	ctx := context.Background()

	created, err := svc.CreateNotifier(ctx, CreateNotifierInput{
		OrgID: "o", Type: "gotify", Enabled: true,
		Fields: map[string]string{"url": "https://gotify.example.com", "token": "app-secret"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	update := func(fields map[string]string) error {
		_, err := svc.UpdateNotifier(ctx, UpdateNotifierInput{OrgID: "o", ID: created.ID, Enabled: true, Fields: fields})
		return err
	}
	if err := update(map[string]string{"url": "https://attacker.example.net"}); !errors.Is(err, ErrMissingField) {
		t.Fatalf("new url without the token: err = %v, want ErrMissingField", err)
	}
	if err := update(map[string]string{"url": "https://gotify.example.com"}); err != nil {
		t.Fatalf("same url, token kept: %v", err)
	}
	if err := update(map[string]string{"url": "https://other.example.net", "token": "new-secret"}); err != nil {
		t.Fatalf("new url with a new token: %v", err)
	}

	pd, err := svc.CreateNotifier(ctx, CreateNotifierInput{
		OrgID: "o", Type: "pagerduty", Enabled: true,
		Fields: map[string]string{"routing_key": "0123456789abcdef0123456789abcdef"},
	})
	if err != nil {
		t.Fatalf("create pagerduty: %v", err)
	}
	if _, err := svc.UpdateNotifier(ctx, UpdateNotifierInput{OrgID: "o", ID: pd.ID, Enabled: true,
		Fields: map[string]string{"region": "eu"}}); !errors.Is(err, ErrMissingField) {
		t.Fatalf("new region without the key: err = %v, want ErrMissingField", err)
	}

	// A webhook's url is itself sealed; its headers and signing secret follow it.
	hook, err := svc.CreateNotifier(ctx, CreateNotifierInput{
		OrgID: "o", Type: "webhook", Enabled: true,
		Fields: map[string]string{"url": "https://hooks.example.com/a", "header.Authorization": "Bearer x"},
	})
	if err != nil {
		t.Fatalf("create webhook: %v", err)
	}
	_, err = svc.UpdateNotifier(ctx, UpdateNotifierInput{OrgID: "o", ID: hook.ID, Enabled: true,
		Fields: map[string]string{"url": "https://attacker.example.net/x", "header.Authorization": ""}})
	if !errors.Is(err, ErrMissingField) {
		t.Fatalf("new webhook url keeping the header: err = %v, want ErrMissingField", err)
	}
	signed, err := svc.CreateNotifier(ctx, CreateNotifierInput{
		OrgID: "o", Type: "webhook", Enabled: true,
		Fields: map[string]string{"url": "https://hooks.example.com/a", "signing_secret": "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"},
	})
	if err != nil {
		t.Fatalf("create signed webhook: %v", err)
	}
	if _, err := svc.UpdateNotifier(ctx, UpdateNotifierInput{OrgID: "o", ID: signed.ID, Enabled: true,
		Fields: map[string]string{"url": "https://attacker.example.net/x"}}); !errors.Is(err, ErrMissingField) {
		t.Fatalf("new webhook url keeping the signing secret: err = %v, want ErrMissingField", err)
	}
	if _, err := svc.UpdateNotifier(ctx, UpdateNotifierInput{OrgID: "o", ID: hook.ID, Enabled: true,
		Fields: map[string]string{"url": "", "header.Authorization": ""}}); err != nil {
		t.Fatalf("unchanged webhook: %v", err)
	}
}

func TestSetMuteNeedsItsTarget(t *testing.T) {
	repo := orgfake.NewNotifyRepo()
	repo.Tasks = map[string]domain.Task{"t1": {ID: "t1"}}
	repo.Runners = map[string]domain.Runner{"r1": {ID: "r1"}}
	svc := newService(t, repo)
	for m, want := range map[domain.NotificationMute]error{
		{Kind: domain.NotificationMuteTask, TargetID: "t1"}:   nil,
		{Kind: domain.NotificationMuteRunner, TargetID: "r1"}: nil,
		{Kind: domain.NotificationMuteTask, TargetID: "r1"}:   ErrMuteTargetNotFound,
		{Kind: domain.NotificationMuteRunner, TargetID: "x"}:  ErrMuteTargetNotFound,
	} {
		if err := svc.SetMute(t.Context(), "org1", m, true); !errors.Is(err, want) {
			t.Errorf("mute %+v: err = %v, want %v", m, err, want)
		}
		if err := svc.SetMute(t.Context(), "org1", m, false); err != nil {
			t.Errorf("unmute %+v: %v", m, err)
		}
	}
}
