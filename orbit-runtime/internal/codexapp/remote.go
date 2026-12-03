package codexapp

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Remote struct {
	baseURL string
	token   string
	client  *http.Client
}

func NewRemote(baseURL, token string) (*Remote, error) {
	parsed, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, errors.New("invalid Codex runtime URL")
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("Codex runtime token is required")
	}
	return &Remote{baseURL: parsed.String(), token: token, client: &http.Client{Timeout: 31 * time.Minute}}, nil
}

func (r *Remote) request(ctx context.Context, method, path string, input, output any) error {
	var body bytes.Buffer
	if input != nil {
		if err := json.NewEncoder(&body).Encode(input); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, r.baseURL+path, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+r.token)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return fmt.Errorf("Codex runtime unavailable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		var failure struct {
			Error  string         `json:"error"`
			Result *ExecuteResult `json:"result"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&failure)
		if partial, ok := output.(*ExecuteResult); ok && failure.Result != nil {
			*partial = *failure.Result
		}
		if failure.Error == "" {
			failure.Error = resp.Status
		}
		return errors.New(failure.Error)
	}
	if output != nil {
		return json.NewDecoder(resp.Body).Decode(output)
	}
	return nil
}

func (r *Remote) Status() Status {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var status Status
	if err := r.request(ctx, http.MethodGet, "/internal/codex/status", nil, &status); err != nil {
		return Status{State: "degraded", Engine: Engine, LastError: err.Error()}
	}
	return status
}

func (r *Remote) Execute(ctx context.Context, input ExecuteRequest) (*ExecuteResult, error) {
	var result ExecuteResult
	if err := r.request(ctx, http.MethodPost, "/internal/codex/execute", input, &result); err != nil {
		if result.ThreadID != "" || len(result.Evidence) > 0 || len(result.Events) > 0 {
			return &result, err
		}
		return nil, err
	}
	return &result, nil
}

func Handler(runtime Runtime, token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /internal/codex/status", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, runtime.Status()) })
	mux.HandleFunc("POST /internal/codex/execute", func(w http.ResponseWriter, req *http.Request) {
		var input ExecuteRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 4<<20)).Decode(&input); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid Codex execution payload"})
			return
		}
		result, err := runtime.Execute(req.Context(), input)
		if err != nil {
			writeJSON(w, 422, map[string]any{"error": err.Error(), "result": result})
			return
		}
		writeJSON(w, 200, result)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		provided := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
		if len(provided) != len(token) || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			writeJSON(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		mux.ServeHTTP(w, req)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
