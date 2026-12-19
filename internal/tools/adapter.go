package tools

import "context"

// Adapter discovers tool specs. It must not execute them.
type Adapter interface {
	Protocol() string
	Discover(ctx context.Context) ([]Spec, error)
}

// MCPAdapter maps an MCP server label to local specs.
type MCPAdapter interface {
	Adapter
	ServerLabel() string
}
