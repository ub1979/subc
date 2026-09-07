package anthropicapi

import (
	"encoding/json"
	"log"
	"net/http"

	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/idgen"
	"github.com/idrak/subc/internal/provider"
	"github.com/idrak/subc/internal/sse"
)

type Handler struct {
	Registry *provider.Registry
	Logger   *log.Logger
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/messages", h.messages)
}

func (h *Handler) messages(w http.ResponseWriter, r *http.Request) {
	var req messagesRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, core.Errorf(400, "invalid_request_error", "could not parse request body: %v", err))
		return
	}
	if req.MaxTokens <= 0 {
		writeError(w, core.Errorf(400, "invalid_request_error", "max_tokens is required and must be positive"))
		return
	}

	cr, err := req.toCore()
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}
	if len(cr.Messages) == 0 {
		writeError(w, core.Errorf(400, "invalid_request_error", "messages must not be empty"))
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

	if req.Stream {
		h.streamResponse(w, r, stream, clientModel)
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

	content := []map[string]any{}
	if resp.Text != "" {
		content = append(content, map[string]any{"type": "text", "text": resp.Text})
	}
	for _, tc := range resp.ToolCalls {
		id := tc.ID
		if id == "" {
			id = idgen.New("toolu")
		}
		content = append(content, map[string]any{
			"type":  "tool_use",
			"id":    id,
			"name":  tc.Name,
			"input": json.RawMessage(tc.Args),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":            idgen.New("msg"),
		"type":          "message",
		"role":          "assistant",
		"model":         model,
		"content":       content,
		"stop_reason":   stopReason(resp.StopReason),
		"stop_sequence": nil,
		"usage": map[string]any{
			"input_tokens":  resp.Usage.InputTokens,
			"output_tokens": resp.Usage.OutputTokens,
		},
	})
}

// streamResponse emits the Messages event sequence. The block index is shared
// between text and tool_use blocks, which is why it is tracked separately from
// the canonical tool-call index.
func (h *Handler) streamResponse(w http.ResponseWriter, r *http.Request, stream core.Stream, model string) {
	defer stream.Close()

	sw, err := sse.NewWriter(w)
	if err != nil {
		writeError(w, core.Errorf(500, "api_error", "%v", err))
		return
	}

	msgID := idgen.New("msg")
	send := func(kind string, v any) error {
		payload, _ := json.Marshal(v)
		return sw.Send(kind, payload)
	}

	if err := send("message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            msgID,
			"type":          "message",
			"role":          "assistant",
			"model":         model,
			"content":       []any{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage":         map[string]any{"input_tokens": 0, "output_tokens": 0},
		},
	}); err != nil {
		return
	}

	blockIdx := -1
	textOpen := false
	toolBlock := map[int]int{} // canonical tool index -> wire block index
	var usage core.Usage
	stop := core.StopEnd

	closeBlock := func() error {
		if blockIdx < 0 {
			return nil
		}
		err := send("content_block_stop", map[string]any{"type": "content_block_stop", "index": blockIdx})
		textOpen = false
		return err
	}

	for ev := range stream.Events() {
		switch ev.Kind {
		case core.EventTextDelta:
			if !textOpen {
				if err := closeBlock(); err != nil {
					return
				}
				blockIdx++
				textOpen = true
				if err := send("content_block_start", map[string]any{
					"type":          "content_block_start",
					"index":         blockIdx,
					"content_block": map[string]any{"type": "text", "text": ""},
				}); err != nil {
					return
				}
			}
			if err := send("content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": blockIdx,
				"delta": map[string]any{"type": "text_delta", "text": ev.Text},
			}); err != nil {
				return
			}

		case core.EventThinkingDelta:
			// Not forwarded: a thinking block without its signature is invalid
			// input for the next turn, so emitting one would poison replay.

		case core.EventToolCallStart:
			if err := closeBlock(); err != nil {
				return
			}
			blockIdx++
			toolBlock[ev.Index] = blockIdx
			id := ev.ToolCallID
			if id == "" {
				id = idgen.New("toolu")
			}
			if err := send("content_block_start", map[string]any{
				"type":  "content_block_start",
				"index": blockIdx,
				"content_block": map[string]any{
					"type":  "tool_use",
					"id":    id,
					"name":  ev.ToolName,
					"input": map[string]any{},
				},
			}); err != nil {
				return
			}

		case core.EventToolCallDelta:
			bi, ok := toolBlock[ev.Index]
			if !ok || ev.ArgsDelta == "" {
				continue
			}
			if err := send("content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": bi,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": ev.ArgsDelta},
			}); err != nil {
				return
			}

		case core.EventToolCallEnd:
			if bi, ok := toolBlock[ev.Index]; ok && bi == blockIdx {
				if err := closeBlock(); err != nil {
					return
				}
				blockIdx = bi // keep numbering monotonic for the next block
			}

		case core.EventUsage:
			usage = ev.Usage

		case core.EventDone:
			stop = ev.StopReason
			if ev.Usage != (core.Usage{}) {
				usage = ev.Usage
			}

		case core.EventError:
			cerr := core.AsError(ev.Err)
			h.logf("stream error: %v", cerr)
			_ = send("error", map[string]any{"type": "error", "error": errorBody(cerr)})
			return
		}

		if r.Context().Err() != nil {
			return
		}
	}

	if err := closeBlock(); err != nil {
		return
	}
	if err := send("message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": stopReason(stop), "stop_sequence": nil},
		"usage": map[string]any{"output_tokens": usage.OutputTokens},
	}); err != nil {
		return
	}
	_ = send("message_stop", map[string]any{"type": "message_stop"})
}

func errorBody(e *core.Error) map[string]any {
	t := e.Type
	if t == "" {
		switch {
		case e.Status == 401 || e.Status == 403:
			t = "authentication_error"
		case e.Status == 404:
			t = "not_found_error"
		case e.Status == 429:
			t = "rate_limit_error"
		case e.Status >= 500:
			t = "api_error"
		default:
			t = "invalid_request_error"
		}
	}
	return map[string]any{"type": t, "message": e.Message}
}

func writeError(w http.ResponseWriter, e *core.Error) {
	status := e.Status
	if status < 400 || status > 599 {
		status = 500
	}
	writeJSON(w, status, map[string]any{"type": "error", "error": errorBody(e)})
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
