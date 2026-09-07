package openaiapi

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/idgen"
	"github.com/idrak/subc/internal/provider"
	"github.com/idrak/subc/internal/sse"
)

// Handler serves the OpenAI-compatible routes.
type Handler struct {
	Registry *provider.Registry
	Logger   *log.Logger
}

// Register mounts the routes on mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/chat/completions", h.chatCompletions)
	mux.HandleFunc("GET /v1/models", h.listModels)
	mux.HandleFunc("GET /v1/models/{id...}", h.getModel)
}

func (h *Handler) chatCompletions(w http.ResponseWriter, r *http.Request) {
	var req chatRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, core.Errorf(400, "invalid_request_error", "could not parse request body: %v", err))
		return
	}

	cr, err := req.toCore()
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	p, upstream, err := h.Registry.Resolve(r.Context(), cr.Model)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}
	clientModel := cr.Model
	cr.Model = upstream

	stream, err := p.Chat(r.Context(), cr)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	includeUsage := req.StreamOptions != nil && req.StreamOptions.IncludeUsage
	if req.Stream {
		h.streamResponse(w, r, stream, clientModel, includeUsage)
		return
	}
	h.blockingResponse(w, stream, clientModel)
}

func (h *Handler) blockingResponse(w http.ResponseWriter, stream core.Stream, model string) {
	resp, err := core.Collect(stream)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	msg := map[string]any{"role": "assistant"}
	// content must be present, and null rather than "" when the turn produced
	// only tool calls — clients branch on exactly that.
	if resp.Text != "" || len(resp.ToolCalls) == 0 {
		msg["content"] = resp.Text
	} else {
		msg["content"] = nil
	}
	if len(resp.ToolCalls) > 0 {
		calls := make([]map[string]any, 0, len(resp.ToolCalls))
		for i, tc := range resp.ToolCalls {
			id := tc.ID
			if id == "" {
				id = idgen.New("call")
			}
			calls = append(calls, map[string]any{
				"index": i,
				"id":    id,
				"type":  "function",
				"function": map[string]string{
					"name":      tc.Name,
					"arguments": tc.Args,
				},
			})
		}
		msg["tool_calls"] = calls
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":      idgen.New("chatcmpl"),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []map[string]any{{
			"index":         0,
			"message":       msg,
			"finish_reason": finishReason(resp.StopReason),
		}},
		"usage": usageJSON(resp.Usage),
	})
}

func (h *Handler) streamResponse(w http.ResponseWriter, r *http.Request, stream core.Stream, model string, includeUsage bool) {
	defer stream.Close()

	sw, err := sse.NewWriter(w)
	if err != nil {
		writeError(w, core.Errorf(500, "streaming_unsupported", "%v", err))
		return
	}

	id := idgen.New("chatcmpl")
	created := time.Now().Unix()

	chunk := func(delta map[string]any, finish any) error {
		choice := map[string]any{"index": 0, "delta": delta, "finish_reason": finish}
		payload, _ := json.Marshal(map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{choice},
		})
		return sw.Send("", payload)
	}

	// The first chunk announces the role; many clients rely on it.
	if err := chunk(map[string]any{"role": "assistant", "content": ""}, nil); err != nil {
		return
	}

	// Track which tool-call indices have been announced, since the OpenAI
	// format sends id and name once and arguments as deltas thereafter.
	announced := map[int]bool{}
	var usage core.Usage
	stop := core.StopEnd

	for ev := range stream.Events() {
		switch ev.Kind {
		case core.EventTextDelta:
			if err := chunk(map[string]any{"content": ev.Text}, nil); err != nil {
				return
			}

		case core.EventThinkingDelta:
			// Reasoning is surfaced on a non-standard field so that clients
			// which ignore unknown keys are unaffected.
			if err := chunk(map[string]any{"reasoning_content": ev.Text}, nil); err != nil {
				return
			}

		case core.EventToolCallStart:
			announced[ev.Index] = true
			id := ev.ToolCallID
			if id == "" {
				id = idgen.New("call")
			}
			if err := chunk(map[string]any{"tool_calls": []map[string]any{{
				"index": ev.Index,
				"id":    id,
				"type":  "function",
				"function": map[string]string{
					"name":      ev.ToolName,
					"arguments": "",
				},
			}}}, nil); err != nil {
				return
			}

		case core.EventToolCallDelta:
			if !announced[ev.Index] {
				announced[ev.Index] = true
				if err := chunk(map[string]any{"tool_calls": []map[string]any{{
					"index":    ev.Index,
					"id":       idgen.New("call"),
					"type":     "function",
					"function": map[string]string{"name": ev.ToolName, "arguments": ""},
				}}}, nil); err != nil {
					return
				}
			}
			if ev.ArgsDelta == "" {
				continue
			}
			if err := chunk(map[string]any{"tool_calls": []map[string]any{{
				"index":    ev.Index,
				"function": map[string]string{"arguments": ev.ArgsDelta},
			}}}, nil); err != nil {
				return
			}

		case core.EventUsage:
			usage = ev.Usage

		case core.EventDone:
			stop = ev.StopReason
			if ev.Usage != (core.Usage{}) {
				usage = ev.Usage
			}

		case core.EventError:
			// The status line is long gone, so the only honest way to report a
			// mid-stream failure is an error frame followed by [DONE].
			cerr := core.AsError(ev.Err)
			h.logf("stream error: %v", cerr)
			payload, _ := json.Marshal(map[string]any{"error": errorBody(cerr)})
			_ = sw.Send("", payload)
			_ = sw.Send("", []byte("[DONE]"))
			return
		}

		if r.Context().Err() != nil {
			return
		}
	}

	if err := chunk(map[string]any{}, finishReason(stop)); err != nil {
		return
	}
	if includeUsage {
		payload, _ := json.Marshal(map[string]any{
			"id":      id,
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   model,
			"choices": []map[string]any{},
			"usage":   usageJSON(usage),
		})
		_ = sw.Send("", payload)
	}
	_ = sw.Send("", []byte("[DONE]"))
}

func (h *Handler) listModels(w http.ResponseWriter, r *http.Request) {
	models, err := h.Registry.AllModels(r.Context())
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}
	data := make([]map[string]any, 0, len(models)*2)
	seen := map[string]bool{}
	add := func(id, owner string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		data = append(data, map[string]any{
			"id":       id,
			"object":   "model",
			"created":  time.Now().Unix(),
			"owned_by": owner,
		})
	}
	for _, m := range models {
		// Advertise both the bare name and the prefixed one, so a client can
		// disambiguate when two providers offer the same model name.
		add(m.ID, m.Provider)
		add(m.Provider+"/"+m.ID, m.Provider)
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (h *Handler) getModel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, upstream, err := h.Registry.Resolve(r.Context(), id)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":       id,
		"object":   "model",
		"created":  time.Now().Unix(),
		"owned_by": p.Name(),
		"root":     upstream,
	})
}

func usageJSON(u core.Usage) map[string]any {
	out := map[string]any{
		"prompt_tokens":     u.InputTokens,
		"completion_tokens": u.OutputTokens,
		"total_tokens":      u.InputTokens + u.OutputTokens,
	}
	if u.CachedInputTokens > 0 {
		out["prompt_tokens_details"] = map[string]any{"cached_tokens": u.CachedInputTokens}
	}
	if u.ReasoningTokens > 0 {
		out["completion_tokens_details"] = map[string]any{"reasoning_tokens": u.ReasoningTokens}
	}
	return out
}

func errorBody(e *core.Error) map[string]any {
	t := e.Type
	if t == "" {
		switch {
		case e.Status == 401 || e.Status == 403:
			t = "authentication_error"
		case e.Status == 429:
			t = "rate_limit_error"
		case e.Status >= 500:
			t = "api_error"
		default:
			t = "invalid_request_error"
		}
	}
	return map[string]any{
		"message": e.Message,
		"type":    t,
		"code":    e.Code,
		"param":   nil,
	}
}

func writeError(w http.ResponseWriter, e *core.Error) {
	status := e.Status
	if status < 400 || status > 599 {
		status = 500
	}
	writeJSON(w, status, map[string]any{"error": errorBody(e)})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Handler) logf(format string, a ...any) {
	if h.Logger != nil {
		h.Logger.Printf(format, a...)
	}
}
