// =============================================================================
// Created by    : DR_OK
// Copyright (c) : Turing Logic LTD
// Created using : LYRA
// =============================================================================
// File          : internal/core/role.go
// Purpose       : Names who authored a turn of the conversation
// =============================================================================

package core

// =============================================================================
//  Role - the author of a message, in terms every surface agrees on
// =============================================================================

// Role of a message author.
type Role string

// =============================================================================
//  Role values - the four authors the pipeline is able to represent
// =============================================================================

// ===============================
// these strings are the wire form: surfaces parse them and adapters translate
// them, so the spelling is part of the contract and must not drift
const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)
