package notifyx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
)

func TestPublicOnlyBlocksInternalRanges(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254",
		"100.64.0.1", "0.0.0.0", "::1", "fd00:ec2::254", "fe80::1", "::ffff:127.0.0.1",
		"::7f00:1", "2001:0:4136:e378:8000:63bf:3fff:fdd2", "240.0.0.1", "fec0::1",
		// NAT64 and 6to4 are judged by the IPv4 address they embed.
		"64:ff9b::7f00:1", "64:ff9b::a01:203", "64:ff9b:1::a9fe:a9fe", "2002:7f00:1::", "2002:c0a8:101::",
	}
	for _, ip := range blocked {
		err := publicOnly("tcp", "["+ip+"]:80", nil)
		if !errors.Is(err, errPrivateAddr) {
			t.Errorf("%s: err = %v, want blocked", ip, err)
		} else if strings.Contains(err.Error(), ip) {
			t.Errorf("%s: refusal names the address: %v", ip, err)
		}
	}
	for _, ip := range []string{"1.1.1.1", "2606:4700:4700::1111", "64:ff9b::808:808", "64:ff9b:1::101:101", "2002:808:808::1"} {
		if err := publicOnly("tcp", "["+ip+"]:443", nil); err != nil {
			t.Errorf("%s: unexpectedly blocked: %v", ip, err)
		}
	}
}

func TestSenderRefusesLoopbackUnlessAllowed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	n := domain.Notifier{ID: "n", Type: domain.NotifierWebhook}
	fields := map[string]string{"url": srv.URL}

	if err := NewSender("", false, config.SMTPConfig{}).Deliver(context.Background(), n, fields, testMessage(domain.SevInfo, "t", "b")); !errors.Is(err, errPrivateAddr) {
		t.Fatalf("guarded deliver err = %v, want errPrivateAddr", err)
	}
	if err := NewSender("", true, config.SMTPConfig{}).Deliver(context.Background(), n, fields, testMessage(domain.SevInfo, "t", "b")); err != nil {
		t.Fatalf("opt-out deliver: %v", err)
	}
}

func TestHTTPClientIgnoresProxyOnlyWhileGuarded(t *testing.T) {
	if newHTTPClient(false).Transport.(*http.Transport).Proxy != nil {
		t.Error("guarded client honors the proxy env, which would bypass the address check")
	}
	if newHTTPClient(true).Transport.(*http.Transport).Proxy == nil {
		t.Error("unguarded client dropped the proxy env")
	}
}

func TestPublicHost(t *testing.T) {
	for host, want := range map[string]bool{
		"hooks.slack.com":      true,
		"example.com:8443":     true,
		"8.8.8.8":              true,
		"localhost":            false,
		"LOCALHOST:8080":       false,
		"api.localhost":        false,
		"127.0.0.1:9000":       false,
		"10.1.2.3":             false,
		"169.254.169.254":      false,
		"[::1]:80":             false,
		"[64:ff9b::a00:1]":     false,
		"[::ffff:192.168.1.1]": false,
	} {
		if got := PublicHost(host); got != want {
			t.Errorf("PublicHost(%q) = %v, want %v", host, got, want)
		}
	}
}
