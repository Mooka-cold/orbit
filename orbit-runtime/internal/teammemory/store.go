package teammemory

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("team memory asset not found")

const (
	maxPackAssets = 8
	maxPackRunes  = 12000
)

type Store struct{ pool *pgxpool.Pool }

func New(ctx context.Context, databaseURL string) (*Store, error) {
	if strings.TrimSpace(databaseURL) == "" {
		return nil, errors.New("team memory requires PostgreSQL")
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) tenantTx(ctx context.Context, tenant string, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT set_config('orbit.tenant_id',$1,true)`, tenant); err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) CreateCandidate(ctx context.Context, tenant string, req CreateCandidateRequest) (*Asset, error) {
	req.TeamID = fallback(strings.TrimSpace(req.TeamID), "team_default")
	req.Title, req.Content = strings.TrimSpace(req.Title), strings.TrimSpace(req.Content)
	if req.Title == "" || req.Content == "" {
		return nil, errors.New("memory title and content are required")
	}
	if !validType(req.Type) {
		return nil, errors.New("invalid memory asset type")
	}
	if req.Confidence == "" {
		req.Confidence = ConfidenceWeak
	}
	if len(req.Evidence) == 0 || !json.Valid(req.Evidence) {
		req.Evidence = json.RawMessage(`{}`)
	}
	now := time.Now().UTC()
	fingerprint := fingerprint(req)
	asset := &Asset{ID: newID("tmem"), TenantID: tenant, TeamID: req.TeamID, Type: req.Type, Title: req.Title, Summary: strings.TrimSpace(req.Summary), Content: req.Content, State: StateCandidate, Confidence: req.Confidence, ProjectID: strings.TrimSpace(req.ProjectID), Repository: strings.TrimSpace(req.Repository), Branch: strings.TrimSpace(req.Branch), PathScopes: cleanStrings(req.PathScopes), Tags: cleanStrings(req.Tags), SourceRequirementID: strings.TrimSpace(req.SourceRequirementID), SourceRunID: strings.TrimSpace(req.SourceRunID), Evidence: req.Evidence, Version: 1, CreatedBy: strings.TrimSpace(req.CreatedBy), CreatedAt: now, UpdatedAt: now}
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `INSERT INTO team_memory_assets(tenant_id,id,team_id,asset_type,title,summary,content,state,confidence,project_id,repository,branch,path_scopes,tags,source_requirement_id,source_run_id,evidence,version,created_by,fingerprint,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,'candidate',$8,$9,$10,$11,$12,$13,$14,$15,$16,1,$17,$18,$19,$19) ON CONFLICT(tenant_id,fingerprint) DO UPDATE SET updated_at=team_memory_assets.updated_at RETURNING id,tenant_id,team_id,asset_type,title,summary,content,state,confidence,project_id,repository,branch,path_scopes,tags,source_requirement_id,source_run_id,evidence,version,valid_from,valid_to,last_verified_at,created_by,reviewed_by,review_note,created_at,updated_at`, tenant, asset.ID, asset.TeamID, asset.Type, asset.Title, asset.Summary, asset.Content, asset.Confidence, asset.ProjectID, asset.Repository, asset.Branch, asset.PathScopes, asset.Tags, asset.SourceRequirementID, asset.SourceRunID, asset.Evidence, asset.CreatedBy, fingerprint, now)
		return scanAsset(row, asset)
	})
	return asset, err
}

func (s *Store) List(ctx context.Context, tenant, teamID string, states []State, requirementID string, limit int) ([]Asset, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	stateValues := make([]string, 0, len(states))
	for _, state := range states {
		stateValues = append(stateValues, string(state))
	}
	out := []Asset{}
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id,tenant_id,team_id,asset_type,title,summary,content,state,confidence,project_id,repository,branch,path_scopes,tags,source_requirement_id,source_run_id,evidence,version,valid_from,valid_to,last_verified_at,created_by,reviewed_by,review_note,created_at,updated_at FROM team_memory_assets WHERE tenant_id=$1 AND ($2='' OR team_id=$2) AND (cardinality($3::text[])=0 OR state=ANY($3::text[])) AND ($4='' OR source_requirement_id=$4) ORDER BY CASE state WHEN 'candidate' THEN 0 WHEN 'published' THEN 1 WHEN 'background' THEN 2 ELSE 3 END,updated_at DESC LIMIT $5`, tenant, teamID, stateValues, requirementID, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a Asset
			if err := scanAsset(rows, &a); err != nil {
				return err
			}
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

func (s *Store) Review(ctx context.Context, tenant, id, reviewer string, req ReviewRequest) (*Asset, error) {
	var state State
	var confidence Confidence
	switch req.Decision {
	case "publish":
		state, confidence = StatePublished, ConfidenceStrong
	case "background":
		state, confidence = StateBackground, ConfidenceBackground
	case "reject":
		state, confidence = StateRejected, ConfidenceWeak
	default:
		return nil, errors.New("decision must be publish, background or reject")
	}
	var out Asset
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		now := time.Now().UTC()
		row := tx.QueryRow(ctx, `UPDATE team_memory_assets SET state=$3,confidence=$4,reviewed_by=$5,review_note=$6,last_verified_at=CASE WHEN $3='published' THEN $7 ELSE last_verified_at END,updated_at=$7 WHERE tenant_id=$1 AND id=$2 AND state IN ('candidate','published','background') RETURNING id,tenant_id,team_id,asset_type,title,summary,content,state,confidence,project_id,repository,branch,path_scopes,tags,source_requirement_id,source_run_id,evidence,version,valid_from,valid_to,last_verified_at,created_by,reviewed_by,review_note,created_at,updated_at`, tenant, id, state, confidence, reviewer, strings.TrimSpace(req.Note), now)
		if err := scanAsset(row, &out); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else {
			return err
		}
	})
	return &out, err
}

func (s *Store) Assemble(ctx context.Context, tenant, teamID, requirementID, objective, repository, branch string, contextVersion int64) (*ContextPack, error) {
	assets, err := s.List(ctx, tenant, fallback(teamID, "team_default"), []State{StatePublished, StateBackground}, "", 300)
	if err != nil {
		return nil, err
	}
	selected := selectAssets(assets, objective, repository, branch, time.Now().UTC())
	pack := &ContextPack{ID: newID("mpack"), TenantID: tenant, TeamID: fallback(teamID, "team_default"), RequirementID: requirementID, ContextVersion: contextVersion, Objective: strings.TrimSpace(objective), Assets: selected, CreatedAt: time.Now().UTC()}
	return pack, nil
}

func (s *Store) SavePack(ctx context.Context, pack *ContextPack, runID string) error {
	pack.RunID = runID
	payload, err := json.Marshal(pack)
	if err != nil {
		return err
	}
	return s.tenantTx(ctx, pack.TenantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO memory_context_packs(tenant_id,id,team_id,requirement_id,run_id,context_version,objective,payload,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, pack.TenantID, pack.ID, pack.TeamID, pack.RequirementID, runID, pack.ContextVersion, pack.Objective, payload, pack.CreatedAt); err != nil {
			return err
		}
		for _, asset := range pack.Assets {
			if _, err := tx.Exec(ctx, `INSERT INTO team_memory_usage(tenant_id,id,asset_id,requirement_id,run_id,context_pack_id,selection_reason,used_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, pack.TenantID, newID("muse"), asset.ID, pack.RequirementID, runID, pack.ID, asset.SelectionReason, pack.CreatedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) LatestPack(ctx context.Context, tenant, requirementID string) (*ContextPack, error) {
	var raw []byte
	err := s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT payload FROM memory_context_packs WHERE tenant_id=$1 AND requirement_id=$2 ORDER BY created_at DESC LIMIT 1`, tenant, requirementID).Scan(&raw)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var pack ContextPack
	if err := json.Unmarshal(raw, &pack); err != nil {
		return nil, err
	}
	return &pack, nil
}

func selectAssets(assets []Asset, objective, repository, branch string, now time.Time) []PackAsset {
	tokens := tokenize(objective)
	type scored struct {
		asset  Asset
		score  int
		reason string
	}
	candidates := make([]scored, 0, len(assets))
	for _, asset := range assets {
		if asset.State != StatePublished && asset.State != StateBackground {
			continue
		}
		if asset.ValidFrom != nil && now.Before(*asset.ValidFrom) || asset.ValidTo != nil && !now.Before(*asset.ValidTo) {
			continue
		}
		if asset.Repository != "" && repository != "" && asset.Repository != repository {
			continue
		}
		if asset.Branch != "" && branch != "" && asset.Branch != branch {
			continue
		}
		score, reasons := 0, []string{}
		if asset.State == StatePublished {
			score += 20
			reasons = append(reasons, "已由团队审核发布")
		} else {
			score += 2
			reasons = append(reasons, "仅作为背景参考")
		}
		repositoryMatched := asset.Repository != "" && asset.Repository == repository
		branchMatched := asset.Branch != "" && asset.Branch == branch
		if repositoryMatched {
			score += 20
			reasons = append(reasons, "仓库匹配")
		}
		if branchMatched {
			score += 12
			reasons = append(reasons, "分支匹配")
		}
		haystack := strings.ToLower(asset.Title + " " + asset.Summary + " " + strings.Join(asset.Tags, " "))
		matched := 0
		for _, token := range tokens {
			if strings.Contains(haystack, token) {
				matched++
			}
		}
		if matched > 0 {
			score += min(matched, 8) * 3
			reasons = append(reasons, "与当前目标相关")
		}
		if matched == 0 && !repositoryMatched && !branchMatched {
			continue
		}
		if asset.Confidence == ConfidenceStrong {
			score += 10
		}
		candidates = append(candidates, scored{asset: asset, score: score, reason: strings.Join(reasons, "；")})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].score == candidates[j].score {
			return candidates[i].asset.UpdatedAt.After(candidates[j].asset.UpdatedAt)
		}
		return candidates[i].score > candidates[j].score
	})
	out, remaining := []PackAsset{}, maxPackRunes
	for _, candidate := range candidates {
		if len(out) >= maxPackAssets || remaining <= 0 {
			break
		}
		content := truncateRunes(candidate.asset.Content, min(remaining, 4000))
		remaining -= len([]rune(content))
		var evidence any
		_ = json.Unmarshal(candidate.asset.Evidence, &evidence)
		out = append(out, PackAsset{ID: candidate.asset.ID, Type: candidate.asset.Type, Title: candidate.asset.Title, Summary: candidate.asset.Summary, Content: content, Confidence: candidate.asset.Confidence, Repository: candidate.asset.Repository, Branch: candidate.asset.Branch, SourceRunID: candidate.asset.SourceRunID, Evidence: evidence, SelectionReason: candidate.reason})
	}
	return out
}

func scanAsset(row interface{ Scan(...any) error }, a *Asset) error {
	return row.Scan(&a.ID, &a.TenantID, &a.TeamID, &a.Type, &a.Title, &a.Summary, &a.Content, &a.State, &a.Confidence, &a.ProjectID, &a.Repository, &a.Branch, &a.PathScopes, &a.Tags, &a.SourceRequirementID, &a.SourceRunID, &a.Evidence, &a.Version, &a.ValidFrom, &a.ValidTo, &a.LastVerifiedAt, &a.CreatedBy, &a.ReviewedBy, &a.ReviewNote, &a.CreatedAt, &a.UpdatedAt)
}

func validType(value AssetType) bool {
	return value == AssetChat || value == AssetWiki || value == AssetCodeGraph || value == AssetSkill
}
func fallback(value, other string) string {
	if strings.TrimSpace(value) == "" {
		return other
	}
	return value
}
func cleanStrings(values []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}
func fingerprint(req CreateCandidateRequest) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{req.TeamID, string(req.Type), req.Title, req.Content, req.SourceRequirementID}, "\x00")))
	return hex.EncodeToString(sum[:])
}
func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	if limit <= 1 {
		return "…"
	}
	return string(runes[:limit-1]) + "…"
}
func tokenize(value string) []string {
	fields := strings.FieldsFunc(strings.ToLower(value), func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) })
	out, seen := []string{}, map[string]bool{}
	for _, field := range fields {
		runes := []rune(field)
		if len(runes) > 1 && !seen[field] {
			seen[field] = true
			out = append(out, field)
		}
		if len(runes) >= 4 {
			for index := 0; index+2 <= len(runes); index++ {
				gram := string(runes[index : index+2])
				if !seen[gram] {
					seen[gram] = true
					out = append(out, gram)
				}
			}
		}
	}
	return out
}
