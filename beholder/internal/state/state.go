// SPDX-License-Identifier: MIT

package state

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Server struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
}

type Token struct {
	ID        string     `json:"id"`
	Token     string     `json:"token"`
	Device    string     `json:"device"`
	Created   time.Time  `json:"created"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type tokenFile struct {
	Tokens []Token `json:"tokens"`
}

// Store owns the agent's persistent state: server identity, device tokens and
// the TLS keypair. Everything lives under one directory with tight permissions.
type Store struct {
	dir string
	mu  sync.Mutex
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create state dir: %w", err)
	}
	store := &Store{dir: dir}
	if err := store.migrateTokens(); err != nil {
		return nil, err
	}
	return store, nil
}

// migrateTokens assigns IDs to tokens created by older versions. The write is
// atomic and only happens once when missing IDs are found.
func (s *Store) migrateTokens() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tokens, err := readTokens(s.tokensPath())
	if err != nil || len(tokens) == 0 {
		return err
	}
	changed := false
	for i := range tokens {
		if tokens[i].ID == "" {
			tokens[i].ID = "tok_" + randomHex(4)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return writeTokens(s.tokensPath(), tokens)
}

func (s *Store) Dir() string { return s.dir }

func (s *Store) CertPath() string { return filepath.Join(s.dir, "cert.pem") }
func (s *Store) KeyPath() string  { return filepath.Join(s.dir, "key.pem") }

func (s *Store) serverPath() string { return filepath.Join(s.dir, "server.json") }
func (s *Store) tokensPath() string { return filepath.Join(s.dir, "tokens.json") }

// LoadOrCreateServer returns the stable identity of this agent, creating it on
// first use.
func (s *Store) LoadOrCreateServer(hostname string) (Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.serverPath())
	if err == nil {
		var srv Server
		if json.Unmarshal(data, &srv) == nil && srv.ID != "" {
			return srv, nil
		}
	} else if !os.IsNotExist(err) {
		return Server{}, err
	}

	srv := Server{
		ID:      "srv_" + randomHex(4),
		Name:    hostname,
		Created: time.Now().UTC(),
	}
	encoded, _ := json.MarshalIndent(srv, "", "  ")
	if err := writeFileAtomic(s.serverPath(), encoded, 0o600); err != nil {
		return Server{}, err
	}
	return srv, nil
}

// AddToken creates a new per-device token without an expiry.
func (s *Store) AddToken(device string) (Token, error) {
	return s.AddTokenWithTTL(device, 0)
}

// AddTokenWithTTL creates a new per-device token. A positive ttl sets an
// expiry. The plaintext token is returned once and stored on disk; the state
// dir is 0700 and the file is 0600.
func (s *Store) AddTokenWithTTL(device string, ttl time.Duration) (Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tokens, err := readTokens(s.tokensPath())
	if err != nil {
		return Token{}, err
	}

	now := time.Now().UTC()
	tok := Token{
		ID:      "tok_" + randomHex(4),
		Token:   randomToken(),
		Device:  device,
		Created: now,
	}
	if ttl > 0 {
		expires := now.Add(ttl)
		tok.ExpiresAt = &expires
	}
	tokens = append(tokens, tok)
	if err := writeTokens(s.tokensPath(), tokens); err != nil {
		return Token{}, err
	}
	return tok, nil
}

func (s *Store) ValidateToken(token string) bool {
	_, ok := s.ValidateTokenInfo(token)
	return ok
}

// ValidateTokenInfo validates the token and returns its metadata, including
// the optional expiry time. Expired tokens are rejected.
func (s *Store) ValidateTokenInfo(token string) (Token, bool) {
	if token == "" {
		return Token{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	tokens, err := readTokens(s.tokensPath())
	if err != nil {
		return Token{}, false
	}
	now := time.Now()
	for _, t := range tokens {
		if t.ExpiresAt != nil && now.After(*t.ExpiresAt) {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(t.Token)) == 1 {
			return t, true
		}
	}
	return Token{}, false
}

func (s *Store) ListTokens() ([]Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return readTokens(s.tokensPath())
}

func (s *Store) RevokeToken(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	tokens, err := readTokens(s.tokensPath())
	if err != nil {
		return err
	}
	filtered := tokens[:0]
	found := false
	for _, token := range tokens {
		if token.ID == id {
			found = true
			continue
		}
		filtered = append(filtered, token)
	}
	if !found {
		return fmt.Errorf("token %q not found", id)
	}
	return writeTokens(s.tokensPath(), filtered)
}

func (s *Store) RevokeAllTokens() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeTokens(s.tokensPath(), nil)
}

func readTokens(path string) ([]Token, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file tokenFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	return file.Tokens, nil
}

func writeTokens(path string, tokens []Token) error {
	encoded, _ := json.MarshalIndent(tokenFile{Tokens: tokens}, "", "  ")
	return writeFileAtomic(path, encoded, 0o600)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".beholder-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)

	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func randomToken() string {
	// 16 bytes (128 bits) keeps the pairing QR small while remaining strong
	// enough for a device token. Tokens issued by older versions (32 bytes)
	// keep validating because validation compares stored strings.
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		panic("beholder: crypto/rand unavailable: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic("beholder: crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(buf)
}
