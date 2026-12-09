package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"ntdsk.com/mcp/memory/internal/memory"
)

func main() {
	setupLog("memory")

	stateDir := strings.TrimSpace(os.Getenv("MEMORY_STATE_DIR"))

	s, err := memory.New(stateDir)
	if err != nil {
		log.Fatalf("inicializar memory-mcp: %v", err)
	}
	defer s.Close()

	server := mcp.NewServer(&mcp.Implementation{Name: "memory-mcp", Version: "0.1.0"}, nil)
	s.Register(server)
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Printf("memory-mcp encerrou: %v", err)
	}
}

func setupLog(server string) {
	dir := filepath.Join(userStateDir(), "logs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("aviso: falha ao criar %s; log segue para stderr: %v", dir, err)
		return
	}
	path := filepath.Join(dir, fmt.Sprintf("%s-%s.log", server, time.Now().Format("2006-01-02_15-04-05")))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		log.Printf("aviso: falha ao abrir %s; log segue para stderr: %v", path, err)
		return
	}
	log.SetOutput(f)
}

func userStateDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".local", "state", "mcp")
	}
	return filepath.Join(os.Getenv("USERPROFILE"), ".local", "state", "mcp")
}
