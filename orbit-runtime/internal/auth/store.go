// Package auth implements Orbit's local multi-tenant identity boundary.
// Passwords are PBKDF2-HMAC-SHA256 hashes; session tokens are random and only
// their SHA-256 digest is retained server-side.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	CookieName = "orbit_session"
	iterations = 120_000
	sessionTTL = 12 * time.Hour
)

var (
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrSetupComplete      = errors.New("initial setup is already complete")
	ErrEmailExists        = errors.New("email is already registered")
	ErrInvalidSession     = errors.New("invalid or expired session")
)

type Role string

const (
	RolePlatformAdmin Role = "platform_admin"
	RoleTenantAdmin   Role = "tenant_admin"
	RoleMember        Role = "member"
)

type User struct {
	ID           string    `json:"id"`
	TenantID     string    `json:"tenant_id"`
	Email        string    `json:"email"`
	Name         string    `json:"name"`
	Role         Role      `json:"role"`
	PasswordSalt string    `json:"password_salt,omitempty"`
	PasswordHash string    `json:"password_hash,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

type PublicUser struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	Role      Role      `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

type Session struct {
	User      PublicUser
	ExpiresAt time.Time
}

type sessionRecord struct {
	UserID    string
	ExpiresAt time.Time
}

type Store struct {
	path        string
	sessionPath string
	mu          sync.Mutex
	sessions    map[string]sessionRecord
}

func NewStore(root string) (*Store, error) {
	dir := filepath.Join(root, "auth")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create auth directory: %w", err)
	}
	s := &Store{path: filepath.Join(dir, "users.json"), sessionPath: filepath.Join(dir, "sessions.json"), sessions: map[string]sessionRecord{}}
	if _, err := os.Stat(s.path); errors.Is(err, os.ErrNotExist) {
		if err := s.writeUsers([]*User{}); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if err := s.loadSessions(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) NeedsSetup() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	users, err := s.readUsers()
	return len(users) == 0, err
}

func (s *Store) Setup(tenantID, email, name, password string) (*PublicUser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	users, err := s.readUsers()
	if err != nil {
		return nil, err
	}
	if len(users) != 0 {
		return nil, ErrSetupComplete
	}
	return s.createUserLocked(users, tenantID, email, name, password, RolePlatformAdmin)
}

func (s *Store) CreateUser(tenantID, email, name, password string, role Role) (*PublicUser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	users, err := s.readUsers()
	if err != nil {
		return nil, err
	}
	return s.createUserLocked(users, tenantID, email, name, password, role)
}

func (s *Store) createUserLocked(users []*User, tenantID, email, name, password string, role Role) (*PublicUser, error) {
	tenantID = strings.TrimSpace(tenantID)
	email = strings.ToLower(strings.TrimSpace(email))
	name = strings.TrimSpace(name)
	if tenantID == "" || email == "" || !strings.Contains(email, "@") {
		return nil, errors.New("tenant and valid email are required")
	}
	if len(password) < 10 {
		return nil, errors.New("password must be at least 10 characters")
	}
	for _, u := range users {
		if strings.EqualFold(u.Email, email) {
			return nil, ErrEmailExists
		}
	}
	if name == "" {
		name = strings.Split(email, "@")[0]
	}
	if role != RolePlatformAdmin && role != RoleTenantAdmin && role != RoleMember {
		role = RoleMember
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	hash := pbkdf2([]byte(password), salt, iterations, 32)
	u := &User{ID: randomID("usr"), TenantID: tenantID, Email: email, Name: name, Role: role,
		PasswordSalt: base64.RawStdEncoding.EncodeToString(salt), PasswordHash: base64.RawStdEncoding.EncodeToString(hash), CreatedAt: time.Now().UTC()}
	users = append(users, u)
	if err := s.writeUsers(users); err != nil {
		return nil, err
	}
	p := public(u)
	return &p, nil
}

func (s *Store) Login(email, password string) (string, *Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	users, err := s.readUsers()
	if err != nil {
		return "", nil, err
	}
	var found *User
	for _, u := range users {
		if strings.EqualFold(u.Email, strings.TrimSpace(email)) {
			found = u
			break
		}
	}
	if found == nil || !verify(found, password) {
		return "", nil, ErrInvalidCredentials
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	expires := time.Now().UTC().Add(sessionTTL)
	s.sessions[tokenDigest(token)] = sessionRecord{UserID: found.ID, ExpiresAt: expires}
	if err := s.writeSessions(); err != nil {
		delete(s.sessions, tokenDigest(token))
		return "", nil, err
	}
	return token, &Session{User: public(found), ExpiresAt: expires}, nil
}

func (s *Store) Authenticate(token string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.sessions[tokenDigest(token)]
	if !ok || time.Now().UTC().After(rec.ExpiresAt) {
		if ok {
			delete(s.sessions, tokenDigest(token))
			_ = s.writeSessions()
		}
		return nil, ErrInvalidSession
	}
	users, err := s.readUsers()
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		if u.ID == rec.UserID {
			return &Session{User: public(u), ExpiresAt: rec.ExpiresAt}, nil
		}
	}
	return nil, ErrInvalidSession
}

func (s *Store) Logout(token string) {
	s.mu.Lock()
	delete(s.sessions, tokenDigest(token))
	_ = s.writeSessions()
	s.mu.Unlock()
}

func (s *Store) loadSessions() error {
	b, err := os.ReadFile(s.sessionPath)
	if errors.Is(err, os.ErrNotExist) {
		return s.writeSessions()
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &s.sessions); err != nil {
		return fmt.Errorf("decode auth sessions: %w", err)
	}
	now := time.Now().UTC()
	for digest, record := range s.sessions {
		if now.After(record.ExpiresAt) {
			delete(s.sessions, digest)
		}
	}
	return s.writeSessions()
}

func (s *Store) writeSessions() error {
	return writePrivateJSON(s.sessionPath, s.sessions)
}

func writePrivateJSON(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".auth-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func (s *Store) ListUsers(tenantID string, all bool) ([]PublicUser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	users, err := s.readUsers()
	if err != nil {
		return nil, err
	}
	out := []PublicUser{}
	for _, u := range users {
		if all || u.TenantID == tenantID {
			out = append(out, public(u))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func public(u *User) PublicUser {
	return PublicUser{ID: u.ID, TenantID: u.TenantID, Email: u.Email, Name: u.Name, Role: u.Role, CreatedAt: u.CreatedAt}
}

func verify(u *User, password string) bool {
	salt, e1 := base64.RawStdEncoding.DecodeString(u.PasswordSalt)
	want, e2 := base64.RawStdEncoding.DecodeString(u.PasswordHash)
	if e1 != nil || e2 != nil {
		return false
	}
	got := pbkdf2([]byte(password), salt, iterations, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func pbkdf2(password, salt []byte, rounds, size int) []byte {
	out := make([]byte, 0, size)
	for block := uint32(1); len(out) < size; block++ {
		mac := hmac.New(sha256.New, password)
		mac.Write(salt)
		mac.Write([]byte{byte(block >> 24), byte(block >> 16), byte(block >> 8), byte(block)})
		u := mac.Sum(nil)
		t := append([]byte(nil), u...)
		for i := 1; i < rounds; i++ {
			mac = hmac.New(sha256.New, password)
			mac.Write(u)
			u = mac.Sum(nil)
			for j := range t {
				t[j] ^= u[j]
			}
		}
		out = append(out, t...)
	}
	return out[:size]
}

func tokenDigest(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func (s *Store) readUsers() ([]*User, error) {
	b, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}
	var users []*User
	if err := json.Unmarshal(b, &users); err != nil {
		return nil, err
	}
	return users, nil
}

func (s *Store) writeUsers(users []*User) error {
	b, err := json.MarshalIndent(users, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".users-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err = tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, s.path)
}

func randomID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
