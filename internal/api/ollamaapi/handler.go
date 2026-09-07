// Package ollamaapi implements the subset of Ollama's HTTP API that apps
// actually use for chat, so that anything already pointed at a local Ollama
// can be pointed here instead.
//
// Note the wire format: Ollama streams newline-delimited JSON objects, not
// Server-Sent Events. Clients read it with a JSON decoder in a loop, so an
// SSE-shaped response would fail to parse.
package ollamaapi

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/idgen"
	"github.com/idrak/subc/internal/provider"
)

// reportedVersion is what /api/version claims. Clients gate features on this,
// so it must look like a recent Ollama rather than an empty string.
const reportedVersion = "0.5.7"

type Handler struct {
	Registry *provider.Registry
	Logger   *log.Logger
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tags", h.tags)
	mux.HandleFunc("GET /api/version", h.version)
	mux.HandleFunc("GET /api/ps", h.ps)
	mux.HandleFunc("POST /api/chat", h.chat)
	mux.HandleFunc("POST /api/generate", h.generate)
	mux.HandleFunc("POST /api/show", h.show)
	// Model management is meaningless here: nothing is downloaded or stored.
	for _, p := range []string{"POST /api/pull", "POST /api/push", "POST /api/create", "DELETE /api/delete", "POST /api/copy"} {
		mux.HandleFunc(p, h.unsupported)
	}
}

// ---- requests ----

type chatRequest struct {
	Model     string          `json:"model"`
	Messages  []chatMessage   `json:"messages"`
	Tools     []ollamaTool    `json:"tools,omitempty"`
	Stream    *bool           `json:"stream,omitempty"`
	Format    json.RawMessage `json:"format,omitempty"`
	Options   *options        `json:"options,omitempty"`
	KeepAlive any             `json:"keep_alive,omitempty"`
}

type chatMessage struct {
	Role      string   `json:"role"`
	Content   string   `json:"content"`
	Images    []string `json:"images,omitempty"`
	ToolCalls []struct {
		Function struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls,omitempty"`
	ToolName string `json:"tool_name,omitempty"`
}

type ollamaTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

type options struct {
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`
	NumPredict  *int     `json:"num_predict,omitempty"`
	Stop        []string `json:"stop,omitempty"`
}

type generateRequest struct {
	Model   string   `json:"model"`
	Prompt  string   `json:"prompt"`
	Suffix  string   `json:"suffix,omitempty"`
	System  string   `json:"system,omitempty"`
	Images  []string `json:"images,omitempty"`
	Stream  *bool    `json:"stream,omitempty"`
	Options *options `json:"options,omitempty"`
	Raw     bool     `json:"raw,omitempty"`
}

func (o *options) apply(req *core.Request) {
	if o == nil {
		return
	}
	req.Temperature = o.Temperature
	req.TopP = o.TopP
	req.Stop = o.Stop
	if o.NumPredict != nil && *o.NumPredict > 0 {
		req.MaxTokens = *o.NumPredict
	}
}

func (r *chatRequest) toCore() (*core.Request, error) {
	out := &core.Request{Model: r.Model}
	r.Options.apply(out)

	// Ollama streams by default; absence of the field means true.
	out.Stream = r.Stream == nil || *r.Stream

	for _, m := range r.Messages {
		switch m.Role {
		case "system":
			if m.Content != "" {
				out.System = append(out.System, core.TextPart(m.Content))
			}
		case "assistant":
			var parts []core.Part
			if m.Content != "" {
				parts = append(parts, core.TextPart(m.Content))
			}
			for _, tc := range m.ToolCalls {
				args := string(tc.Function.Arguments)
				if args == "" || args == "null" {
					args = "{}"
				}
				parts = append(parts, core.Part{
					Kind:       core.PartToolCall,
					ToolCallID: idgen.New("call"),
					ToolName:   tc.Function.Name,
					ToolArgs:   args,
				})
			}
			if len(parts) > 0 {
				out.Messages = append(out.Messages, core.Message{Role: core.RoleAssistant, Content: parts})
			}
		case "tool":
			out.Messages = append(out.Messages, core.Message{
				Role: core.RoleTool,
				Content: []core.Part{{
					Kind:       core.PartToolResult,
					ToolCallID: m.ToolName,
					ToolResult: m.Content,
				}},
			})
		default: // user
			parts, err := userParts(m.Content, m.Images)
			if err != nil {
				return nil, err
			}
			if len(parts) > 0 {
				out.Messages = append(out.Messages, core.Message{Role: core.RoleUser, Content: parts})
			}
		}
	}

	for _, t := range r.Tools {
		out.Tools = append(out.Tools, core.Tool{
			Name:        t.Function.Name,
			Description: t.Function.Description,
			Schema:      t.Function.Parameters,
		})
	}

	// Ollama's structured-output field has no canonical equivalent; ask for it
	// in words rather than silently ignoring it.
	if len(r.Format) > 0 && string(r.Format) != "null" && string(r.Format) != `""` {
		out.System = append(out.System, core.TextPart(
			"Respond with a single valid JSON value and no surrounding prose or code fences."))
	}

	if len(out.Messages) == 0 {
		return nil, core.Errorf(400, "invalid_request", "messages must not be empty")
	}
	return out, nil
}

func userParts(content string, images []string) ([]core.Part, error) {
	var parts []core.Part
	if content != "" {
		parts = append(parts, core.TextPart(content))
	}
	for _, img := range images {
		// Ollama sends raw base64, sometimes as a data URL.
		payload := img
		mediaType := "image/png"
		if strings.HasPrefix(img, "data:") {
			meta, rest, ok := strings.Cut(strings.TrimPrefix(img, "data:"), ",")
			if !ok {
				continue
			}
			mt, _, _ := strings.Cut(meta, ";")
			if mt != "" {
				mediaType = mt
			}
			payload = rest
		}
		data, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return nil, core.Errorf(400, "invalid_request", "image is not valid base64")
		}
		parts = append(parts, core.Part{Kind: core.PartImage, MediaType: mediaType, Data: data})
	}
	return parts, nil
}

// ---- handlers ----

func (h *Handler) chat(w http.ResponseWriter, r *http.Request) {
	var req chatRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&req); err != nil {
		writeError(w, core.Errorf(400, "invalid_request", "could not parse request body: %v", err))
		return
	}
	cr, err := req.toCore()
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}
	h.run(w, r, cr, false)
}

func (h *Handler) generate(w http.ResponseWriter, r *http.Request) {
	var req generateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20)).Decode(&req); err != nil {
		writeError(w, core.Errorf(400, "invalid_request", "could not parse request body: %v", err))
		return
	}
	cr := &core.Request{Model: req.Model}
	req.Options.apply(cr)
	cr.Stream = req.Stream == nil || *req.Stream
	if req.System != "" {
		cr.System = append(cr.System, core.TextPart(req.System))
	}
	parts, err := userParts(req.Prompt, req.Images)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}
	if len(parts) == 0 {
		writeError(w, core.Errorf(400, "invalid_request", "prompt must not be empty"))
		return
	}
	cr.Messages = []core.Message{{Role: core.RoleUser, Content: parts}}
	h.run(w, r, cr, true)
}

// run is shared by /api/chat and /api/generate, which differ only in whether
// the assistant text is reported under "message" or "response".
func (h *Handler) run(w http.ResponseWriter, r *http.Request, cr *core.Request, generate bool) {
	p, upstream, err := h.Registry.Resolve(r.Context(), cr.Model)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}
	clientModel := cr.Model
	cr.Model = upstream

	started := time.Now()
	stream, err := p.Chat(r.Context(), cr)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}

	if !cr.Stream {
		resp, err := core.Collect(stream)
		if err != nil {
			writeError(w, core.AsError(err))
			return
		}
		body := h.finalFrame(clientModel, resp, started, generate, true)
		if generate {
			body["response"] = resp.Text
		} else {
			body["message"] = assistantMessage(resp)
		}
		writeJSON(w, http.StatusOK, body)
		return
	}

	h.streamNDJSON(w, r, stream, clientModel, started, generate)
}

func (h *Handler) streamNDJSON(w http.ResponseWriter, r *http.Request, stream core.Stream, model string, started time.Time, generate bool) {
	defer stream.Close()

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, core.Errorf(500, "streaming_unsupported", "response writer cannot flush"))
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	enc := json.NewEncoder(w)
	emit := func(v any) bool {
		if err := enc.Encode(v); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	// Ollama has no incremental tool-call representation: calls are delivered
	// whole, in the final frame. Accumulate them here.
	type pending struct {
		name string
		args strings.Builder
	}
	order := []int{}
	calls := map[int]*pending{}
	get := func(i int) *pending {
		if c, ok := calls[i]; ok {
			return c
		}
		c := &pending{}
		calls[i] = c
		order = append(order, i)
		return c
	}

	var usage core.Usage
	stop := core.StopEnd

	for ev := range stream.Events() {
		switch ev.Kind {
		case core.EventTextDelta:
			frame := map[string]any{
				"model":      model,
				"created_at": time.Now().UTC().Format(time.RFC3339Nano),
				"done":       false,
			}
			if generate {
				frame["response"] = ev.Text
			} else {
				frame["message"] = map[string]any{"role": "assistant", "content": ev.Text}
			}
			if !emit(frame) {
				return
			}

		case core.EventThinkingDelta:
			frame := map[string]any{
				"model":      model,
				"created_at": time.Now().UTC().Format(time.RFC3339Nano),
				"done":       false,
			}
			if generate {
				frame["thinking"] = ev.Text
			} else {
				frame["message"] = map[string]any{"role": "assistant", "content": "", "thinking": ev.Text}
			}
			if !emit(frame) {
				return
			}

		case core.EventToolCallStart:
			c := get(ev.Index)
			if ev.ToolName != "" {
				c.name = ev.ToolName
			}
			c.args.WriteString(ev.ArgsDelta)

		case core.EventToolCallDelta:
			get(ev.Index).args.WriteString(ev.ArgsDelta)

		case core.EventToolCallEnd:
			c := get(ev.Index)
			if ev.ToolName != "" {
				c.name = ev.ToolName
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
			// Mid-stream, the only channel left is a final frame carrying the
			// error, which Ollama clients surface to the user.
			emit(map[string]any{"model": model, "error": cerr.Message, "done": true})
			return
		}

		if r.Context().Err() != nil {
			return
		}
	}

	resp := &core.Response{Model: model, StopReason: stop, Usage: usage}
	for _, i := range order {
		c := calls[i]
		args := c.args.String()
		if args == "" {
			args = "{}"
		}
		resp.ToolCalls = append(resp.ToolCalls, core.ToolCall{Name: c.name, Args: args})
	}

	final := h.finalFrame(model, resp, started, generate, false)
	if generate {
		final["response"] = ""
	} else {
		final["message"] = assistantMessage(resp)
	}
	emit(final)
}

// finalFrame builds the terminal object. The duration fields are what Ollama
// clients read to display tokens/second; they are reported honestly as
// measured here, with the ones we cannot know left at zero.
func (h *Handler) finalFrame(model string, resp *core.Response, started time.Time, generate, blocking bool) map[string]any {
	elapsed := time.Since(started).Nanoseconds()
	reason := "stop"
	if resp.StopReason == core.StopLength {
		reason = "length"
	}
	return map[string]any{
		"model":                model,
		"created_at":           time.Now().UTC().Format(time.RFC3339Nano),
		"done":                 true,
		"done_reason":          reason,
		"total_duration":       elapsed,
		"load_duration":        0,
		"prompt_eval_count":    resp.Usage.InputTokens,
		"prompt_eval_duration": 0,
		"eval_count":           resp.Usage.OutputTokens,
		"eval_duration":        elapsed,
	}
}

func assistantMessage(resp *core.Response) map[string]any {
	msg := map[string]any{"role": "assistant", "content": resp.Text}
	if len(resp.ToolCalls) > 0 {
		tc := make([]map[string]any, 0, len(resp.ToolCalls))
		for _, c := range resp.ToolCalls {
			tc = append(tc, map[string]any{
				"function": map[string]any{
					"name":      c.Name,
					"arguments": json.RawMessage(c.Args),
				},
			})
		}
		msg["tool_calls"] = tc
	}
	return msg
}

func (h *Handler) tags(w http.ResponseWriter, r *http.Request) {
	models, err := h.Registry.AllModels(r.Context())
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}
	out := make([]map[string]any, 0, len(models))
	for _, m := range models {
		out = append(out, tagEntry(m))
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": out})
}

func tagEntry(m core.Model) map[string]any {
	// Ollama names carry a tag; clients display and re-send the full string.
	name := m.Provider + "/" + m.ID + ":latest"
	family := m.Family
	if family == "" {
		family = m.Provider
	}
	return map[string]any{
		"name":        name,
		"model":       name,
		"modified_at": time.Now().UTC().Format(time.RFC3339Nano),
		// Size is required by the schema but meaningless for a remote model;
		// a nonzero placeholder keeps clients from rendering "0 B".
		"size":   1,
		"digest": fmt.Sprintf("%x", []byte(name)),
		"details": map[string]any{
			"parent_model":       "",
			"format":             "api",
			"family":             family,
			"families":           []string{family},
			"parameter_size":     "remote",
			"quantization_level": "none",
		},
	}
}

func (h *Handler) show(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
		Name  string `json:"name"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
	name := req.Model
	if name == "" {
		name = req.Name
	}

	p, upstream, err := h.Registry.Resolve(r.Context(), name)
	if err != nil {
		writeError(w, core.AsError(err))
		return
	}
	var found core.Model
	if models, err := p.Models(r.Context()); err == nil {
		for _, m := range models {
			if m.UpstreamID == upstream || m.ID == upstream {
				found = m
				break
			}
		}
	}
	if found.ID == "" {
		found = core.Model{ID: upstream, Provider: p.Name(), UpstreamID: upstream}
	}

	caps := []string{"completion"}
	if found.Supports("tools") {
		caps = append(caps, "tools")
	}
	if found.Supports("vision") {
		caps = append(caps, "vision")
	}

	info := map[string]any{
		"general.architecture": found.Family,
	}
	if found.ContextLen > 0 {
		info["general.context_length"] = found.ContextLen
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"license":      "Served through the upstream provider's own terms.",
		"modelfile":    "# served by subc; no local model file exists",
		"parameters":   "",
		"template":     "",
		"details":      tagEntry(found)["details"],
		"model_info":   info,
		"capabilities": caps,
	})
}

func (h *Handler) version(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"version": reportedVersion})
}

// ps reports running models. Nothing is loaded locally, so the list is empty;
// clients treat that as "idle" rather than as an error.
func (h *Handler) ps(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"models": []any{}})
}

func (h *Handler) unsupported(w http.ResponseWriter, r *http.Request) {
	writeError(w, core.Errorf(501, "not_supported",
		"%s is not supported: this server proxies remote subscriptions and does not manage local models", r.URL.Path))
}

func writeError(w http.ResponseWriter, e *core.Error) {
	status := e.Status
	if status < 400 || status > 599 {
		status = 500
	}
	writeJSON(w, status, map[string]any{"error": e.Message})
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
