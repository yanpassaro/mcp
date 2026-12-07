package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"ntdsk.com/mcp/ssh/internal/ssh"
)

const MAX_TRANSFER_BYTES = 32 * 1024 * 1024

type Server struct {
	conns []ssh.Config
	mnt   string
}

func New(conns []ssh.Config, mnt string) *Server {
	return &Server{conns: conns, mnt: mnt}
}

func (s *Server) Register(server *mcp.Server) {
	for _, cfg := range s.conns {
		label := ssh.Label(cfg.Alias)

		mcp.AddTool(server, &mcp.Tool{
			Name:        fmt.Sprintf("%s_ssh_read", label),
			Description: fmt.Sprintf("Remote reads on %s: probe (host overview), read, list or stat.", label),
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in input) (*mcp.CallToolResult, any, error) {
			return s.read(ctx, cfg, in)
		})

		mcp.AddTool(server, &mcp.Tool{
			Name:        fmt.Sprintf("%s_ssh_act", label),
			Description: fmt.Sprintf("Run a shell command, write or remove remote files on %s.", label),
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in actInput) (*mcp.CallToolResult, any, error) {
			return s.act(ctx, cfg, in)
		})

		mcp.AddTool(server, &mcp.Tool{
			Name:        fmt.Sprintf("%s_ssh_os", label),
			Description: fmt.Sprintf("Upload (mnt -> %s) or download (%s -> mnt).", label, label),
		}, func(ctx context.Context, _ *mcp.CallToolRequest, in osInput) (*mcp.CallToolResult, any, error) {
			return s.os(ctx, cfg, in)
		})
	}
}

func (s *Server) ctxWithTimeout(ctx context.Context, cfg ssh.Config, seconds int) (context.Context, context.CancelFunc) {
	if seconds > 0 {
		return context.WithTimeout(ctx, time.Duration(seconds)*time.Second)
	}
	return context.WithTimeout(ctx, cfg.Timeout())
}

func (s *Server) run(ctx context.Context, cfg ssh.Config, in runInput) (*mcp.CallToolResult, any, error) {
	command := strings.TrimSpace(in.Command)
	if command == "" {
		return nil, nil, errors.New("command é obrigatório")
	}
	ctx, cancel := s.ctxWithTimeout(ctx, cfg, in.Timeout)
	defer cancel()
	result, err := ssh.Run(ctx, cfg, command, strings.TrimSpace(in.Workdir))
	if err != nil {
		return nil, nil, err
	}
	return textResult(formatRun(cfg, command, result))
}

func (s *Server) fs(ctx context.Context, cfg ssh.Config, in fsInput) (*mcp.CallToolResult, any, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		return nil, nil, errors.New("action é obrigatório: read, write, list, stat ou remove")
	}
	path := strings.TrimSpace(in.Path)
	if path == "" {
		return nil, nil, errors.New("path é obrigatório")
	}
	ctx, cancel := s.ctxWithTimeout(ctx, cfg, in.TimeoutSeconds)
	defer cancel()

	switch action {
	case "read":
		data, truncated, err := ssh.Read(ctx, cfg, path, in.MaxBytes)
		if err != nil {
			return nil, nil, err
		}
		return textResult(formatRead(cfg, path, string(data), truncated))
	case "write":
		written, err := ssh.Write(ctx, cfg, path, strings.NewReader(in.Content), in.Append)
		if err != nil {
			return nil, nil, err
		}
		return textResult(formatWrite(cfg, path, written))
	case "list":
		result, err := ssh.List(ctx, cfg, path)
		if err != nil {
			return nil, nil, err
		}
		if result.ExitCode != 0 {
			return nil, nil, fmt.Errorf("list %s: %s", path, result.Message())
		}
		return textResult(formatListing(cfg, path, result.Stdout))
	case "stat":
		result, err := ssh.Stat(ctx, cfg, path)
		if err != nil {
			return nil, nil, err
		}
		if result.ExitCode != 0 {
			return nil, nil, fmt.Errorf("stat %s: %s", path, result.Message())
		}
		return textResult(formatStat(cfg, path, result.Stdout))
	case "remove":
		result, err := ssh.Remove(ctx, cfg, path, in.Recursive)
		if err != nil {
			return nil, nil, err
		}
		if result.ExitCode != 0 {
			return nil, nil, fmt.Errorf("remove %s: %s", path, result.Message())
		}
		return textResult(formatRemoved(cfg, path))
	default:
		return nil, nil, errors.New("'action' inválido: use read, write, list, stat ou remove")
	}
}

func (s *Server) transfer(ctx context.Context, cfg ssh.Config, direction string, d osData) (*mcp.CallToolResult, any, error) {
	remote := strings.TrimSpace(d.Remote)
	if remote == "" {
		return nil, nil, errors.New("remote é obrigatório")
	}
	local, err := s.localPath(d.Local)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := s.ctxWithTimeout(ctx, cfg, 0)
	defer cancel()
	switch direction {
	case "upload":
		return s.upload(ctx, cfg, local, remote)
	case "download":
		return s.download(ctx, cfg, local, remote)
	default:
		return nil, nil, errors.New("'direction' inválido: use upload ou download")
	}
}

func (s *Server) upload(ctx context.Context, cfg ssh.Config, local, remote string) (*mcp.CallToolResult, any, error) {
	file, err := os.Open(local)
	if err != nil {
		return nil, nil, fmt.Errorf("abrir %s: %w", local, err)
	}
	written, writeErr := ssh.Write(ctx, cfg, remote, file, false)
	closeErr := file.Close()
	if writeErr != nil {
		return nil, nil, writeErr
	}
	if closeErr != nil {
		return nil, nil, fmt.Errorf("fechar %s: %w", local, closeErr)
	}
	return textResult(formatTransfer("upload", local, remote, written, false))
}

func (s *Server) download(ctx context.Context, cfg ssh.Config, local, remote string) (*mcp.CallToolResult, any, error) {
	data, truncated, err := ssh.Read(ctx, cfg, remote, MAX_TRANSFER_BYTES)
	if err != nil {
		return nil, nil, err
	}
	dir := filepath.Dir(local)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("criar %s: %w", dir, err)
	}
	if err := os.WriteFile(local, data, 0o644); err != nil {
		return nil, nil, fmt.Errorf("gravar %s: %w", local, err)
	}
	return textResult(formatTransfer("download", local, remote, int64(len(data)), truncated))
}

func (s *Server) probe(ctx context.Context, cfg ssh.Config, timeout int) (*mcp.CallToolResult, any, error) {
	ctx, cancel := s.ctxWithTimeout(ctx, cfg, timeout)
	defer cancel()
	result, err := ssh.Probe(ctx, cfg)
	if err != nil {
		return nil, nil, err
	}
	if result.ExitCode != 0 {
		return textResult(formatProbe(cfg, fmt.Sprintf("%s\n\n%s", strings.TrimSpace(result.Stdout), strings.TrimSpace(result.Stderr))))
	}
	return textResult(formatProbe(cfg, result.Stdout))
}

func (s *Server) localPath(name string) (string, error) {
	clean := filepath.Clean(strings.TrimSpace(name))
	if clean == "" {
		return "", errors.New("local é obrigatório")
	}
	if clean == "." {
		return "", errors.New("local é obrigatório")
	}
	if filepath.IsAbs(clean) {
		return "", errors.New("local deve ser relativo ao mnt compartilhado")
	}
	if strings.HasPrefix(clean, "..") {
		return "", errors.New("local não pode sair do mnt compartilhado")
	}
	return filepath.Join(s.mnt, clean), nil
}

type runInput struct {
	Command string `json:"command" jsonschema:"Shell command to run on the remote host (required)."`
	Workdir string `json:"workdir,omitempty" jsonschema:"Directory to run the command in (optional)."`
	Timeout int    `json:"timeout,omitempty" jsonschema:"Timeout in seconds."`
}

type fsInput struct {
	Action         string `json:"action" jsonschema:"read, write, list, stat or remove (required)."`
	Path           string `json:"path" jsonschema:"Remote path (required)."`
	Content        string `json:"content,omitempty" jsonschema:"For write: text to write."`
	Append         bool   `json:"append,omitempty" jsonschema:"For write: append instead of overwriting."`
	MaxBytes       int    `json:"maxBytes,omitempty" jsonschema:"For read: maximum bytes (default 262144, max 33554432)."`
	Recursive      bool   `json:"recursive,omitempty" jsonschema:"For remove: recurse into directories."`
	TimeoutSeconds int    `json:"timeoutSeconds,omitempty" jsonschema:"Optional timeout override, in seconds."`
}

func textResult(text string) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}, nil, nil
}
