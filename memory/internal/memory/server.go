package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Server struct {
	store *store
}

func New(stateDir string) (*Server, error) {
	st, err := newStore(stateDir)
	if err != nil {
		return nil, err
	}
	return &Server{store: st}, nil
}

func (s *Server) Close() error {
	return s.store.Close()
}

func (s *Server) Register(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "memory_save",
		Description: "Save a durable memory (fact, preference, decision or context) so it survives across sessions. Returns the memory id.",
	}, s.saveTool)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "memory_search",
		Description: "Search saved memories by text (full-text, ranked). An empty 'query' returns the most recent ones. Optional 'tags' filter matches only memories that have all given tags.",
	}, s.searchTool)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "memory_list",
		Description: "List the most recent memories, optionally filtered by tags.",
	}, s.listTool)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "memory_forget",
		Description: "Delete a saved memory by id.",
	}, s.forgetTool)
}

type saveInput struct {
	Content string   `json:"content" jsonschema:"Memory text to store (required)."`
	Title   string   `json:"title,omitempty" jsonschema:"Short title (optional)."`
	Tags    []string `json:"tags,omitempty" jsonschema:"Tags to organize and filter memories (optional)."`
}

func (s *Server) saveTool(ctx context.Context, _ *mcp.CallToolRequest, in saveInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(in.Content) == "" {
		return nil, nil, errors.New("'content' é obrigatório")
	}
	id, err := s.store.save(ctx, in.Title, in.Content, in.Tags)
	if err != nil {
		return nil, nil, err
	}
	return textResult(fmt.Sprintf("Memória #%d salva.", id))
}

type searchInput struct {
	Query string   `json:"query,omitempty" jsonschema:"Text to search (optional; empty lists the most recent)."`
	Tags  []string `json:"tags,omitempty" jsonschema:"Only memories that have all these tags (optional)."`
	Limit int      `json:"limit,omitempty" jsonschema:"Max results (default 20, max 100)."`
}

func (s *Server) searchTool(ctx context.Context, _ *mcp.CallToolRequest, in searchInput) (*mcp.CallToolResult, any, error) {
	items, err := s.store.search(ctx, in.Query, in.Tags, clampLimit(in.Limit))
	if err != nil {
		return nil, nil, err
	}
	return textResult(renderEntries(items))
}

type listInput struct {
	Tags  []string `json:"tags,omitempty" jsonschema:"Only memories that have all these tags (optional)."`
	Limit int      `json:"limit,omitempty" jsonschema:"Max results (default 20, max 100)."`
}

func (s *Server) listTool(ctx context.Context, _ *mcp.CallToolRequest, in listInput) (*mcp.CallToolResult, any, error) {
	items, err := s.store.list(ctx, in.Tags, clampLimit(in.Limit))
	if err != nil {
		return nil, nil, err
	}
	return textResult(renderEntries(items))
}

type forgetInput struct {
	ID int64 `json:"id" jsonschema:"Memory id to delete (required)."`
}

func (s *Server) forgetTool(ctx context.Context, _ *mcp.CallToolRequest, in forgetInput) (*mcp.CallToolResult, any, error) {
	if in.ID <= 0 {
		return nil, nil, errors.New("'id' é obrigatório")
	}
	ok, err := s.store.forget(ctx, in.ID)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, fmt.Errorf("memória #%d não encontrada", in.ID)
	}
	return textResult(fmt.Sprintf("Memória #%d removida.", in.ID))
}

func renderEntries(items []entry) string {
	if len(items) == 0 {
		return "Nenhuma memória encontrada."
	}
	b := strings.Builder{}
	for i, e := range items {
		if i > 0 {
			b.WriteString("\n---\n\n")
		}
		fmt.Fprintf(&b, "**#%d**", e.ID)
		if strings.TrimSpace(e.Title) != "" {
			fmt.Fprintf(&b, " — %s", e.Title)
		}
		if strings.TrimSpace(e.Tags) != "" {
			fmt.Fprintf(&b, " · `%s`", e.Tags)
		}
		fmt.Fprintf(&b, " · %s\n\n", e.CreatedAt)
		b.WriteString(strings.TrimSpace(e.Content))
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func clampLimit(value int) int {
	if value <= 0 {
		return DEFAULT_LIMIT
	}
	if value > MAX_LIMIT {
		return MAX_LIMIT
	}
	return value
}

func textResult(text string) (*mcp.CallToolResult, any, error) {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}, nil, nil
}
