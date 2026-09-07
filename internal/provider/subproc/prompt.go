// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/provider/subproc/prompt.go
// Purpose       : Renders a conversation as the single prompt a CLI takes
// =============================================================================

package subproc

import (
	// ===============================
	// standard library
	"strings"

	// ===============================
	// own packages
	"github.com/idrak/subc/internal/core"
)

// =============================================================================
//  flatten - the conversation written out as one block of text
// =============================================================================

// flatten renders the conversation as a single prompt, since a headless CLI
// invocation has no notion of message history.
func flatten(req *core.Request) string {
	var b strings.Builder

	// ===============================
	// the system prompt leads, unlabelled, because that is how a CLI expects
	// standing instructions to arrive
	if s := textOf(req.System); s != "" {
		b.WriteString(s)
		b.WriteString("\n\n")
	}

	// ===============================
	// the speaker labels are the only thing carrying turn structure once the
	// message list has been flattened away
	for _, m := range req.Messages {
		// ===============================
		// a message with no text is an image or a tool payload this path
		// cannot express, so it is dropped rather than shown as a blank turn
		text := m.Text()
		if text == "" {
			continue
		}
		switch m.Role {
		case core.RoleAssistant:
			b.WriteString("Assistant: ")
		case core.RoleUser:
			b.WriteString("User: ")
		case core.RoleSystem:
			b.WriteString("System: ")
		case core.RoleTool:
			b.WriteString("Tool result: ")
		}
		b.WriteString(text)
		b.WriteString("\n\n")
	}

	// ===============================
	// the trailing blank line from the last turn would read to a CLI as the
	// start of an empty message
	return strings.TrimSpace(b.String())
}

// =============================================================================
//  textOf - the readable text out of a multi-part message body
// =============================================================================

func textOf(parts []core.Part) string {
	// ===============================
	// only text survives this path; images and other parts have no
	// representation in a prompt typed at a CLI
	var out []string
	for _, p := range parts {
		if p.Kind == core.PartText && p.Text != "" {
			out = append(out, p.Text)
		}
	}

	// ===============================
	// a blank line between parts keeps them from running into one sentence
	return strings.Join(out, "\n\n")
}
