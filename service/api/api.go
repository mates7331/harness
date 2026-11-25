// Package api implements types.ApiInterface against a llama.cpp server's
// OpenAI-compatible endpoint (/v1/chat/completions, /v1/models, /slots).
package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"harness/types"
)

// Api is the concrete implementation of types.ApiInterface.
type Api struct {
	baseURL string
	client  *http.Client
}

// NewApi builds an Api for the given base URL. A bare host:port is accepted and
// an http:// scheme is prepended.
func NewApi(baseURL string) *Api {
	baseURL = strings.TrimSpace(baseURL)
	if baseURL != "" && !strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://") {
		baseURL = "http://" + baseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")
	return &Api{
		baseURL: baseURL,
		client:  &http.Client{}, // no global timeout: generations can be long
	}
}

// ThinkingLevels implements types.ApiInterface.
func (a *Api) ThinkingLevels() []string {
	return types.ThinkingLevels
}

// ListModels implements types.ApiInterface.
func (a *Api) ListModels(ctx context.Context) ([]types.ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, httpError(resp)
	}
	var out struct {
		Data []struct {
			ID            string   `json:"id"`
			Aliases       []string `json:"aliases"`
			ContextLength int      `json:"context_length"`
			Status        struct {
				Value string   `json:"value"`
				Args  []string `json:"args"`
			} `json:"status"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	models := make([]types.ModelInfo, 0, len(out.Data))
	for _, m := range out.Data {
		info := types.ModelInfo{
			ID:            m.ID,
			Aliases:       m.Aliases,
			ContextLength: m.ContextLength,
			Loaded:        m.Status.Value == "loaded",
		}
		if info.ContextLength <= 0 {
			info.ContextLength = ctxSizeFromArgs(m.Status.Args)
		}
		models = append(models, info)
	}
	return models, nil
}

// LoadModel implements types.ApiInterface by issuing a minimal completion, which
// makes the server's autoloader pull the model into memory.
func (a *Api) LoadModel(ctx context.Context, modelID string) error {
	req := types.ChatRequest{
		Model:     modelID,
		Messages:  []types.ChatMessage{{Role: "user", Content: "ping"}},
		MaxTokens: 1,
		Stream:    false,
	}
	_, err := a.Chat(ctx, req)
	return err
}

// Chat implements types.ApiInterface for a non-streaming completion.
func (a *Api) Chat(ctx context.Context, req types.ChatRequest) (*types.ChatResponse, error) {
	req.Stream = false
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, httpError(resp)
	}
	return a.parseCompletion(resp.Body)
}

// ChatStream implements types.ApiInterface for a streaming completion.
func (a *Api) ChatStream(ctx context.Context, req types.ChatRequest, onDelta func(types.StreamDelta)) (*types.ChatResponse, error) {
	req.Stream = true
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, httpError(resp)
	}
	return a.parseStream(resp.Body, onDelta)
}

// ContextUsage implements types.ApiInterface via the /slots endpoint (best effort).
func (a *Api) ContextUsage(ctx context.Context, modelID string) (types.ContextUsage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+"/slots?model="+modelID, nil)
	if err != nil {
		return types.ContextUsage{}, err
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return types.ContextUsage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return types.ContextUsage{}, httpError(resp)
	}
	var slots []struct {
		NCtx          int `json:"n_ctx"`
		NPromptTokens int `json:"n_prompt_tokens"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&slots); err != nil {
		return types.ContextUsage{}, err
	}
	u := types.ContextUsage{}
	for _, s := range slots {
		if s.NCtx > 0 {
			u.Max = s.NCtx
		}
		// n_prompt_tokens is the total prompt size held in the slot (the true
		// "context fill"). n_prompt_tokens_processed is only the increment
		// evaluated for the current request, which collapses toward 0 when the
		// slot is idle and is misleading under prompt caching.
		u.Used += s.NPromptTokens
	}
	return u, nil
}

// ---- parsing ---------------------------------------------------------------

type toolCallJSON struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Fn   struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type completionResponse struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Role             string         `json:"role"`
			Content          string         `json:"content"`
			ReasoningContent string         `json:"reasoning_content"`
			ToolCalls        []toolCallJSON `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Timings struct {
		PromptN    int `json:"prompt_n"`
		PredictedN int `json:"predicted_n"`
	} `json:"timings"`
}

func (a *Api) parseCompletion(r io.Reader) (*types.ChatResponse, error) {
	var cr completionResponse
	if err := json.NewDecoder(r).Decode(&cr); err != nil {
		return nil, err
	}
	out := &types.ChatResponse{}
	for _, c := range cr.Choices {
		out.FinishReason = c.FinishReason
		out.Content += c.Message.Content
		out.Thinking += c.Message.ReasoningContent
		out.ToolCalls = append(out.ToolCalls, decodeToolCalls(c.Message.ToolCalls)...)
	}
	out.PromptTokens = cr.Usage.PromptTokens
	out.CompletionTokens = cr.Usage.CompletionTokens
	if out.PromptTokens == 0 {
		out.PromptTokens = cr.Timings.PromptN
	}
	if out.CompletionTokens == 0 {
		out.CompletionTokens = cr.Timings.PredictedN
	}
	return out, nil
}

func (a *Api) parseStream(r io.Reader, onDelta func(types.StreamDelta)) (*types.ChatResponse, error) {
	out := &types.ChatResponse{}
	type tcAccum struct {
		ID   string
		Name string
		Args string
	}
	accums := map[int]*tcAccum{}
	var order []int

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var c struct {
			Choices []struct {
				FinishReason *string `json:"finish_reason"`
				Delta        struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
			Timings struct {
				PromptN    int `json:"prompt_n"`
				PredictedN int `json:"predicted_n"`
			} `json:"timings"`
		}
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			continue
		}
		for _, ch := range c.Choices {
			if ch.FinishReason != nil && *ch.FinishReason != "" {
				out.FinishReason = *ch.FinishReason
			}
			if ch.Delta.Content != "" {
				out.Content += ch.Delta.Content
				if onDelta != nil {
					onDelta(types.StreamDelta{Content: ch.Delta.Content})
				}
			}
			if ch.Delta.ReasoningContent != "" {
				out.Thinking += ch.Delta.ReasoningContent
				if onDelta != nil {
					onDelta(types.StreamDelta{Thinking: ch.Delta.ReasoningContent})
				}
			}
			for _, tc := range ch.Delta.ToolCalls {
				if _, ok := accums[tc.Index]; !ok {
					accums[tc.Index] = &tcAccum{}
					order = append(order, tc.Index)
				}
				a := accums[tc.Index]
				if tc.ID != "" {
					a.ID = tc.ID
				}
				if tc.Function.Name != "" {
					a.Name = tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					a.Args += tc.Function.Arguments
				}
			}
		}
		if c.Usage != nil {
			if c.Usage.PromptTokens > 0 {
				out.PromptTokens = c.Usage.PromptTokens
			}
			if c.Usage.CompletionTokens > 0 {
				out.CompletionTokens = c.Usage.CompletionTokens
			}
		}
		if out.PromptTokens == 0 && c.Timings.PromptN > 0 {
			out.PromptTokens = c.Timings.PromptN
		}
		if out.CompletionTokens == 0 && c.Timings.PredictedN > 0 {
			out.CompletionTokens = c.Timings.PredictedN
		}
	}
	if err := sc.Err(); err != nil {
		return out, err
	}
	for _, idx := range order {
		a := accums[idx]
		tc := types.ToolCall{ID: a.ID, Name: a.Name}
		if a.Args != "" {
			var args map[string]any
			if err := json.Unmarshal([]byte(a.Args), &args); err != nil {
				args = map[string]any{"_raw": a.Args}
			}
			tc.Arguments = args
		}
		out.ToolCalls = append(out.ToolCalls, tc)
	}
	return out, nil
}

func decodeToolCalls(js []toolCallJSON) []types.ToolCall {
	out := make([]types.ToolCall, 0, len(js))
	for _, j := range js {
		tc := types.ToolCall{ID: j.ID, Name: j.Fn.Name}
		if j.Fn.Arguments != "" {
			var args map[string]any
			if err := json.Unmarshal([]byte(j.Fn.Arguments), &args); err != nil {
				args = map[string]any{"_raw": j.Fn.Arguments}
			}
			tc.Arguments = args
		}
		out = append(out, tc)
	}
	return out
}

// ctxSizeFromArgs pulls --ctx-size out of a llama-server argv slice.
func ctxSizeFromArgs(args []string) int {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--ctx-size" || args[i] == "-c" {
			if n, err := strconv.Atoi(args[i+1]); err == nil {
				return n
			}
		}
	}
	return 0
}

func httpError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(b)))
}
