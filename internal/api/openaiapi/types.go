// Package openaiapi implements the OpenAI Chat Completions surface, which is
// the format the widest range of third-party apps already speak.
package openaiapi

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/idrak/subc/internal/core"
)

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`

	Tools      []chatTool      `json:"tools,omitempty"`
	Functions  []functionDef   `json:"functions,omitempty"` // legacy
	ToolChoice json.RawMessage `json:"tool_choice,omitempty"`

	Stream        bool `json:"stream,omitempty"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options,omitempty"`

	MaxTokens           int      `json:"max_tokens,omitempty"`
	MaxCompletionTokens int      `json:"max_completion_tokens,omitempty"`
	Temperature         *float64 `json:"temperature,omitempty"`
	TopP                *float64 `json:"top_p,omitempty"`
	Stop                any      `json:"stop,omitempty"`
	ReasoningEffort     string   `json:"reasoning_effort,omitempty"`
	User                string   `json:"user,omitempty"`
	N                   int      `json:"n,omitempty"`
}

type chatMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content,omitempty"`
	Name       string          `json:"name,omitempty"`
	ToolCalls  []toolCall      `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

type chatTool struct {
	Type     string      `json:"type"`
	Function functionDef `json:"function"`
}

type functionDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

// contentPart is one element of the array form of message content.
type contentPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL *struct {
		URL string `json:"url"`
	} `json:"image_url,omitempty"`
}

// toCore translates the inbound request into the canonical form.
func (r *chatRequest) toCore() (*core.Request, error) {
	if r.N > 1 {
		return nil, core.Errorf(400, "unsupported_parameter",
			"n > 1 is not supported: this server streams a single completion per request")
	}

	out := &core.Request{
		Model:           r.Model,
		Stream:          r.Stream,
		Temperature:     r.Temperature,
		TopP:            r.TopP,
		ReasoningEffort: r.ReasoningEffort,
		MaxTokens:       r.MaxCompletionTokens,
	}
	if out.MaxTokens == 0 {
		out.MaxTokens = r.MaxTokens
	}
	out.Stop = parseStop(r.Stop)

	for _, m := range r.Messages {
		switch m.Role {
		case "system", "developer":
			parts, err := decodeContent(m.Content)
			if err != nil {
				return nil, err
			}
			out.System = append(out.System, parts...)

		case "user":
			parts, err := decodeContent(m.Content)
			if err != nil {
				return nil, err
			}
			out.Messages = append(out.Messages, core.Message{Role: core.RoleUser, Content: parts})

		case "assistant":
			parts, err := decodeContent(m.Content)
			if err != nil {
				return nil, err
			}
			for _, tc := range m.ToolCalls {
				parts = append(parts, core.Part{
					Kind:       core.PartToolCall,
					ToolCallID: tc.ID,
					ToolName:   tc.Function.Name,
					ToolArgs:   tc.Function.Arguments,
				})
			}
			if len(parts) == 0 {
				continue
			}
			out.Messages = append(out.Messages, core.Message{Role: core.RoleAssistant, Content: parts})

		case "tool", "function":
			text, err := contentAsText(m.Content)
			if err != nil {
				return nil, err
			}
			out.Messages = append(out.Messages, core.Message{
				Role: core.RoleTool,
				Content: []core.Part{{
					Kind:       core.PartToolResult,
					ToolCallID: m.ToolCallID,
					ToolResult: text,
				}},
			})

		default:
			return nil, core.Errorf(400, "invalid_role", "unknown message role %q", m.Role)
		}
	}

	for _, t := range r.Tools {
		if t.Type != "" && t.Type != "function" {
			continue // only function tools have a canonical representation
		}
		out.Tools = append(out.Tools, core.Tool{
			Name:        t.Function.Name,
			Description: t.Function.Description,
			Schema:      t.Function.Parameters,
		})
	}
	for _, f := range r.Functions { // legacy field, still emitted by older SDKs
		out.Tools = append(out.Tools, core.Tool{Name: f.Name, Description: f.Description, Schema: f.Parameters})
	}

	tc, err := parseToolChoice(r.ToolChoice)
	if err != nil {
		return nil, err
	}
	out.ToolChoice = tc

	return out, nil
}

func parseStop(v any) []string {
	switch s := v.(type) {
	case string:
		if s != "" {
			return []string{s}
		}
	case []any:
		var out []string
		for _, item := range s {
			if str, ok := item.(string); ok && str != "" {
				out = append(out, str)
			}
		}
		return out
	}
	return nil
}

func parseToolChoice(raw json.RawMessage) (core.ToolChoice, error) {
	if len(raw) == 0 {
		return core.ToolChoice{}, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		switch s {
		case "auto", "none", "required":
			return core.ToolChoice{Mode: s}, nil
		default:
			return core.ToolChoice{}, core.Errorf(400, "invalid_tool_choice", "unknown tool_choice %q", s)
		}
	}
	var obj struct {
		Type     string `json:"type"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return core.ToolChoice{}, core.Errorf(400, "invalid_tool_choice", "tool_choice is neither a string nor an object")
	}
	if obj.Function.Name == "" {
		return core.ToolChoice{}, core.Errorf(400, "invalid_tool_choice", "tool_choice object is missing function.name")
	}
	return core.ToolChoice{Mode: "tool", Name: obj.Function.Name}, nil
}

// decodeContent handles both the string and array forms of message content.
func decodeContent(raw json.RawMessage) ([]core.Part, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if s == "" {
			return nil, nil
		}
		return []core.Part{core.TextPart(s)}, nil
	}

	var arr []contentPart
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, core.Errorf(400, "invalid_content", "message content must be a string or an array of parts")
	}

	var parts []core.Part
	for _, p := range arr {
		switch p.Type {
		case "text", "input_text", "":
			if p.Text != "" {
				parts = append(parts, core.TextPart(p.Text))
			}
		case "image_url", "input_image":
			if p.ImageURL == nil || p.ImageURL.URL == "" {
				continue
			}
			part, err := imagePart(p.ImageURL.URL)
			if err != nil {
				return nil, err
			}
			parts = append(parts, part)
		}
	}
	return parts, nil
}

func imagePart(url string) (core.Part, error) {
	if !strings.HasPrefix(url, "data:") {
		return core.Part{Kind: core.PartImage, URL: url}, nil
	}
	meta, payload, ok := strings.Cut(strings.TrimPrefix(url, "data:"), ",")
	if !ok {
		return core.Part{}, core.Errorf(400, "invalid_image", "malformed data URL")
	}
	mediaType, encoding, _ := strings.Cut(meta, ";")
	if encoding != "base64" {
		// Passing it through unchanged is more useful than rejecting it, since
		// some providers accept the URL form directly.
		return core.Part{Kind: core.PartImage, URL: url}, nil
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return core.Part{}, core.Errorf(400, "invalid_image", "data URL payload is not valid base64")
	}
	return core.Part{Kind: core.PartImage, MediaType: mediaType, Data: data}, nil
}

func contentAsText(raw json.RawMessage) (string, error) {
	parts, err := decodeContent(raw)
	if err != nil {
		return "", err
	}
	var out []string
	for _, p := range parts {
		if p.Kind == core.PartText {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, "\n"), nil
}

func finishReason(s core.StopReason) string {
	switch s {
	case core.StopToolUse:
		return "tool_calls"
	case core.StopLength:
		return "length"
	case core.StopFiltered:
		return "content_filter"
	default:
		return "stop"
	}
}
