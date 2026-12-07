package mcpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"ntdsk.com/mcp/ssh/internal/ssh"
)

func (s *Server) os(ctx context.Context, cfg ssh.Config, in osInput) (*mcp.CallToolResult, any, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	switch action {
	case "upload":
		return s.transfer(ctx, cfg, action, in.Data)
	case "download":
		return s.transfer(ctx, cfg, action, in.Data)
	case "":
		return nil, nil, errors.New("'action' é obrigatório")
	default:
		return nil, nil, errors.New("'action' inválido: upload, download")
	}
}

type osInput struct {
	Action string `json:"action" jsonschema:"upload or download (required)."`
	Data   osData `json:"data,omitempty" jsonschema:"Options for the chosen action."`
}

type osData struct {
	Local  string `json:"local,omitempty" jsonschema:"File inside the shared mnt dir."`
	Remote string `json:"remote,omitempty" jsonschema:"Remote file path."`
}
