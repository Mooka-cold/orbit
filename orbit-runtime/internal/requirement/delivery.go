package requirement

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"orbit-runtime/internal/work"
)

// ConfirmAcceptance saves the human-confirmed contract before a Run snapshots it.
func (s *Store) ConfirmAcceptance(ctx context.Context, tenant, id, actor, actorName string, acceptance []string) error {
	raw, err := json.Marshal(acceptance)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	return s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		var thread string
		if err := tx.QueryRow(ctx, `SELECT id FROM requirement_threads WHERE tenant_id=$1 AND requirement_id=$2`, tenant, id).Scan(&thread); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE requirements SET brief=jsonb_set(brief,'{acceptance}',$3::jsonb),updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenant, id, raw); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{"acceptance": acceptance})
		if _, err := tx.Exec(ctx, `INSERT INTO requirement_messages(tenant_id,id,thread_id,message_type,sender_type,sender_id,sender_name,content,correlation_id,idempotency_key,payload,created_at) VALUES($1,$2,$3,'decision.recorded','human',$4,$5,$6,$7,$8,$9,now()) ON CONFLICT DO NOTHING`, tenant, newID("msg"), thread, actor, actorName, "已确认本轮验收标准，开发、测试与审查均以此为准。", id, "acceptance:"+hex.EncodeToString(sum[:]), payload); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE requirement_threads SET context_version=context_version+1,updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenant, thread)
		return err
	})
}

// SyncDelivery projects durable step facts into the shared room. It never
// marks unexecuted product/architecture/release work complete on a coding Run.
func (s *Store) SyncDelivery(ctx context.Context, tenant, id string, run *work.Run, names map[string]string) error {
	if run == nil {
		return nil
	}
	return s.tenantTx(ctx, tenant, func(tx pgx.Tx) error {
		var thread string
		if err := tx.QueryRow(ctx, `SELECT id FROM requirement_threads WHERE tenant_id=$1 AND requirement_id=$2`, tenant, id).Scan(&thread); err != nil {
			return err
		}
		for _, step := range run.Steps {
			if step.Role == "" || step.AgentID == "" {
				continue
			}
			state := step.State
			if state == "pending" {
				state = "offered"
			}
			if state == "running" {
				state = "in_progress"
			}
			if state == "failed" {
				state = "blocked"
			}
			var finished any
			if state == "completed" {
				finished = step.FinishedAt
			}
			if _, err := tx.Exec(ctx, `UPDATE requirement_tasks SET state=$4,completed_at=$5,updated_at=now() WHERE tenant_id=$1 AND requirement_id=$2 AND title=$3`, tenant, id, deliveryTaskTitle(step.Role), state, finished); err != nil {
				return err
			}
			if step.State == "pending" {
				continue
			}
			kind, description := "progress.updated", "正在执行"
			if step.State == "completed" {
				description = "已完成并提交执行证据"
				kind = "artifact.submitted"
			}
			if step.State == "failed" {
				description = "执行受阻：" + step.Error
				kind = "blocker.reported"
			}
			name := names[step.AgentID]
			if name == "" {
				name = step.AgentID
			}
			var saved struct {
				Report  string          `json:"engine_response"`
				Verdict json.RawMessage `json:"verdict"`
			}
			_ = json.Unmarshal(step.Output, &saved)
			report := []rune(saved.Report)
			if len(report) > 2400 {
				report = report[:2400]
			}
			artifactIDs := []string{}
			for _, artifact := range run.Artifacts {
				if strings.HasPrefix(artifact.Name, step.ID+"-") {
					artifactIDs = append(artifactIDs, artifact.ID)
				}
			}
			payload, _ := json.Marshal(map[string]any{"run_id": run.ID, "step_id": step.ID, "role": step.Role, "state": step.State, "attempt": step.Attempt, "agent_id": step.AgentID, "report": string(report), "verdict": saved.Verdict, "artifact_ids": artifactIDs})
			key := fmt.Sprintf("delivery:%s:%s:%d:%s", run.ID, step.ID, step.Attempt, step.State)
			at := run.UpdatedAt
			if step.FinishedAt != nil {
				at = *step.FinishedAt
			} else if step.StartedAt != nil {
				at = *step.StartedAt
			}
			if at.IsZero() {
				at = time.Now().UTC()
			}
			if _, err := tx.Exec(ctx, `INSERT INTO requirement_messages(tenant_id,id,thread_id,message_type,sender_type,sender_id,sender_name,content,correlation_id,idempotency_key,payload,created_at) VALUES($1,$2,$3,$4,'agent',$5,$6,$7,$8,$9,$10,$11) ON CONFLICT DO NOTHING`, tenant, newID("msg"), thread, kind, step.AgentID, name, name+" · "+step.Name+"："+description, id, key, payload, at); err != nil {
				return err
			}
		}
		return nil
	})
}

func deliveryTaskTitle(role string) string {
	switch role {
	case "implement":
		return "实现需求并提交代码"
	case "test":
		return "验证需求与回归测试"
	case "review":
		return "审查代码与交付证据"
	default:
		return role
	}
}
