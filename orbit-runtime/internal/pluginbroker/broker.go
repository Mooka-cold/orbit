package pluginbroker

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"orbit-runtime/internal/organization"
	"orbit-runtime/internal/registry"
	"orbit-runtime/internal/workspace"
)

type Broker struct {
	registry     *registry.Store
	resources    *workspace.Service
	organization *organization.Store
}

func New(reg *registry.Store, resources *workspace.Service, organizations ...*organization.Store) *Broker {
	b := &Broker{registry: reg, resources: resources}
	if len(organizations) > 0 {
		b.organization = organizations[0]
	}
	return b
}

func (b *Broker) FindAgents(tenant, query string) ([]organization.AgentProfile, error) {
	if b.organization == nil {
		return nil, errors.New("organization directory is unavailable")
	}
	return b.organization.FindAgents(tenant, query)
}
func (b *Broker) Delegate(tenant string, assignment organization.Assignment) (*organization.Assignment, error) {
	if b.organization == nil {
		return nil, errors.New("organization directory is unavailable")
	}
	return b.organization.CreateAssignment(tenant, assignment)
}
func (b *Broker) SendMessage(tenant, threadID string, message organization.Message) (*organization.Message, error) {
	if b.organization == nil {
		return nil, errors.New("organization directory is unavailable")
	}
	return b.organization.AppendMessage(tenant, threadID, message)
}
func (b *Broker) Search(tenant, query, kind string) ([]registry.Manifest, error) {
	items, err := b.registry.List(tenant, query)
	if err != nil {
		return nil, err
	}
	if kind == "" {
		return items, nil
	}
	out := items[:0]
	for _, item := range items {
		if item.Kind == kind {
			out = append(out, item)
		}
	}
	return out, nil
}
func (b *Broker) ReadResource(ctx context.Context, tenant, id string) (map[string]any, error) {
	value, err := b.resources.Resource(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	data, media, err := b.resources.ReadResource(ctx, tenant, id)
	if err != nil {
		return nil, err
	}
	truncated := false
	if len(data) > 256<<10 {
		data = data[:256<<10]
		truncated = true
	}
	return map[string]any{"resource_ref": id, "name": value.Name, "media_type": media, "content": string(data), "truncated": truncated, "sha256": value.SHA256}, nil
}
func (b *Broker) Invoke(ctx context.Context, tenant, name string, args json.RawMessage) (any, error) {
	items, err := b.registry.List(tenant, name)
	if err != nil {
		return nil, err
	}
	allowed := false
	for _, item := range items {
		if item.Name == name && item.Health == "healthy" {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, errors.New("plugin is unavailable or not authorized")
	}
	switch name {
	case "csv.read":
		return b.csvRead(ctx, tenant, args)
	case "sales.anomaly":
		return anomaly(args)
	case "table.render":
		return renderTable(args)
	default:
		return nil, fmt.Errorf("plugin %s has no broker executor", name)
	}
}
func (b *Broker) csvRead(ctx context.Context, tenant string, args json.RawMessage) (any, error) {
	var input struct {
		ResourceRef string `json:"resource_ref"`
	}
	if json.Unmarshal(args, &input) != nil || input.ResourceRef == "" {
		return nil, errors.New("resource_ref required")
	}
	data, _, err := b.resources.ReadResource(ctx, tenant, input.ResourceRef)
	if err != nil {
		return nil, err
	}
	records, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil || len(records) < 2 {
		return nil, errors.New("valid CSV with header and rows required")
	}
	rows := make([]map[string]string, 0, len(records)-1)
	for _, record := range records[1:] {
		row := map[string]string{}
		for index, column := range records[0] {
			if index < len(record) {
				row[strings.TrimSpace(column)] = strings.TrimSpace(record[index])
			}
		}
		rows = append(rows, row)
	}
	return map[string]any{"resource_ref": input.ResourceRef, "columns": records[0], "rows": rows, "count": len(rows)}, nil
}
func anomaly(args json.RawMessage) (any, error) {
	var input struct {
		Rows      []map[string]string `json:"rows"`
		Threshold float64             `json:"threshold_percent"`
	}
	if err := json.Unmarshal(args, &input); err != nil {
		return nil, err
	}
	if input.Threshold <= 0 {
		input.Threshold = 20
	}
	type point struct {
		date  string
		sales float64
	}
	byStore := map[string][]point{}
	for _, row := range input.Rows {
		sales, err := strconv.ParseFloat(row["sales"], 64)
		if err != nil {
			return nil, fmt.Errorf("invalid sales for %s", row["store"])
		}
		byStore[row["store"]] = append(byStore[row["store"]], point{row["date"], sales})
	}
	out := []map[string]any{}
	for store, points := range byStore {
		sort.Slice(points, func(i, j int) bool { return points[i].date < points[j].date })
		if len(points) < 2 {
			continue
		}
		sum := 0.0
		for _, point := range points[:len(points)-1] {
			sum += point.sales
		}
		average := sum / float64(len(points)-1)
		if average == 0 {
			continue
		}
		latest := points[len(points)-1].sales
		change := (latest - average) / average * 100
		if change <= -input.Threshold {
			out = append(out, map[string]any{"store": store, "latest": latest, "historical_average": average, "change_percent": change, "evidence": fmt.Sprintf("latest %.2f vs historical average %.2f", latest, average)})
		}
	}
	return map[string]any{"anomalies": out, "count": len(out), "threshold_percent": input.Threshold, "selection_reason": "tenant-authorized sales.anomaly matched the validated dataset"}, nil
}
func renderTable(args json.RawMessage) (any, error) {
	var input map[string]any
	if err := json.Unmarshal(args, &input); err != nil {
		return nil, err
	}
	encoded, _ := json.Marshal(input)
	return map[string]any{"kind": "dataset", "media_type": "application/vnd.orbit.dataset+json", "content": string(encoded)}, nil
}
