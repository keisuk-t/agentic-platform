package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/google/uuid"
)

const instructions = `You are a coding agent running in a Kubernetes-based agentic platform.
Use the run_python tool to execute python3 code in an isolated sandbox when the
user asks to run or compute something. Report the execution results to the user.
Reply in the same language as the user's request.`

var pythonTool = responsesTool{
	Type:        "function",
	Name:        "run_python",
	Description: "Execute python3 code in an isolated OpenSandbox sandbox. Returns stdout, stderr and exit code.",
	Parameters: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"code": map[string]any{
				"type":        "string",
				"description": "The python3 source code to execute",
			},
		},
		"required":             []string{"code"},
		"additionalProperties": false,
	},
	Strict: false,
}

const maxTurns = 10

func runAgent(ctx context.Context, client *CodexClient, prompt string) (string, error) {
	sessionID := uuid.NewString()
	input := responsesInput{
		map[string]any{
			"type": "message",
			"role": "user",
			"content": []map[string]any{
				{"type": "input_text", "text": prompt},
			},
		},
	}

	for turn := 0; turn < maxTurns; turn++ {
		output, err := client.Call(ctx, instructions, input, []responsesTool{pythonTool}, sessionID)
		if err != nil {
			return "", err
		}

		var finalText string
		var calls []outputItem
		for _, item := range output {
			if len(item.raw) > 0 {
				var raw any
				if err := json.Unmarshal(item.raw, &raw); err == nil {
					input = append(input, raw)
				}
			}
			switch item.Type {
			case "function_call":
				calls = append(calls, item)
			case "message":
				for _, c := range item.Content {
					if c.Type == "output_text" {
						finalText += c.Text
					}
				}
			}
		}

		for _, call := range calls {
			var args struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal([]byte(call.Arguments), &args)
			log.Printf("tool call %s: %d bytes of code, code=%q", call.Name, len(args.Code), args.Code)
			result, err := runPython(ctx, args.Code)
			if err != nil {
				b, _ := json.Marshal(map[string]string{"error": err.Error()})
				result = string(b)
			}
			input = append(input, map[string]any{
				"type":    "function_call_output",
				"call_id": call.CallID,
				"output":  result,
			})
		}

		if len(calls) == 0 {
			return finalText, nil
		}
	}
	return "", errors.New("reached max turns without a final answer")
}

type runRequest struct {
	Prompt string `json:"prompt"`
}

type runResponse struct {
	Result string `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

func main() {
	client, err := NewCodexClient()
	if err != nil {
		log.Fatalf("codex client init: %v", err)
	}
	log.Printf("codex model: %s", client.model)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("POST /run", func(w http.ResponseWriter, r *http.Request) {
		var req runRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Prompt == "" {
			http.Error(w, `{"error":"invalid request: expected {\"prompt\": \"...\"}"}`, http.StatusBadRequest)
			return
		}
		result, err := runAgent(r.Context(), client, req.Prompt)
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(runResponse{Error: err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(runResponse{Result: result})
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("listening on :%s", port)
	log.Fatal(srv.ListenAndServe())
}
