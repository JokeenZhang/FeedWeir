package db

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"strings"
)

const (
	// PublicIDKindEntry prefixes opaque short hashes for entries.
	PublicIDKindEntry = "p"
	// PublicIDKindFeed prefixes opaque short hashes for feeds.
	PublicIDKindFeed = "f"

	publicIDMaxID      int64  = (1 << 38) - 1
	publicIDTagBits           = 20
	publicIDTagMask    uint64 = (1 << publicIDTagBits) - 1
	publicIDHalfBits          = 29
	publicIDHalfMask   uint64 = (1 << publicIDHalfBits) - 1
	publicIDCipherMax  uint64 = 1 << 58
	publicIDBodyLen           = 10
	publicIDTotalLen          = 1 + publicIDBodyLen
	publicIDAlphabet          = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	publicIDSecretName        = "public_id_secret"
)

func (s *Store) loadPublicIDKey(ctx context.Context) ([]byte, error) {
	s.publicIDMu.Lock()
	if len(s.publicIDKey) == 32 {
		key := s.publicIDKey
		s.publicIDMu.Unlock()
		return key, nil
	}
	s.publicIDMu.Unlock()

	if ctx == nil {
		ctx = context.Background()
	}
	secretHex, err := s.GetOrCreateInternalSecret(ctx, publicIDSecretName)
	if err != nil {
		return nil, err
	}
	decoded, err := hex.DecodeString(strings.TrimSpace(secretHex))
	if err != nil || len(decoded) != 32 {
		sum := sha256.Sum256([]byte(secretHex))
		decoded = sum[:]
	}

	s.publicIDMu.Lock()
	s.publicIDKey = decoded
	s.publicIDMu.Unlock()
	return decoded, nil
}

func publicIDTag20(key []byte, kind string, userID, id int64) uint64 {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("tag|"))
	mac.Write([]byte(kind))
	mac.Write([]byte("|"))
	mac.Write([]byte(strconv.FormatInt(userID, 10)))
	mac.Write([]byte("|"))
	mac.Write([]byte(strconv.FormatInt(id, 10)))
	sum := mac.Sum(nil)
	return binary.BigEndian.Uint64(sum[:8]) & publicIDTagMask
}

func publicIDFeistelRound(key []byte, kind string, round int, half uint64) uint64 {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("prp|"))
	mac.Write([]byte(kind))
	mac.Write([]byte("|"))
	mac.Write([]byte(strconv.Itoa(round)))
	mac.Write([]byte("|"))
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], half)
	mac.Write(buf[:])
	sum := mac.Sum(nil)
	return binary.BigEndian.Uint64(sum[:8]) & publicIDHalfMask
}

func encodeBase62Fixed(v uint64) string {
	var out [publicIDBodyLen]byte
	for i := publicIDBodyLen - 1; i >= 0; i-- {
		rem := v % 62
		v /= 62
		out[i] = publicIDAlphabet[rem]
	}
	return string(out[:])
}

func decodeBase62Fixed(body string) (uint64, bool) {
	if len(body) != publicIDBodyLen {
		return 0, false
	}
	// 62^10 < 2^60 < 2^64, so pure uint64 arithmetic cannot overflow.
	var val uint64
	for i := 0; i < publicIDBodyLen; i++ {
		ch := body[i]
		var digit uint64
		switch {
		case ch >= '0' && ch <= '9':
			digit = uint64(ch - '0')
		case ch >= 'A' && ch <= 'Z':
			digit = uint64(ch-'A') + 10
		case ch >= 'a' && ch <= 'z':
			digit = uint64(ch-'a') + 36
		default:
			return 0, false
		}
		val = val*62 + digit
	}
	if val >= publicIDCipherMax {
		return 0, false
	}
	return val, true
}

// IsPublicIDFormat reports whether raw matches the fixed 11-char `<kind>[0-9A-Za-z]{10}` token format.
func IsPublicIDFormat(kind, raw string) bool {
	if len(raw) != publicIDTotalLen || !strings.HasPrefix(raw, kind) {
		return false
	}
	for i := 1; i < publicIDTotalLen; i++ {
		ch := raw[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z')) {
			return false
		}
	}
	return true
}

func (s *Store) encodePublicID(ctx context.Context, kind string, userID, id int64) string {
	if s == nil || userID <= 0 || id <= 0 || id > publicIDMaxID {
		return ""
	}
	key, err := s.loadPublicIDKey(ctx)
	if err != nil {
		return ""
	}
	tag := publicIDTag20(key, kind, userID, id)
	plain := (uint64(id) << publicIDTagBits) | tag
	left := (plain >> publicIDHalfBits) & publicIDHalfMask
	right := plain & publicIDHalfMask
	for round := 0; round < 4; round++ {
		nextLeft := right
		nextRight := left ^ publicIDFeistelRound(key, kind, round, right)
		left = nextLeft
		right = nextRight
	}
	cipher := (left << publicIDHalfBits) | right
	return kind + encodeBase62Fixed(cipher)
}

func (s *Store) decodePublicID(ctx context.Context, kind string, userID int64, token string) (int64, bool) {
	if s == nil || userID <= 0 || !IsPublicIDFormat(kind, token) {
		return 0, false
	}
	cipher, ok := decodeBase62Fixed(token[1:])
	if !ok {
		return 0, false
	}
	key, err := s.loadPublicIDKey(ctx)
	if err != nil {
		return 0, false
	}
	left := (cipher >> publicIDHalfBits) & publicIDHalfMask
	right := cipher & publicIDHalfMask
	for round := 3; round >= 0; round-- {
		prevRight := left
		prevLeft := right ^ publicIDFeistelRound(key, kind, round, left)
		left = prevLeft
		right = prevRight
	}
	plain := (left << publicIDHalfBits) | right
	id := int64(plain >> publicIDTagBits)
	tag := plain & publicIDTagMask
	if id <= 0 || id > publicIDMaxID {
		return 0, false
	}
	expected := publicIDTag20(key, kind, userID, id)
	var gotBuf, expBuf [8]byte
	binary.BigEndian.PutUint64(gotBuf[:], tag)
	binary.BigEndian.PutUint64(expBuf[:], expected)
	if !hmac.Equal(gotBuf[:], expBuf[:]) {
		return 0, false
	}
	return id, true
}

// EncodeEntryPublicID encodes (userID, entryID) into an authenticated 11-char base62 token.
func (s *Store) EncodeEntryPublicID(ctx context.Context, userID, entryID int64) string {
	return s.encodePublicID(ctx, PublicIDKindEntry, userID, entryID)
}

// DecodeEntryPublicID decodes and authenticates an entry public_id for userID.
func (s *Store) DecodeEntryPublicID(ctx context.Context, userID int64, token string) (int64, bool) {
	return s.decodePublicID(ctx, PublicIDKindEntry, userID, token)
}

// EncodeFeedPublicID encodes (userID, feedID) into an authenticated 11-char base62 token.
func (s *Store) EncodeFeedPublicID(ctx context.Context, userID, feedID int64) string {
	return s.encodePublicID(ctx, PublicIDKindFeed, userID, feedID)
}

// DecodeFeedPublicID decodes and authenticates a feed public_id for userID.
func (s *Store) DecodeFeedPublicID(ctx context.Context, userID int64, token string) (int64, bool) {
	return s.decodePublicID(ctx, PublicIDKindFeed, userID, token)
}
