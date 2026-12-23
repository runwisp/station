package notifyx

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// webhookPayload is the generic webhook's body. title and body came first, and
// receivers rely on them.
type webhookPayload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	Event
}

func (s *Sender) deliverWebhook(ctx context.Context, n domain.Notifier, fields map[string]string, m Message) error {
	target := fields["url"]
	if target == "" {
		return fmt.Errorf("webhook %s: missing url", n.ID)
	}
	raw, err := json.Marshal(webhookPayload{Title: m.Title, Body: m.Body(), Event: m.Event})
	if err != nil {
		return err
	}
	// Custom headers ride under "header.<Name>" keys, sealed with the secrets
	// (older rows may still hold them in config).
	headers := http.Header{}
	for k, v := range fields {
		if name, ok := strings.CutPrefix(k, "header."); ok && name != "" {
			headers.Set(name, v)
		}
	}
	if secret := fields["signing_secret"]; secret != "" {
		if err := sign(headers, secret, m.Event.ID, time.Now(), raw); err != nil {
			return fmt.Errorf("webhook %s: %w", n.ID, err)
		}
	}
	return s.post(ctx, target, raw, headers)
}

// sign sets the Standard Webhooks headers (https://www.standardwebhooks.com):
// an HMAC-SHA256 over the id, the time of this attempt and the body.
func sign(h http.Header, secret, id string, at time.Time, body []byte) error {
	key, err := SigningKey(secret)
	if err != nil {
		return err
	}
	ts := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	h.Set("webhook-id", id)
	h.Set("webhook-timestamp", ts)
	h.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return nil
}

// SigningKey decodes a webhook signing secret: "whsec_" and 24 to 64
// base64-encoded bytes.
func SigningKey(secret string) ([]byte, error) {
	enc, ok := strings.CutPrefix(secret, "whsec_")
	key, err := base64.StdEncoding.DecodeString(enc)
	if !ok || err != nil || len(key) < 24 || len(key) > 64 {
		return nil, errors.New("the signing secret is not whsec_ and 24 to 64 base64-encoded bytes")
	}
	return key, nil
}
