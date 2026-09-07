// Package core defines the provider-neutral request/response vocabulary that
// every inbound API surface translates *into*, and every provider adapter
// translates *out of*. Nothing in here may import a provider or an api package.
package core

import "time"

// Role of a message author.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// PartKind discriminates the union in Part.
type PartKind string

const (
	PartText       PartKind = "text"
	PartImage      PartKind = "image"
	PartToolCall   PartKind = "tool_call"
	PartToolResult PartKind = "tool_result"
	PartThinking   PartKind = "thinking"
)

// Part is one element of a message's content. Exactly one of the payload
// fields is meaningful, selected by Kind.
type Part struct {
	Kind PartKind `json:"kind"`

	// PartText, PartThinking
	Text string `json:"text,omitempty"`

	// PartImage. Data is raw bytes; MediaType is e.g. "image/png".
	// URL is used instead when the source is remote and the provider can fetch it.
	MediaType string `json:"media_type,omitempty"`
	Data      []byte `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`

	// PartToolCall
	ToolCallID string `json:"tool_call_id,omitempty"`
	ToolName   string `json:"tool_name,omitempty"`
	ToolArgs   string `json:"tool_args,omitempty"` // raw JSON object

	// PartToolResult
	ToolResult  string `json:"tool_result,omitempty"`
	ToolIsError bool   `json:"tool_is_error,omitempty"`
}

func TextPart(s string) Part { return Part{Kind: PartText, Text: s} }

// Message is one turn of the conversation.
type Message struct {
	Role    Role   `json:"role"`
	Content []Part `json:"content"`
}

// Text flattens all text parts of a message, ignoring everything else.
func (m Message) Text() string {
	var b []byte
	for _, p := range m.Content {
		if p.Kind == PartText {
			if len(b) > 0 {
				b = append(b, '\n')
			}
			b = append(b, p.Text...)
		}
	}
	return string(b)
}

// Tool is a function the caller is offering to the model.
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Schema is a raw JSON Schema object describing the parameters.
	Schema []byte `json:"schema,omitempty"`
}

// ToolChoice constrains tool selection.
type ToolChoice struct {
	Mode string `json:"mode,omitempty"` // "", "auto", "none", "required", "tool"
	Name string `json:"name,omitempty"` // when Mode == "tool"
}

// Request is the canonical inference request.
type Request struct {
	// Model is the caller-facing model name, e.g. "gpt-5-codex" or
	// "codex/gpt-5". Routing resolves this to a provider + upstream model.
	Model string `json:"model"`

	// System holds system-level instructions, kept separate from Messages
	// because several providers require that separation.
	System []Part `json:"system,omitempty"`

	Messages []Message `json:"messages"`

	Tools      []Tool     `json:"tools,omitempty"`
	ToolChoice ToolChoice `json:"tool_choice,omitempty"`

	MaxTokens   int      `json:"max_tokens,omitempty"`
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`
	Stop        []string `json:"stop,omitempty"`

	// ReasoningEffort is "minimal" | "low" | "medium" | "high" where supported.
	ReasoningEffort string `json:"reasoning_effort,omitempty"`

	// Stream reflects what the *client* asked for. Providers always stream
	// internally; this only decides how the API surface renders the result.
	Stream bool `json:"stream,omitempty"`

	// Metadata carries surface-specific hints that must survive translation.
	Metadata map[string]string `json:"metadata,omitempty"`
}

// Usage is token accounting, best effort — not every provider reports it.
type Usage struct {
	InputTokens       int `json:"input_tokens"`
	OutputTokens      int `json:"output_tokens"`
	CachedInputTokens int `json:"cached_input_tokens,omitempty"`
	ReasoningTokens   int `json:"reasoning_tokens,omitempty"`
}

// StopReason is why generation ended.
type StopReason string

const (
	StopEnd       StopReason = "stop"
	StopLength    StopReason = "length"
	StopToolUse   StopReason = "tool_use"
	StopFiltered  StopReason = "content_filter"
	StopCancelled StopReason = "cancelled"
)

// Model describes something the server is willing to serve.
type Model struct {
	ID           string    `json:"id"`
	Provider     string    `json:"provider"`
	UpstreamID   string    `json:"upstream_id"`
	Family       string    `json:"family,omitempty"`
	ContextLen   int       `json:"context_length,omitempty"`
	MaxOutput    int       `json:"max_output_tokens,omitempty"`
	Capabilities []string  `json:"capabilities,omitempty"` // "tools", "vision", "reasoning"
	Modified     time.Time `json:"modified,omitempty"`
}

func (m Model) Supports(cap string) bool {
	for _, c := range m.Capabilities {
		if c == cap {
			return true
		}
	}
	return false
}
