// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/api/ollamaapi/request_types.go
// Purpose       : the Ollama-shaped request payloads, from JSON wire form
//                 through to the core request they translate into
// =============================================================================

package ollamaapi

import (
	// ===============================
	// standard library
	"encoding/base64"
	"encoding/json"
	"strings"

	// ===============================
	// own libraries
	"github.com/idrak/subc/internal/core"
	"github.com/idrak/subc/internal/idgen"
)

// =============================================================================
//  chatRequest - the body an Ollama client POSTs to /api/chat
// =============================================================================

type chatRequest struct {
	// ================================================
	// the name as the client knows it, which is the tagged name /api/tags
	// handed out and not necessarily the upstream provider's own id
	Model string `json:"model"`

	// ================================================
	// the whole conversation is resent on every turn; this server keeps no
	// session state of its own
	Messages []chatMessage `json:"messages"`

	// ================================================
	// tool declarations the model may call back into
	Tools []ollamaTool `json:"tools,omitempty"`

	// ================================================
	// a pointer, not a bool, because Ollama streams by default and only a
	// present-and-false value means the client wants one blocking reply
	Stream *bool `json:"stream,omitempty"`

	// ================================================
	// structured-output request, kept raw because it is either the string
	// "json" or a whole JSON schema
	Format json.RawMessage `json:"format,omitempty"`

	// ================================================
	// sampling knobs, absent far more often than not
	Options *options `json:"options,omitempty"`

	// ================================================
	// how long Ollama would keep the model resident; accepted so clients that
	// always send it are not rejected, and ignored because nothing is resident
	KeepAlive any `json:"keep_alive,omitempty"`
}

// =============================================================================
//  chatMessage - one turn of the conversation as Ollama spells it
// =============================================================================

type chatMessage struct {
	// ================================================
	// "system", "assistant", "tool", or anything else, which is read as a
	// user turn
	Role string `json:"role"`

	// ================================================
	// on a tool turn this carries the tool's result rather than prose
	Content string `json:"content"`

	// ================================================
	// base64 image payloads attached to a user turn
	Images []string `json:"images,omitempty"`

	// ================================================
	// calls the model made on a previous turn, replayed back to us so the
	// provider sees the same history it produced
	ToolCalls []struct {
		Function struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls,omitempty"`

	// ================================================
	// on a tool turn this names the call being answered, which is the only
	// handle Ollama gives us to correlate result with call
	ToolName string `json:"tool_name,omitempty"`
}

// =============================================================================
//  ollamaTool - a tool declaration in the OpenAI-flavoured shape Ollama copied
// =============================================================================

type ollamaTool struct {
	// ================================================
	// always "function" in practice; kept so a round-trip is faithful
	Type string `json:"type"`

	// ================================================
	// the parameter schema stays raw: it is passed through to the provider
	// untouched rather than being re-modelled here
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

// =============================================================================
//  options - the sampling knobs Ollama nests under "options"
// =============================================================================

type options struct {
	// ================================================
	// pointers throughout, so that an unset knob is left to the provider's
	// own default instead of being forced to zero
	Temperature *float64 `json:"temperature,omitempty"`
	TopP        *float64 `json:"top_p,omitempty"`
	NumPredict  *int     `json:"num_predict,omitempty"`
	Stop        []string `json:"stop,omitempty"`
}

// =============================================================================
//  generateRequest - the body an Ollama client POSTs to /api/generate
// =============================================================================

type generateRequest struct {
	// ================================================
	// the single-prompt endpoint: one prompt in, one completion out, with no
	// message history
	Model  string `json:"model"`
	Prompt string `json:"prompt"`

	// ================================================
	// fill-in-the-middle tail, accepted for compatibility with clients that
	// always send the field
	Suffix string `json:"suffix,omitempty"`

	// ================================================
	// a system prompt supplied out of band rather than as a message
	System string `json:"system,omitempty"`

	// ================================================
	// base64 images attached to the prompt
	Images []string `json:"images,omitempty"`

	// ================================================
	// as on /api/chat, absence means the client expects a stream
	Stream *bool `json:"stream,omitempty"`

	// ================================================
	// sampling knobs, shared with /api/chat
	Options *options `json:"options,omitempty"`

	// ================================================
	// "no template, send my prompt verbatim"; there is no local template to
	// skip, so this is accepted and has no effect
	Raw bool `json:"raw,omitempty"`
}

// =============================================================================
//  apply - copies the client's sampling knobs onto a core request
// =============================================================================

func (o *options) apply(req *core.Request) {
	// ===============================
	// the whole object is optional, so a nil receiver is the common case and
	// not a caller mistake
	if o == nil {
		return
	}

	// ================================================
	// these three carry their own "unset" as nil or empty, so they can be
	// assigned straight across
	req.Temperature = o.Temperature
	req.TopP = o.TopP
	req.Stop = o.Stop

	// ================================================
	// MaxTokens is a plain int with no "unset" value of its own, so only a
	// positive limit is worth honouring; zero would mean "produce nothing"
	if o.NumPredict != nil && *o.NumPredict > 0 {
		req.MaxTokens = *o.NumPredict
	}
}

// =============================================================================
//  toCore - turns a decoded /api/chat body into the provider-neutral request
// =============================================================================

func (r *chatRequest) toCore() (*core.Request, error) {
	// ===============================
	// start from the client's model name; the registry swaps it for the
	// upstream id later, once a provider has been chosen
	out := &core.Request{Model: r.Model}
	r.Options.apply(out)

	// ===============================
	// Ollama streams by default; absence of the field means true.
	out.Stream = r.Stream == nil || *r.Stream

	// ================================================
	// each Ollama role maps onto a different core shape, so the conversation
	// is rebuilt turn by turn rather than copied
	for _, m := range r.Messages {
		switch m.Role {

		// ===============================
		// system turns are collected separately from the conversation, since
		// core carries them as their own field
		case "system":
			if m.Content != "" {
				out.System = append(out.System, core.TextPart(m.Content))
			}

		// ================================================
		// an assistant turn can carry prose, tool calls, or both, and is
		// rebuilt as a list of parts
		case "assistant":
			var parts []core.Part
			if m.Content != "" {
				parts = append(parts, core.TextPart(m.Content))
			}
			for _, tc := range m.ToolCalls {
				// ===============================
				// providers reject a call with no argument object, and an
				// omitted or null argument list means "no arguments"
				args := string(tc.Function.Arguments)
				if args == "" || args == "null" {
					args = "{}"
				}
				// ===============================
				// Ollama replays no call id, so one is minted here purely to
				// keep the parts internally consistent
				parts = append(parts, core.Part{
					Kind:       core.PartToolCall,
					ToolCallID: idgen.New("call"),
					ToolName:   tc.Function.Name,
					ToolArgs:   args,
				})
			}
			// ===============================
			// an assistant turn with neither prose nor calls carries nothing a
			// provider can use, so it is dropped
			if len(parts) > 0 {
				out.Messages = append(out.Messages, core.Message{Role: core.RoleAssistant, Content: parts})
			}

		// ================================================
		// a tool result, correlated by name because that is the only handle
		// Ollama supplies in place of a call id
		case "tool":
			out.Messages = append(out.Messages, core.Message{
				Role: core.RoleTool,
				Content: []core.Part{{
					Kind:       core.PartToolResult,
					ToolCallID: m.ToolName,
					ToolResult: m.Content,
				}},
			})

		// ================================================
		// anything unrecognised is treated as the user speaking, which is
		// what a client sending a novel role almost always means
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

	// ================================================
	// tool declarations pass through with their schema untouched, so the
	// provider sees exactly what the client wrote
	for _, t := range r.Tools {
		out.Tools = append(out.Tools, core.Tool{
			Name:        t.Function.Name,
			Description: t.Function.Description,
			Schema:      t.Function.Parameters,
		})
	}

	// ================================================
	// Ollama's structured-output field has no canonical equivalent; ask for it
	// in words rather than silently ignoring it.
	if len(r.Format) > 0 && string(r.Format) != "null" && string(r.Format) != `""` {
		out.System = append(out.System, core.TextPart(
			"Respond with a single valid JSON value and no surrounding prose or code fences."))
	}

	// ===============================
	// an empty conversation is the client's mistake, and catching it here
	// spends no upstream quota finding out
	if len(out.Messages) == 0 {
		return nil, core.Errorf(400, "invalid_request", "messages must not be empty")
	}
	return out, nil
}

// =============================================================================
//  userParts - builds a user turn out of its text and its attached images
// =============================================================================

func userParts(content string, images []string) ([]core.Part, error) {
	// ===============================
	// an image-only turn is legitimate, so empty text simply contributes no
	// part rather than failing
	var parts []core.Part
	if content != "" {
		parts = append(parts, core.TextPart(content))
	}

	// ================================================
	// each attachment has to arrive at the provider as decoded bytes plus a
	// media type, neither of which Ollama states outright
	for _, img := range images {
		// ===============================
		// Ollama sends raw base64, sometimes as a data URL.
		payload := img
		mediaType := "image/png"
		if strings.HasPrefix(img, "data:") {
			// ===============================
			// a data URL with no comma is malformed beyond repair, so skip it
			// rather than feeding the decoder the whole header
			meta, rest, ok := strings.Cut(strings.TrimPrefix(img, "data:"), ",")
			if !ok {
				continue
			}
			// ===============================
			// the part before the first ";" is the media type; the rest is
			// encoding chatter we already assume
			mt, _, _ := strings.Cut(meta, ";")
			if mt != "" {
				mediaType = mt
			}
			payload = rest
		}

		// ===============================
		// a payload that will not decode would fail far upstream with a much
		// worse message, so it is refused here as a client error
		data, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return nil, core.Errorf(400, "invalid_request", "image is not valid base64")
		}
		parts = append(parts, core.Part{Kind: core.PartImage, MediaType: mediaType, Data: data})
	}
	return parts, nil
}
