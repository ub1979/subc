package anthropic

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/idrak/subc/internal/core"
)

type messagesRequest struct {
	Model       string          `json:"model"`
	System      []systemBlock   `json:"system,omitempty"`
	Messages    []message       `json:"messages"`
	Tools       []tool          `json:"tools,omitempty"`
	ToolChoice  any             `json:"tool_choice,omitempty"`
	MaxTokens   int             `json:"max_tokens"`
	Temperature *float64        `json:"temperature,omitempty"`
	TopP        *float64        `json:"top_p,omitempty"`
	StopSeq     []string        `json:"stop_sequences,omitempty"`
	Stream      bool            `json:"stream"`
	Thinking    *thinkingConfig `json:"thinking,omitempty"`
}

type thinkingConfig struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

type systemBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type message struct {
	Role    string  `json:"role"`
	Content []block `json:"content"`
}

type block struct {
	Type string `json:"type"`

	Text string `json:"text,omitempty"`

	// tool_use
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`

	// tool_result
	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`

	// image
	Source *imageSource `json:"source,omitempty"`
}

type imageSource struct {
	Type      string `json:"type"` // "base64" | "url"
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`
}

type tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// claudeCodePreamble must be the first system block when authenticating with a
// Claude Code subscription token. The API rejects OAuth-authenticated requests
// that do not identify themselves this way.
const claudeCodePreamble = "You are Claude Code, Anthropic's official CLI for Claude."

var emptySchema = json.RawMessage(`{"type":"object","properties":{}}`)

func buildRequest(req *core.Request, upstreamModel string, oauth bool, defaultMaxTokens int) (*messagesRequest, error) {
	out := &messagesRequest{
		Model:       upstreamModel,
		Stream:      true,
		MaxTokens:   req.MaxTokens,
		Temperature: req.Temperature,
		TopP:        req.TopP,
		StopSeq:     req.Stop,
	}
	if out.MaxTokens <= 0 {
		out.MaxTokens = defaultMaxTokens
	}

	if oauth {
		out.System = append(out.System, systemBlock{Type: "text", Text: claudeCodePreamble})
	}
	for _, p := range req.System {
		if p.Kind == core.PartText && strings.TrimSpace(p.Text) != "" {
			out.System = append(out.System, systemBlock{Type: "text", Text: p.Text})
		}
	}

	for _, m := range req.Messages {
		msg, ok := convertMessage(m)
		if ok {
			out.Messages = append(out.Messages, msg)
		}
	}
	if len(out.Messages) == 0 {
		return nil, core.Errorf(400, "empty_input", "request contains no messages")
	}
	// The API requires alternating roles starting with user; merge adjacent
	// same-role messages rather than rejecting input other surfaces accept.
	out.Messages = mergeAdjacent(out.Messages)
	if out.Messages[0].Role != "user" {
		out.Messages = append([]message{{
			Role:    "user",
			Content: []block{{Type: "text", Text: "(continue)"}},
		}}, out.Messages...)
	}

	for _, t := range req.Tools {
		schema := json.RawMessage(t.Schema)
		if len(schema) == 0 || string(schema) == "null" {
			schema = emptySchema
		}
		out.Tools = append(out.Tools, tool{Name: t.Name, Description: t.Description, InputSchema: schema})
	}

	switch req.ToolChoice.Mode {
	case "auto":
		out.ToolChoice = map[string]string{"type": "auto"}
	case "none":
		out.ToolChoice = map[string]string{"type": "none"}
	case "required":
		out.ToolChoice = map[string]string{"type": "any"}
	case "tool":
		out.ToolChoice = map[string]string{"type": "tool", "name": req.ToolChoice.Name}
	}

	// Extended thinking needs a token budget strictly below max_tokens.
	if budget := thinkingBudget(req.ReasoningEffort, out.MaxTokens); budget > 0 {
		out.Thinking = &thinkingConfig{Type: "enabled", BudgetTokens: budget}
		// Thinking is incompatible with a temperature other than 1.
		out.Temperature = nil
		out.TopP = nil
	}

	return out, nil
}

func thinkingBudget(effort string, maxTokens int) int {
	var budget int
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "low":
		budget = 4096
	case "medium":
		budget = 10000
	case "high", "max":
		budget = 24000
	default:
		return 0
	}
	if budget >= maxTokens {
		budget = maxTokens - 1024
	}
	if budget < 1024 {
		return 0
	}
	return budget
}

func convertMessage(m core.Message) (message, bool) {
	role := "user"
	switch m.Role {
	case core.RoleAssistant:
		role = "assistant"
	case core.RoleTool, core.RoleUser:
		role = "user" // tool results are user-role blocks in this API
	case core.RoleSystem:
		// A system message reaching here was not hoisted into System; fold it
		// into the conversation rather than dropping it.
		role = "user"
	}

	var blocks []block
	for _, p := range m.Content {
		switch p.Kind {
		case core.PartText:
			if p.Text != "" {
				blocks = append(blocks, block{Type: "text", Text: p.Text})
			}
		case core.PartThinking:
			// Dropped: replaying thinking requires its cryptographic signature,
			// which the canonical form does not carry.
		case core.PartImage:
			src := &imageSource{Type: "base64", MediaType: p.MediaType}
			if len(p.Data) > 0 {
				if src.MediaType == "" {
					src.MediaType = "image/png"
				}
				src.Data = base64.StdEncoding.EncodeToString(p.Data)
			} else if p.URL != "" {
				src = &imageSource{Type: "url", URL: p.URL}
			} else {
				continue
			}
			blocks = append(blocks, block{Type: "image", Source: src})
		case core.PartToolCall:
			args := p.ToolArgs
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			blocks = append(blocks, block{
				Type:  "tool_use",
				ID:    p.ToolCallID,
				Name:  p.ToolName,
				Input: json.RawMessage(args),
			})
		case core.PartToolResult:
			blocks = append(blocks, block{
				Type:      "tool_result",
				ToolUseID: p.ToolCallID,
				Content:   p.ToolResult,
				IsError:   p.ToolIsError,
			})
		}
	}
	if len(blocks) == 0 {
		return message{}, false
	}
	return message{Role: role, Content: blocks}, true
}

func mergeAdjacent(msgs []message) []message {
	out := msgs[:0:0]
	for _, m := range msgs {
		if n := len(out); n > 0 && out[n-1].Role == m.Role {
			out[n-1].Content = append(out[n-1].Content, m.Content...)
			continue
		}
		out = append(out, m)
	}
	return out
}
