package codex

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/idrak/subc/internal/core"
)

// The Codex backend speaks the Responses API, not Chat Completions. These
// types cover the subset we emit.

type responsesRequest struct {
	Model             string         `json:"model"`
	Instructions      string         `json:"instructions,omitempty"`
	Input             []inputItem    `json:"input"`
	Tools             []responseTool `json:"tools,omitempty"`
	ToolChoice        any            `json:"tool_choice,omitempty"`
	ParallelToolCalls bool           `json:"parallel_tool_calls"`
	Stream            bool           `json:"stream"`
	Store             bool           `json:"store"`
	Reasoning         *reasoningOpts `json:"reasoning,omitempty"`
	Include           []string       `json:"include,omitempty"`
	MaxOutputTokens   int            `json:"max_output_tokens,omitempty"`
	Temperature       *float64       `json:"temperature,omitempty"`
	TopP              *float64       `json:"top_p,omitempty"`
}

type reasoningOpts struct {
	Effort  string `json:"effort,omitempty"`
	Summary string `json:"summary,omitempty"`
}

type responseTool struct {
	Type        string          `json:"type"` // "function"
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
	Strict      bool            `json:"strict"`
}

// inputItem is the union of everything that can appear in the input array.
type inputItem struct {
	Type string `json:"type"`

	// type == "message"
	Role    string        `json:"role,omitempty"`
	Content []contentPart `json:"content,omitempty"`

	// type == "function_call"
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	CallID    string `json:"call_id,omitempty"`

	// type == "function_call_output"
	Output string `json:"output,omitempty"`
}

type contentPart struct {
	Type     string `json:"type"` // input_text | output_text | input_image
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
}

// emptySchema is what we send for a tool that declares no parameters; the
// backend rejects a missing or null schema.
var emptySchema = json.RawMessage(`{"type":"object","properties":{},"required":[]}`)

// buildRequest translates the canonical request into the Responses payload.
func buildRequest(req *core.Request, upstreamModel string, baseInstructions string) (*responsesRequest, error) {
	out := &responsesRequest{
		Model:             upstreamModel,
		Stream:            true, // we always stream upstream and collect if needed
		Store:             false,
		ParallelToolCalls: true,
		MaxOutputTokens:   req.MaxTokens,
		Temperature:       req.Temperature,
		TopP:              req.TopP,
	}

	// System content becomes `instructions`. The Codex backend expects the
	// harness preamble first; anything the caller supplied is appended so that
	// their instructions win on conflict by being closer to the turn.
	var instr []string
	if baseInstructions != "" {
		instr = append(instr, baseInstructions)
	}
	if s := partsText(req.System); s != "" {
		instr = append(instr, s)
	}
	out.Instructions = strings.Join(instr, "\n\n")

	for _, m := range req.Messages {
		items, err := messageToItems(m)
		if err != nil {
			return nil, err
		}
		out.Input = append(out.Input, items...)
	}
	if len(out.Input) == 0 {
		return nil, core.Errorf(400, "empty_input", "request contains no messages")
	}

	for _, t := range req.Tools {
		schema := json.RawMessage(t.Schema)
		if len(schema) == 0 || string(schema) == "null" {
			schema = emptySchema
		}
		out.Tools = append(out.Tools, responseTool{
			Type:        "function",
			Name:        t.Name,
			Description: t.Description,
			Parameters:  schema,
		})
	}

	switch req.ToolChoice.Mode {
	case "none", "auto", "required":
		out.ToolChoice = req.ToolChoice.Mode
	case "tool":
		out.ToolChoice = map[string]string{"type": "function", "name": req.ToolChoice.Name}
	}

	if effort := normaliseEffort(req.ReasoningEffort); effort != "" {
		out.Reasoning = &reasoningOpts{Effort: effort, Summary: "auto"}
	}

	return out, nil
}

func normaliseEffort(e string) string {
	switch strings.ToLower(strings.TrimSpace(e)) {
	case "minimal", "none":
		return "minimal"
	case "low":
		return "low"
	case "medium", "default":
		return "medium"
	case "high", "max":
		return "high"
	}
	return ""
}

func partsText(parts []core.Part) string {
	var b []string
	for _, p := range parts {
		if p.Kind == core.PartText && p.Text != "" {
			b = append(b, p.Text)
		}
	}
	return strings.Join(b, "\n\n")
}

// messageToItems flattens one canonical message. A single assistant message
// carrying both text and tool calls becomes several input items, which is how
// the Responses API represents that turn.
func messageToItems(m core.Message) ([]inputItem, error) {
	// Tool results are their own item type and carry no role.
	if m.Role == core.RoleTool {
		var items []inputItem
		for _, p := range m.Content {
			if p.Kind != core.PartToolResult {
				continue
			}
			items = append(items, inputItem{
				Type:   "function_call_output",
				CallID: p.ToolCallID,
				Output: p.ToolResult,
			})
		}
		if len(items) == 0 {
			return nil, core.Errorf(400, "bad_tool_message", "tool message has no tool_result content")
		}
		return items, nil
	}

	textType := "input_text"
	if m.Role == core.RoleAssistant {
		textType = "output_text"
	}

	var content []contentPart
	var extra []inputItem

	for _, p := range m.Content {
		switch p.Kind {
		case core.PartText:
			if p.Text != "" {
				content = append(content, contentPart{Type: textType, Text: p.Text})
			}
		case core.PartThinking:
			// Reasoning is not replayable across turns without its opaque
			// signature, so we drop it rather than send something the backend
			// will reject.
		case core.PartImage:
			url := p.URL
			if url == "" && len(p.Data) > 0 {
				mt := p.MediaType
				if mt == "" {
					mt = "image/png"
				}
				url = fmt.Sprintf("data:%s;base64,%s", mt, base64.StdEncoding.EncodeToString(p.Data))
			}
			if url == "" {
				continue
			}
			content = append(content, contentPart{Type: "input_image", ImageURL: url})
		case core.PartToolCall:
			args := p.ToolArgs
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			extra = append(extra, inputItem{
				Type:      "function_call",
				Name:      p.ToolName,
				Arguments: args,
				CallID:    p.ToolCallID,
			})
		case core.PartToolResult:
			extra = append(extra, inputItem{
				Type:   "function_call_output",
				CallID: p.ToolCallID,
				Output: p.ToolResult,
			})
		}
	}

	var items []inputItem
	if len(content) > 0 {
		items = append(items, inputItem{
			Type:    "message",
			Role:    string(m.Role),
			Content: content,
		})
	}
	items = append(items, extra...)
	return items, nil
}
