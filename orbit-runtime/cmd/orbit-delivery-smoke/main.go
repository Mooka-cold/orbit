// Command orbit-delivery-smoke exercises the real Orbit HTTP -> Worker -> local
// Codex path with an explicitly isolated test tenant. It never approves a real
// user's requirement or prints its generated login credentials.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"time"

	"orbit-runtime/internal/auth"
	"orbit-runtime/internal/enterprise"
	"orbit-runtime/internal/work"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	apiURL := flag.String("api-url", "http://localhost:8080", "running Orbit control API")
	webURL := flag.String("web-url", "", "optional Web URL for authenticated requirement-page verification")
	approve := flag.Bool("accept-test-delivery", false, "accept only this newly created smoke-test tenant's delivery")
	timeout := flag.Duration("timeout", 20*time.Minute, "maximum end-to-end duration")
	resumeTenant := flag.String("resume-tenant", "", "resume only a previously created smoke-test tenant")
	resumeRequirement := flag.String("resume-requirement", "", "existing smoke requirement; retry its failed step")
	flag.Parse()
	databaseURL := os.Getenv("ORBIT_DATABASE_URL")
	if databaseURL == "" {
		return errors.New("ORBIT_DATABASE_URL is required to provision an isolated smoke-test tenant")
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	tenants, err := enterprise.NewPostgresRepository(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer tenants.Close()
	var tenant *enterprise.Tenant
	if *resumeTenant != "" {
		tenant, err = tenants.Tenant(*resumeTenant)
		if err == nil && (!strings.HasPrefix(tenant.Name, "Orbit 真实交付验收 · ") || *resumeRequirement == "") {
			return errors.New("resume is allowed only for a smoke-test tenant and requirement")
		}
	} else {
		tenant, err = tenants.CreateTenant(enterprise.CreateTenantRequest{Name: "Orbit 真实交付验收 · " + time.Now().UTC().Format(time.RFC3339)})
	}
	if err != nil {
		return err
	}
	users, err := auth.NewPostgresStore(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer users.Close()
	random := make([]byte, 32)
	if _, err = rand.Read(random); err != nil {
		return err
	}
	password := hex.EncodeToString(random)
	email := "delivery-" + tenant.ID + "-" + password[:8] + "@orbit.test"
	if _, err = users.CreateUser(tenant.ID, email, "Orbit 交付验收测试", password, auth.RoleTenantAdmin); err != nil {
		return err
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 45 * time.Second}
	call := func(method, path string, input, output any) error {
		var body bytes.Buffer
		if input != nil {
			if err := json.NewEncoder(&body).Encode(input); err != nil {
				return err
			}
		}
		request, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(*apiURL, "/")+path, &body)
		if err != nil {
			return err
		}
		request.Header.Set("Content-Type", "application/json")
		response, err := client.Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		if response.StatusCode/100 != 2 {
			data, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
			return fmt.Errorf("%s %s: %d %s", method, path, response.StatusCode, data)
		}
		if output != nil {
			return json.NewDecoder(response.Body).Decode(output)
		}
		return nil
	}
	if err = call("POST", "/api/auth/login", map[string]string{"email": email, "password": password}, nil); err != nil {
		return err
	}
	objective := `为 Orbit 新增一个小而真实的交付能力：创建 deploy/scripts/check-artifact-sha.sh，用 POSIX sh 接收两个参数（文件路径、预期 SHA-256），优先 sha256sum，不存在时使用 shasum -a 256，匹配返回 0，不匹配返回 1，参数不对、预期 hash 格式无效或文件不存在返回 2。所有路径正确引用，不执行输入，不访问网络，不修改源文件。另写 docs/ARTIFACT_CHECK.md 说明如何使用。仅改这两个文件。独立测试 Agent 应用 sh 调用脚本，用 README.md 和实际计算的摘要验证成功，验证错误摘要与错误参数的退出码；负向测试请用 shell if 捕获预期非零，不把预期失败混同测试命令失败。无需安装依赖或运行与本次无关的全仓测试。`
	acceptance := []string{"新增 POSIX sh 脚本 deploy/scripts/check-artifact-sha.sh 和使用说明 docs/ARTIFACT_CHECK.md，修改仅限这两个文件。", "使用实际文件与摘要运行校验，匹配返回 0，错误摘要返回 1，参数或路径无效返回 2；路径安全引用且不访问网络。", "使用说明包含命令示例与退出码含义，且和脚本实际行为一致。"}
	var created struct {
		Requirement struct {
			ID string `json:"id"`
		} `json:"requirement"`
	}
	var started struct {
		Run work.Run `json:"run"`
	}
	if *resumeRequirement != "" {
		created.Requirement.ID = *resumeRequirement
		if err = call("GET", "/api/requirements/"+created.Requirement.ID+"/delivery", nil, &started); err != nil {
			return err
		}
		if started.Run.State == work.RunFailed {
			if err = call("POST", "/api/work-runs/"+started.Run.ID+"/retry", map[string]any{}, nil); err != nil {
				return err
			}
		}
	} else {
		if err = call("POST", "/api/requirements", map[string]string{"title": "Orbit 产物 SHA-256 校验工具", "objective": objective}, &created); err != nil {
			return err
		}
		if err = call("POST", "/api/requirements/"+created.Requirement.ID+"/develop", map[string]any{"acceptance": acceptance}, &started); err != nil {
			return err
		}
	}
	fmt.Fprintln(os.Stderr, "isolated requirement:", created.Requirement.ID, "tenant:", tenant.ID)
	var delivery struct {
		Run         *work.Run            `json:"run"`
		Approval    *work.Approval       `json:"approval"`
		Ready       bool                 `json:"ready"`
		Checkpoints []work.RunCheckpoint `json:"checkpoints"`
	}
	lastState := ""
	for {
		if err = call("GET", "/api/requirements/"+created.Requirement.ID+"/delivery", nil, &delivery); err != nil {
			return err
		}
		if delivery.Run == nil {
			return errors.New("delivery endpoint returned no run")
		}
		state := string(delivery.Run.State)
		for _, step := range delivery.Run.Steps {
			state += " " + step.Role + ":" + step.State
		}
		if state != lastState {
			fmt.Fprintln(os.Stderr, state)
			lastState = state
		}
		if delivery.Run.State == work.RunFailed || delivery.Run.State == work.RunCancelled {
			return fmt.Errorf("delivery failed (requirement %s, run %s): %s", created.Requirement.ID, delivery.Run.ID, delivery.Run.Error)
		}
		if delivery.Run.State == work.RunAwaitingApproval || delivery.Run.State == work.RunCompleted {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
	if delivery.Approval == nil || (!delivery.Ready && delivery.Run.State != work.RunCompleted) {
		return errors.New("delivery reached approval without satisfying its evidence gate")
	}
	type stageProof struct {
		Role      string `json:"role"`
		AgentID   string `json:"agent_id"`
		SessionID string `json:"session_id"`
		Attempt   int    `json:"attempt"`
		Commands  int    `json:"commands"`
		Status    string `json:"status"`
	}
	stages := []stageProof{}
	sessions := map[string]bool{}
	agents := map[string]bool{}
	for _, step := range delivery.Run.Steps {
		if step.Kind != work.StepAgent {
			continue
		}
		var output struct {
			Evidence struct {
				Commands   []any  `json:"commands"`
				TurnStatus string `json:"turn_status"`
			} `json:"evidence"`
		}
		if err = json.Unmarshal(step.Output, &output); err != nil {
			return err
		}
		if step.Role == "test" || step.Role == "review" {
			if err = work.ValidateDeliveryProof(delivery.Run.Input, step.Output); err != nil {
				return err
			}
		}
		if step.SessionID == "" || sessions[step.SessionID] || agents[step.AgentID] {
			return errors.New("delivery did not use three independent agent sessions")
		}
		sessions[step.SessionID] = true
		agents[step.AgentID] = true
		stages = append(stages, stageProof{step.Role, step.AgentID, step.SessionID, step.Attempt, len(output.Evidence.Commands), output.Evidence.TurnStatus})
	}
	verified := 0
	for _, artifact := range delivery.Run.Artifacts {
		request, _ := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(*apiURL, "/")+"/api/artifacts/"+artifact.ID, nil)
		response, fetchErr := client.Do(request)
		if fetchErr != nil {
			return fetchErr
		}
		data, readErr := io.ReadAll(io.LimitReader(response.Body, 32<<20))
		response.Body.Close()
		if readErr != nil {
			return readErr
		}
		if response.StatusCode != 200 {
			return fmt.Errorf("artifact %s unavailable", artifact.ID)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != artifact.SHA256 {
			return fmt.Errorf("artifact %s hash mismatch", artifact.ID)
		}
		verified++
	}
	if len(stages) != 3 || verified < 6 || len(delivery.Checkpoints) < 3 {
		return errors.New("incomplete stages, artifacts or recovery checkpoints")
	}
	finalState := delivery.Run.State
	if *approve && finalState != work.RunCompleted {
		if err = call("POST", "/api/approvals/"+delivery.Approval.ID+"/decide", map[string]string{"decision": "approved", "note": "仅限隔离验收租户的自动化闭环测试：已验证三个独立岗位会话、实际命令证据和产物 SHA-256；不代表任何生产代码合并或发布。"}, nil); err != nil {
			return err
		}
		for i := 0; i < 20; i++ {
			if err = call("GET", "/api/requirements/"+created.Requirement.ID+"/delivery", nil, &delivery); err != nil {
				return err
			}
			if delivery.Run.State == work.RunCompleted {
				finalState = delivery.Run.State
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
		if finalState != work.RunCompleted {
			return errors.New("accepted test run did not complete")
		}
	}
	webVerified := false
	if *webURL != "" {
		request, _ := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(*webURL, "/")+"/requirements/"+created.Requirement.ID, nil)
		apiOrigin, parseErr := url.Parse(*apiURL)
		if parseErr != nil {
			return parseErr
		}
		for _, cookie := range jar.Cookies(apiOrigin) {
			request.AddCookie(cookie)
		}
		response, fetchErr := client.Do(request)
		if fetchErr != nil {
			return fetchErr
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 8<<20))
		response.Body.Close()
		if readErr != nil {
			return readErr
		}
		if response.StatusCode != 200 || !bytes.Contains(body, []byte("开发交付与验收")) || !bytes.Contains(body, []byte("Orbit 测试 Agent")) {
			return fmt.Errorf("authenticated requirement page verification failed: HTTP %d", response.StatusCode)
		}
		webVerified = true
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"schema": "orbit.delivery-smoke/v1", "tenant_id": tenant.ID, "requirement_id": created.Requirement.ID, "run_id": started.Run.ID, "state": finalState, "stages": stages, "artifacts_verified": verified, "checkpoints": len(delivery.Checkpoints), "accepted_test_delivery": delivery.Approval.State == "approved", "web_page_verified": webVerified, "merged": false, "deployed": false, "verified_at": time.Now().UTC()})
}
