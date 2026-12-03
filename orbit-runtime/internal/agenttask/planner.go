package agenttask

import "context"

type tenantContextKey struct{}

func WithTenantID(ctx context.Context, tenantID string) context.Context {
	return context.WithValue(ctx, tenantContextKey{}, tenantID)
}
func TenantIDFromContext(ctx context.Context) string {
	value, _ := ctx.Value(tenantContextKey{}).(string)
	return value
}

type Planner interface {
	Name() string
	Plan(ctx context.Context, prompt string) ([]string, error)
}
