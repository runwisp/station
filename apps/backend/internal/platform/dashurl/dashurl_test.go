package dashurl

import (
	"context"
	"io"
	"log/slog"
	"testing"
)

type memStore struct{ url string }

func (m *memStore) DashURL(context.Context) (string, error)        { return m.url, nil }
func (m *memStore) SetDashURL(_ context.Context, url string) error { m.url = url; return nil }

func TestLearn(t *testing.T) {
	store := &memStore{url: "https://old.example"}
	u := New("", store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := u.Load(context.Background()); err != nil || u.Get() != "https://old.example" {
		t.Fatalf("Load: %q %v", u.Get(), err)
	}
	learn := func(origin string) { u.Learn(WithRequestOrigin(context.Background(), origin)) }

	learn("https://new.example")
	if u.Get() != "https://new.example" || store.url != "https://new.example" {
		t.Fatalf("after learn: get=%q stored=%q", u.Get(), store.url)
	}
	learn("http://localhost:8787")
	if u.Get() != "https://new.example" {
		t.Fatalf("loopback replaced a public origin: %q", u.Get())
	}
	u.Learn(context.Background())
	if u.Get() != "https://new.example" {
		t.Fatalf("request without origin changed it: %q", u.Get())
	}

	pinned := New("https://env.example", nil, nil)
	pinned.Learn(WithRequestOrigin(context.Background(), "https://other.example"))
	if pinned.Get() != "https://env.example" {
		t.Fatalf("env not pinned: %q", pinned.Get())
	}

	fresh := New("", &memStore{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	fresh.Learn(WithRequestOrigin(context.Background(), "http://localhost:8787"))
	if fresh.Get() != "http://localhost:8787" {
		t.Fatalf("loopback not learned when nothing is known: %q", fresh.Get())
	}
	var nilURL *URL
	nilURL.Learn(context.Background())
	if nilURL.Get() != "" {
		t.Fatal("nil URL")
	}
}
