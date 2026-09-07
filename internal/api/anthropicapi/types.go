// Package anthropicapi implements the Anthropic Messages surface, so that
// Claude Code itself and any Anthropic-SDK app can point at this server.
package anthropicapi

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/idrak/subc/internal/core"
)

type messagesRequest struct {
	Model      string          `json:"model"`
	System     json.RawMessage `json:"system,omitempty"`
	Messages   []inMessage     `json:"messages"`
	Tools      []inTool        `json:"tools,omitempty"`
	ToolChoice json.RawMessage `json:"tool_choice,omitempty"`

	MaxTokens   int      `json:"max_tokens"`
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`
	StopSeq     []string `json:"stop_sequences,omitempty"`
	Stream      bool     `json:"stream,omitempty"`

	Thinking *struct {
		Type         string `json:"type"`
		BudgetTokens int    `json:"budget_tokens"`
	} `json:"thinking,omitempty"`
}

type inMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type inBlock struct {
	Type string `json:"type"`

	Text string `json:"text,omitempty"`

	// tool_use
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`

	// tool_result
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`

	// image
	Source *struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
		URL       string `json:"url"`
	} `json:"source,omitempty"`
}

type inTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema,omitempty"`
}

func (r *messagesRequest) toCore() (*core.Request, error) {
	out := &core.Request{
		Model:       r.Model,
		Stream:      r.Stream,
		MaxTokens:   r.MaxTokens,
		Temperature: r.Temperature,
		TopP:        r.TopP,
		Stop:        r.StopSeq,
	}

	sys, err := decodeSystem(r.System)
	if err != nil {
		return nil, err
	}
	out.System = sys

	if r.Thinking != nil && r.Thinking.Type == "enabled" {
		switch {
		case r.Thinking.BudgetTokens >= 16000:
			out.ReasoningEffort = "high"
		case r.Thinking.BudgetTokens >= 8000:
			out.ReasoningEffort = "medium"
		default:
			out.ReasoningEffort = "low"
		}
	}

	for _, m := range r.Messages {
		blocks, err := decodeBlocks(m.Content)
		if err != nil {
			return nil, err
		}
		role := core.RoleUser
		if m.Role == "assistant" {
			role = core.RoleAssistant
		}
		// Tool results arrive as user-role blocks; split them onto their own
		// canonical tool message so providers that separate them can.
		var normal, results []core.Part
		for _, b := range blocks {
			if b.Kind == core.PartToolResult {
				results = append(results, b)
			} else {
				normal = append(normal, b)
			}
		}
		if len(results) > 0 {
			out.Messages = append(out.Messages, core.Message{Role: core.RoleTool, Content: results})
		}
		if len(normal) > 0 {
			out.Messages = append(out.Messages, core.Message{Role: role, Content: normal})
		}
	}

	for _, t := range r.Tools {
		out.Tools = append(out.Tools, core.Tool{
			Name:        t.Name,
			Description: t.Description,
			Schema:      t.InputSchema,
		})
	}

	tc, err := decodeToolChoice(r.ToolChoice)
	if err != nil {
		return nil, err
	}
	out.ToolChoice = tc

	return out, nil
}

func decodeSystem(raw json.RawMessage) ([]core.Part, error) {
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
	var blocks []inBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, core.Errorf(400, "invalid_request_error", "system must be a string or an array of text blocks")
	}
	var parts []core.Part
	for _, b := range blocks {
		if b.Text != "" {
			parts = append(parts, core.TextPart(b.Text))
		}
	}
	return parts, nil
}

func decodeBlocks(raw json.RawMessage) ([]core.Part, error) {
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

	var blocks []inBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return nil, core.Errorf(400, "invalid_request_error", "message content must be a string or an array of blocks")
	}

	var parts []core.Part
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text != "" {
				parts = append(parts, core.TextPart(b.Text))
			}
		case "thinking", "redacted_thinking":
			// Not replayable without its signature; dropped deliberately.
		case "tool_use":
			args := string(b.Input)
			if args == "" || args == "null" {
				args = "{}"
			}
			parts = append(parts, core.Part{
				Kind:       core.PartToolCall,
				ToolCallID: b.ID,
				ToolName:   b.Name,
				ToolArgs:   args,
			})
		case "tool_result":
			text, err := toolResultText(b.Content)
			if err != nil {
				return nil, err
			}
			parts = append(parts, core.Part{
				Kind:        core.PartToolResult,
				ToolCallID:  b.ToolUseID,
				ToolResult:  text,
				ToolIsError: b.IsError,
			})
		case "image":
			if b.Source == nil {
				continue
			}
			if b.Source.Type == "url" && b.Source.URL != "" {
				parts = append(parts, core.Part{Kind: core.PartImage, URL: b.Source.URL})
				continue
			}
			data, err := base64.StdEncoding.DecodeString(b.Source.Data)
			if err != nil {
				return nil, core.Errorf(400, "invalid_request_error", "image source data is not valid base64")
			}
			parts = append(parts, core.Part{Kind: core.PartImage, MediaType: b.Source.MediaType, Data: data})
		}
	}
	return parts, nil
}

// toolResultText flattens the several shapes a tool_result content may take.
func toolResultText(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, nil
	}
	var blocks []inBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		// An arbitrary JSON value is still a legitimate result; pass it
		// through verbatim rather than failing the request.
		return string(raw), nil
	}
	var out []string
	for _, b := range blocks {
		if b.Text != "" {
			out = append(out, b.Text)
		}
	}
	return strings.Join(out, "\n"), nil
}

func decodeToolChoice(raw json.RawMessage) (core.ToolChoice, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return core.ToolChoice{}, nil
	}
	var obj struct {
		Type string `json:"type"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return core.ToolChoice{}, core.Errorf(400, "invalid_request_error", "tool_choice must be an object")
	}
	switch obj.Type {
	case "auto":
		return core.ToolChoice{Mode: "auto"}, nil
	case "any":
		return core.ToolChoice{Mode: "required"}, nil
	case "none":
		return core.ToolChoice{Mode: "none"}, nil
	case "tool":
		return core.ToolChoice{Mode: "tool", Name: obj.Name}, nil
	}
	return core.ToolChoice{}, nil
}

func stopReason(s core.StopReason) string {
	switch s {
	case core.StopToolUse:
		return "tool_use"
	case core.StopLength:
		return "max_tokens"
	case core.StopFiltered:
		return "refusal"
	default:
		return "end_turn"
	}
}
