// Package credential owns tenant-scoped model secrets. Secret values are
// encrypted before they reach disk and are never included in API metadata.
package credential

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound         = errors.New("credential not found")
	ErrInvalidMasterKey = errors.New("credential master key must be a base64 or hex encoded 32-byte key")
)

type Secret struct {
	Provider string
	APIKey   string
	BaseURL  string
	Model    string
	Label    string
	Version  int
}

type Metadata struct {
	Provider  string    `json:"provider"`
	Label     string    `json:"label"`
	BaseURL   string    `json:"base_url"`
	Model     string    `json:"model"`
	KeyHint   string    `json:"key_hint"`
	Version   int       `json:"version"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type UpsertRequest struct {
	Provider string `json:"-"`
	APIKey   string `json:"api_key"`
	BaseURL  string `json:"base_url"`
	Model    string `json:"model"`
	Label    string `json:"label"`
}

type encryptedEnvelope struct {
	Format     int       `json:"format"`
	TenantID   string    `json:"tenant_id"`
	Provider   string    `json:"provider"`
	KeyHint    string    `json:"key_hint"`
	Version    int       `json:"version"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	Nonce      string    `json:"nonce"`
	Ciphertext string    `json:"ciphertext"`
}

type secretPayload struct {
	APIKey  string `json:"api_key"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	Label   string `json:"label"`
}

type Store struct {
	root string
	aead cipher.AEAD
	pool *pgxpool.Pool
	mu   sync.Mutex
}

func NewPostgresStore(ctx context.Context, databaseURL string, masterKey []byte) (*Store, error) {
	if len(masterKey) != 32 {
		return nil, ErrInvalidMasterKey
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{aead: aead, pool: pool}, nil
}
func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

func ParseMasterKey(value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	if decoded, err := base64.StdEncoding.DecodeString(value); err == nil && len(decoded) == 32 {
		return decoded, nil
	}
	if decoded, err := hex.DecodeString(value); err == nil && len(decoded) == 32 {
		return decoded, nil
	}
	return nil, ErrInvalidMasterKey
}

func NewStore(root string, masterKey []byte) (*Store, error) {
	if len(masterKey) != 32 {
		return nil, ErrInvalidMasterKey
	}
	block, err := aes.NewCipher(masterKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create credential store: %w", err)
	}
	return &Store{root: root, aead: aead}, nil
}

func (s *Store) Upsert(tenantID string, req UpsertRequest) (*Metadata, error) {
	provider := strings.TrimSpace(req.Provider)
	if !safeID(tenantID) || !safeID(provider) {
		return nil, errors.New("invalid tenant or provider id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var previous *Secret
	var previousEnvelope *encryptedEnvelope
	if resolved, envelope, err := s.resolveLocked(tenantID, provider); err == nil {
		previous, previousEnvelope = resolved, envelope
	} else if !errors.Is(err, ErrNotFound) {
		return nil, err
	}

	apiKey := strings.TrimSpace(req.APIKey)
	baseURL := strings.TrimSpace(req.BaseURL)
	model := strings.TrimSpace(req.Model)
	label := strings.TrimSpace(req.Label)
	if previous != nil {
		if apiKey == "" {
			apiKey = previous.APIKey
		}
		if baseURL == "" {
			baseURL = previous.BaseURL
		}
		if model == "" {
			model = previous.Model
		}
		if label == "" {
			label = previous.Label
		}
	}
	if apiKey == "" {
		return nil, errors.New("api_key is required for a new credential")
	}
	var err error
	baseURL, err = validateBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	if model == "" || len(model) > 200 {
		return nil, errors.New("model is required and must not exceed 200 characters")
	}
	if label == "" {
		label = provider
	}
	if len(label) > 100 {
		return nil, errors.New("label must not exceed 100 characters")
	}
	if len(apiKey) > 16*1024 {
		return nil, errors.New("api_key is too large")
	}

	now := time.Now().UTC()
	createdAt, version := now, 1
	if previousEnvelope != nil {
		createdAt, version = previousEnvelope.CreatedAt, previousEnvelope.Version+1
	}
	payload, err := json.Marshal(secretPayload{APIKey: apiKey, BaseURL: baseURL, Model: model, Label: label})
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate credential nonce: %w", err)
	}
	envelope := &encryptedEnvelope{
		Format: 1, TenantID: tenantID, Provider: provider, KeyHint: keyHint(apiKey), Version: version,
		CreatedAt: createdAt, UpdatedAt: now, Nonce: base64.StdEncoding.EncodeToString(nonce),
	}
	ciphertext := s.aead.Seal(nil, nonce, payload, envelopeAAD(envelope))
	envelope.Ciphertext = base64.StdEncoding.EncodeToString(ciphertext)
	if err := s.writeEnvelope(tenantID, provider, envelope); err != nil {
		return nil, err
	}
	metadata := metadataOf(envelope, secretPayload{BaseURL: baseURL, Model: model, Label: label})
	return &metadata, nil
}

func (s *Store) Resolve(tenantID, provider string) (*Secret, error) {
	if !safeID(tenantID) || !safeID(provider) {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	secret, _, err := s.resolveLocked(tenantID, provider)
	return secret, err
}

func (s *Store) List(tenantID string) ([]Metadata, error) {
	if !safeID(tenantID) {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pool != nil {
		providers, err := s.listProviders(tenantID)
		if err != nil {
			return nil, err
		}
		result := make([]Metadata, 0, len(providers))
		for _, provider := range providers {
			secret, envelope, err := s.resolveLocked(tenantID, provider)
			if err != nil {
				return nil, err
			}
			result = append(result, metadataOf(envelope, secretPayload{BaseURL: secret.BaseURL, Model: secret.Model, Label: secret.Label}))
		}
		return result, nil
	}
	dir := filepath.Join(s.root, tenantID)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Metadata{}, nil
	}
	if err != nil {
		return nil, err
	}
	result := make([]Metadata, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		provider := strings.TrimSuffix(entry.Name(), ".json")
		secret, envelope, err := s.resolveLocked(tenantID, provider)
		if err != nil {
			return nil, err
		}
		result = append(result, metadataOf(envelope, secretPayload{BaseURL: secret.BaseURL, Model: secret.Model, Label: secret.Label}))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Provider < result[j].Provider })
	return result, nil
}

func (s *Store) Delete(tenantID, provider string) error {
	if !safeID(tenantID) || !safeID(provider) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pool != nil {
		return s.deleteEnvelope(tenantID, provider)
	}
	err := os.Remove(s.path(tenantID, provider))
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	return err
}

func (s *Store) resolveLocked(tenantID, provider string) (*Secret, *encryptedEnvelope, error) {
	b, err := s.readEnvelope(tenantID, provider)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	var envelope encryptedEnvelope
	if err := json.Unmarshal(b, &envelope); err != nil {
		return nil, nil, fmt.Errorf("decode credential envelope: %w", err)
	}
	if envelope.Format != 1 || envelope.TenantID != tenantID || envelope.Provider != provider {
		return nil, nil, errors.New("credential envelope identity mismatch")
	}
	nonce, err := base64.StdEncoding.DecodeString(envelope.Nonce)
	if err != nil || len(nonce) != s.aead.NonceSize() {
		return nil, nil, errors.New("invalid credential nonce")
	}
	ciphertext, err := base64.StdEncoding.DecodeString(envelope.Ciphertext)
	if err != nil {
		return nil, nil, errors.New("invalid credential ciphertext")
	}
	plaintext, err := s.aead.Open(nil, nonce, ciphertext, envelopeAAD(&envelope))
	if err != nil {
		return nil, nil, errors.New("credential authentication failed")
	}
	var payload secretPayload
	if err := json.Unmarshal(plaintext, &payload); err != nil {
		return nil, nil, errors.New("invalid credential payload")
	}
	return &Secret{
		Provider: provider, APIKey: payload.APIKey, BaseURL: payload.BaseURL, Model: payload.Model,
		Label: payload.Label, Version: envelope.Version,
	}, &envelope, nil
}

func (s *Store) writeEnvelope(tenant, provider string, envelope *encryptedEnvelope) error {
	if s.pool == nil {
		return s.writeAtomic(s.path(tenant, provider), envelope)
	}
	raw, _ := json.Marshal(envelope)
	return s.tenantTx(context.Background(), tenant, func(tx pgx.Tx) error {
		_, e := tx.Exec(context.Background(), `INSERT INTO model_credentials(tenant_id,provider,envelope,updated_at) VALUES($1,$2,$3,now()) ON CONFLICT(tenant_id,provider) DO UPDATE SET envelope=EXCLUDED.envelope,updated_at=now()`, tenant, provider, raw)
		return e
	})
}
func (s *Store) readEnvelope(tenant, provider string) ([]byte, error) {
	if s.pool == nil {
		return os.ReadFile(s.path(tenant, provider))
	}
	var raw []byte
	e := s.tenantTx(context.Background(), tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT envelope FROM model_credentials WHERE tenant_id=$1 AND provider=$2`, tenant, provider).Scan(&raw)
	})
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, os.ErrNotExist
	}
	return raw, e
}
func (s *Store) listProviders(tenant string) ([]string, error) {
	var out []string
	e := s.tenantTx(context.Background(), tenant, func(tx pgx.Tx) error {
		rows, e := tx.Query(context.Background(), `SELECT provider FROM model_credentials WHERE tenant_id=$1 ORDER BY provider`, tenant)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var v string
			if e := rows.Scan(&v); e != nil {
				return e
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, e
}
func (s *Store) deleteEnvelope(tenant, provider string) error {
	return s.tenantTx(context.Background(), tenant, func(tx pgx.Tx) error {
		result, e := tx.Exec(context.Background(), `DELETE FROM model_credentials WHERE tenant_id=$1 AND provider=$2`, tenant, provider)
		if e == nil && result.RowsAffected() == 0 {
			return ErrNotFound
		}
		return e
	})
}
func (s *Store) tenantTx(ctx context.Context, tenant string, fn func(pgx.Tx) error) error {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if _, e = tx.Exec(ctx, `SELECT set_config('orbit.tenant_id',$1,true)`, tenant); e != nil {
		return e
	}
	if e = fn(tx); e != nil {
		return e
	}
	return tx.Commit(ctx)
}

func (s *Store) path(tenantID, provider string) string {
	return filepath.Join(s.root, tenantID, provider+".json")
}

func (s *Store) writeAtomic(path string, envelope *encryptedEnvelope) error {
	b, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".orbit-credential-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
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
	return os.Rename(tmpName, path)
}

func envelopeAAD(envelope *encryptedEnvelope) []byte {
	return []byte(fmt.Sprintf("orbit-credential-v1\n%s\n%s\n%d", envelope.TenantID, envelope.Provider, envelope.Version))
}

func metadataOf(envelope *encryptedEnvelope, payload secretPayload) Metadata {
	return Metadata{
		Provider: envelope.Provider, Label: payload.Label, BaseURL: payload.BaseURL, Model: payload.Model,
		KeyHint: envelope.KeyHint, Version: envelope.Version, CreatedAt: envelope.CreatedAt, UpdatedAt: envelope.UpdatedAt,
	}
}

func keyHint(apiKey string) string {
	runes := []rune(apiKey)
	if len(runes) <= 4 {
		return "••••"
	}
	return "••••" + string(runes[len(runes)-4:])
}

func validateBaseURL(value string) (string, error) {
	if value == "" || len(value) > 2048 {
		return "", errors.New("base_url is required and must not exceed 2048 characters")
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return "", errors.New("base_url must be an absolute URL")
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname())) {
		return "", errors.New("base_url must use HTTPS (HTTP is allowed only for localhost)")
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", errors.New("base_url must not contain user info, query parameters, or a fragment")
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func isLoopbackHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func safeID(value string) bool {
	if len(value) == 0 || len(value) > 100 {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}
