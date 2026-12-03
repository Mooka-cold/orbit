package work

import (
	"context"
	"time"
)

type Repository interface {
	CreateDraft(string, CreateDraftRequest) (*Work, error)
	ListWorks(string) ([]*Work, error)
	Work(string, string) (*Work, error)
	Update(string, string, UpdateRequest) (*Work, error)
	Publish(string, string) (*Work, error)
	CreateRun(string, string, StartRunRequest) (*Run, error)
	Run(string, string) (*Run, error)
	ListRuns(string, string) ([]*Run, error)
	UpdateRun(string, string, func(*Run) error) (*Run, error)
	SaveApproval(*Approval) error
	Approval(string, string) (*Approval, error)
	DecideApproval(string, string, string, string) (*Approval, error)
	ListRunnableRuns() ([]*Run, error)
	CreateTrigger(string, string, CreateTriggerRequest) (*Trigger, string, error)
	ResolveWebhook(string) (*WebhookRoute, error)
}

type LeaseRepository interface {
	Repository
	ClaimNext(context.Context, string, time.Duration) (*Run, int64, error)
	Heartbeat(context.Context, string, string, int64, time.Duration) error
	UpdateRunFenced(string, string, int64, func(*Run) error) (*Run, error)
}

// VersionRepository returns the immutable definition selected when a run began.
type VersionRepository interface {
	Version(string, string, int) (*Version, error)
}

type ApprovalDecisionRepository interface {
	DecideRunApproval(string, string, DecideRequest) (*Approval, *Run, error)
}

type ExecutionRecorder interface {
	SaveStepCommit(*StepCommit) error
	SaveCheckpoint(*RunCheckpoint) error
	ListCheckpoints(string, string) ([]RunCheckpoint, error)
}
type CronRepository interface {
	ClaimDueCron(context.Context, time.Time) ([]CronFire, error)
}
type SideEffectRepository interface {
	Receipt(string, string, string) (*SideEffectReceipt, error)
	SaveReceipt(*SideEffectReceipt) error
}
