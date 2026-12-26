package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const codexResponsesURL = "https://chatgpt.com/backend-api/codex/responses"

// CodexClient calls the ChatGPT Codex backend (Responses API) using an OAuth
// access token from ~/.codex/auth.json.
type CodexClient struct {
	accessToken string
	accountID   string
	model       string
	httpClient  *http.Client
}

type codexAuthFile struct {
	Tokens struct {
		AccessToken string `json:"access_token"`
		AccountID   string `json:"account_id"`
	} `json:"tokens"`
}

func NewCodexClient() (*CodexClient, error) {
	token := os.Getenv("CODEX_ACCESS_TOKEN")
	accountID := os.Getenv("CODEX_ACCOUNT_ID")
	if token == "" {
		authFile := os.Getenv("CODEX_AUTH_FILE")
		if authFile == "" {
			authFile = "/etc/agent/auth.json"
		}
		data, err := os.ReadFile(authFile)
		if err != nil {
			return nil, fmt.Errorf("CODEX_ACCESS_TOKEN is unset and cannot read %s: %w", authFile, err)
		}
		var a codexAuthFile
		if err := json.Unmarshal(data, &a); err != nil {
			return nil, fmt.Errorf("parse %s: %w", authFile, err)
		}
		token = a.Tokens.AccessToken
		if accountID == "" {
			accountID = a.Tokens.AccountID
		}
	}
	model := os.Getenv("CODEX_MODEL")
	if model == "" {
		model = "gpt-5.6-terra"
	}
	return &CodexClient{
		accessToken: token,
		accountID:   accountID,
		model:       model,
		httpClient:  &http.Client{Timeout: 10 * time.Minute},
	}, nil
}

// Response API wire types (subset used by the agent loop).
type responsesInput = []any

type responsesTool struct {
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
	Strict      bool           `json:"strict"`
}

type responsesRequest struct {
	Model             string           `json:"model"`
	Instructions      string           `json:"instructions"`
	Input             responsesInput   `json:"input"`
	Tools             []responsesTool  `json:"tools,omitempty"`
	ToolChoice        string           `json:"tool_choice"`
	ParallelToolCalls bool             `json:"parallel_tool_calls"`
	Reasoning         map[string]any   `json:"reasoning"`
	Store             bool             `json:"store"`
	Stream            bool             `json:"stream"`
	Include           []string         `json:"include"`
	PromptCacheKey    string           `json:"prompt_cache_key,omitempty"`
}

type outputItem struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Role      string `json:"role"`
	Content   []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	raw json.RawMessage
}

func (o *outputItem) UnmarshalJSON(data []byte) error {
	type alias outputItem
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*o = outputItem(a)
	o.raw = data
	return nil
}

type completedResponse struct {
	Output []outputItem `json:"output"`
	Error  *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// Call sends one Responses API request (streaming) and returns the output items.
func (c *CodexClient) Call(ctx context.Context, instructions string, input responsesInput, tools []responsesTool, sessionID string) ([]outputItem, error) {
	reqBody := responsesRequest{
		Model:             c.model,
		Instructions:      instructions,
		Input:             input,
		Tools:             tools,
		ToolChoice:        "auto",
		ParallelToolCalls: false,
		Reasoning:         map[string]any{"effort": "medium", "summary": "auto"},
		Store:             false,
		Stream:            true,
		Include:           []string{"reasoning.encrypted_content"},
		PromptCacheKey:    sessionID,
	}
	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, codexResponsesURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+c.accessToken)
	req.Header.Set("OpenAI-Beta", "responses=experimental")
	req.Header.Set("originator", "codex_cli_rs")
	req.Header.Set("session_id", sessionID)
	if c.accountID != "" {
		req.Header.Set("chatgpt-account-id", c.accountID)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("codex responses API %s: %s", resp.Status, strings.TrimSpace(string(errBody)))
	}

	var completed *completedResponse
	var streamErr error
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 256*1024), 8*1024*1024)
	var eventType string
	var dataBuf bytes.Buffer
	flush := func() {
		payload := strings.TrimSpace(dataBuf.String())
		dataBuf.Reset()
		if payload == "" || payload == "[DONE]" {
			return
		}
		switch eventType {
		case "response.completed":
			var env struct {
				Response completedResponse `json:"response"`
			}
			if err := json.Unmarshal([]byte(payload), &env); err != nil {
				streamErr = fmt.Errorf("decode response.completed: %w", err)
				return
			}
			completed = &env.Response
		case "response.failed", "response.incomplete":
			var env struct {
				Response completedResponse `json:"response"`
			}
			if err := json.Unmarshal([]byte(payload), &env); err == nil && env.Response.Error != nil {
				streamErr = fmt.Errorf("%s: %s (%s)", eventType, env.Response.Error.Message, env.Response.Error.Code)
			} else {
				streamErr = fmt.Errorf("%s event", eventType)
			}
		case "error":
			var env struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal([]byte(payload), &env); err == nil {
				streamErr = fmt.Errorf("stream error: %s (%s)", env.Message, env.Code)
			}
		}
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			flush()
			eventType = ""
			continue
		}
		if strings.HasPrefix(line, "event: ") {
			eventType = strings.TrimPrefix(line, "event: ")
		} else if strings.HasPrefix(line, "data: ") {
			if dataBuf.Len() > 0 {
				dataBuf.WriteByte('\n')
			}
			dataBuf.WriteString(strings.TrimPrefix(line, "data: "))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read SSE stream: %w", err)
	}
	flush()
	if streamErr != nil {
		return nil, streamErr
	}
	if completed == nil {
		return nil, fmt.Errorf("stream ended without response.completed")
	}
	if completed.Error != nil {
		return nil, fmt.Errorf("response error: %s (%s)", completed.Error.Message, completed.Error.Code)
	}
	return completed.Output, nil
}
