package db

import (
	"context"
	"testing"
)

func TestPublicIDCodecRoundTripAndIsolation(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()
	ctx := context.Background()

	ids := []int64{1, 2, 84, 2524, 999999999, publicIDMaxID}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		tok := store.EncodeEntryPublicID(ctx, 7, id)
		if !IsPublicIDFormat(PublicIDKindEntry, tok) {
			t.Fatalf("invalid entry token format for id=%d: %q", id, tok)
		}
		if seen[tok] {
			t.Fatalf("duplicate entry token for id=%d: %q", id, tok)
		}
		seen[tok] = true
		got, ok := store.DecodeEntryPublicID(ctx, 7, tok)
		if !ok || got != id {
			t.Fatalf("entry decode mismatch for id=%d: got=%d ok=%v", id, got, ok)
		}
		// Cross-user decode must fail.
		if _, otherOK := store.DecodeEntryPublicID(ctx, 8, tok); otherOK {
			t.Fatalf("expected cross-user entry decode failure for id=%d tok=%q", id, tok)
		}
		// Cross-kind decode must fail.
		if _, kindOK := store.DecodeFeedPublicID(ctx, 7, tok); kindOK {
			t.Fatalf("expected cross-kind decode failure for tok=%q", tok)
		}
		// Single-char tampering must fail.
		chars := []byte(tok)
		if chars[5] == 'A' {
			chars[5] = 'B'
		} else {
			chars[5] = 'A'
		}
		if _, tamperOK := store.DecodeEntryPublicID(ctx, 7, string(chars)); tamperOK {
			t.Fatalf("expected tampered token rejected: orig=%q tampered=%q", tok, string(chars))
		}
	}

	// Sequential IDs must not produce sequential tokens.
	t1 := store.EncodeEntryPublicID(ctx, 1, 1)
	t2 := store.EncodeEntryPublicID(ctx, 1, 2)
	if t1[:9] == t2[:9] {
		t.Fatalf("expected non-sequential tokens for id 1 and 2, got %q and %q", t1, t2)
	}

	// Feed tokens round-trip and isolate users.
	ft := store.EncodeFeedPublicID(ctx, 3, 84)
	if !IsPublicIDFormat(PublicIDKindFeed, ft) {
		t.Fatalf("invalid feed token format: %q", ft)
	}
	if fid, ok := store.DecodeFeedPublicID(ctx, 3, ft); !ok || fid != 84 {
		t.Fatalf("feed decode mismatch: got=%d ok=%v", fid, ok)
	}
	if _, ok := store.DecodeFeedPublicID(ctx, 4, ft); ok {
		t.Fatalf("expected cross-user feed decode failure for %q", ft)
	}

	// Out-of-range IDs return empty token.
	if tok := store.EncodeEntryPublicID(ctx, 1, publicIDMaxID+1); tok != "" {
		t.Fatalf("expected empty token for out-of-range id, got %q", tok)
	}
	if tok := store.EncodeEntryPublicID(ctx, 1, 0); tok != "" {
		t.Fatalf("expected empty token for zero id, got %q", tok)
	}
}
