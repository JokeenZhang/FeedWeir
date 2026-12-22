package db

import (
	"context"
	"testing"
)

func TestNormalizeClipURL(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{
			name:  "strip tracking params and fragment",
			input: "HTTPS://Example.COM/post?utm_source=x&b=2&fbclid=abc&a=1&gclid=zzz#section-2",
			want:  "https://example.com/post?a=1&b=2",
		},
		{
			name:  "strip spm and share_source",
			input: "https://blog.example.com/article?spm=1.2.3&share_source=wechat&id=42",
			want:  "https://blog.example.com/article?id=42",
		},
		{
			name:  "preserve clean url",
			input: "https://example.com/clean",
			want:  "https://example.com/clean",
		},
		{
			name:  "preserve semantic from param",
			input: "https://example.com/archive?from=2026-01-01&utm_source=x",
			want:  "https://example.com/archive?from=2026-01-01",
		},
		{
			name:    "reject javascript scheme",
			input:   "javascript:alert(1)",
			wantErr: true,
		},
		{
			name:    "reject empty host",
			input:   "https:///no-host",
			wantErr: true,
		},
		{
			name:    "reject crlf",
			input:   "https://example.com/\r\nfoo",
			wantErr: true,
		},
		{
			name:    "reject embedded credentials",
			input:   "https://user:pass@example.com/post",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeClipURL(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %q", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeClipURL(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestEnsureClipperFeedIsolationAndRestore(t *testing.T) {
	ctx := context.Background()
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	if _, err := store.DB.ExecContext(ctx, `INSERT INTO users(username, password_hash, role) VALUES ('alice', 'h', 'admin'), ('bob', 'h', 'user')`); err != nil {
		t.Fatal(err)
	}
	var aliceID, bobID int64
	_ = store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'alice'`).Scan(&aliceID)
	_ = store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username = 'bob'`).Scan(&bobID)

	a1, err := store.EnsureClipperFeed(ctx, aliceID)
	if err != nil {
		t.Fatal(err)
	}
	a2, err := store.EnsureClipperFeed(ctx, aliceID)
	if err != nil {
		t.Fatal(err)
	}
	if a1 != a2 {
		t.Fatalf("expected idempotent clipper feed id for alice, got %d vs %d", a1, a2)
	}

	b1, err := store.EnsureClipperFeed(ctx, bobID)
	if err != nil {
		t.Fatal(err)
	}
	if b1 == a1 {
		t.Fatalf("expected distinct clipper feed id per user, both %d", a1)
	}

	// Simulate soft-unsubscribe and confirm EnsureClipperFeed restores it cleanly.
	if err := store.UnsubscribeFeedKeepData(ctx, aliceID, a1); err != nil {
		t.Fatal(err)
	}
	a3, err := store.EnsureClipperFeed(ctx, aliceID)
	if err != nil {
		t.Fatal(err)
	}
	if a3 != a1 {
		t.Fatalf("expected restored clipper feed id %d, got %d", a1, a3)
	}
	var unsubCount int
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM feeds WHERE id = ? AND unsubscribed_at IS NULL`, a1).Scan(&unsubCount); err != nil {
		t.Fatal(err)
	}
	if unsubCount != 1 {
		t.Fatalf("expected restored clipper feed to be active")
	}
}
