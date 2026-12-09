package memory

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

const (
	dbFileName    = "memory.db"
	DEFAULT_LIMIT = 20
	MAX_LIMIT     = 100
)

const schemaMemories = `
  CREATE TABLE IF NOT EXISTS memories (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    title TEXT NOT NULL DEFAULT '',
    content TEXT NOT NULL,
    tags TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    	updated_at TEXT NOT NULL
  )
`

const schemaFTS = `
  CREATE VIRTUAL TABLE IF NOT EXISTS memories_fts USING fts5(
    title,
    content,
    tags,
    content='memories',
    content_rowid='id',
    tokenize='unicode61 remove_diacritics 2'
  )
`

const triggerInsert = `
  CREATE TRIGGER IF NOT EXISTS memories_ai AFTER INSERT ON memories BEGIN
    INSERT INTO memories_fts (rowid, title, content, tags)
    VALUES (new.id, new.title, new.content, new.tags);
  END
`

const triggerDelete = `
  CREATE TRIGGER IF NOT EXISTS memories_ad AFTER DELETE ON memories BEGIN
    INSERT INTO memories_fts (memories_fts, rowid, title, content, tags)
    VALUES ('delete', old.id, old.title, old.content, old.tags);
  END
`

const triggerUpdate = `
  CREATE TRIGGER IF NOT EXISTS memories_au AFTER UPDATE ON memories BEGIN
    INSERT INTO memories_fts (memories_fts, rowid, title, content, tags)
    VALUES ('delete', old.id, old.title, old.content, old.tags);
    INSERT INTO memories_fts (rowid, title, content, tags)
    VALUES (new.id, new.title, new.content, new.tags);
  END
`

type entry struct {
	ID        int64
	Title     string
	Content   string
	Tags      string
	CreatedAt string
	UpdatedAt string
}

type store struct {
	db   *sql.DB
	path string
	fts  bool
}

func newStore(stateDir string) (*store, error) {
	dir, err := resolveStateDir(stateDir)
	if err != nil {
		return nil, err
	}
	dbPath := filepath.Join(dir, dbFileName)
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("abrir banco em %s: %w", dbPath, err)
	}
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(context.Background(), "PRAGMA busy_timeout=5000"); err != nil {
		db.Close()
		return nil, fmt.Errorf("configurar busy_timeout: %w", err)
	}

	s := &store{db: db, path: dbPath}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func resolveStateDir(stateDir string) (string, error) {
	if strings.TrimSpace(stateDir) != "" {
		if err := os.MkdirAll(stateDir, 0o755); err != nil {
			return "", fmt.Errorf("criar diretório de estado %s: %w", stateDir, err)
		}
		return stateDir, nil
	}
	home := os.Getenv("USERPROFILE")
	if home == "" {
		home = os.Getenv("HOME")
	}
	if home == "" {
		return "", errors.New("não foi possível determinar o diretório do usuário; defina MEMORY_STATE_DIR")
	}
	dir := filepath.Join(home, ".local", "state", "memory")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("criar diretório de estado %s: %w", dir, err)
	}
	return dir, nil
}

func (s *store) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, schemaMemories); err != nil {
		return fmt.Errorf("migrar banco: %w", err)
	}
	if err := s.migrateFTS(ctx); err != nil {
		s.fts = false
		return nil
	}
	s.fts = true
	return nil
}

func (s *store) migrateFTS(ctx context.Context) error {
	statements := []string{
		schemaFTS,
		triggerInsert,
		triggerDelete,
		triggerUpdate,
	}
	for _, q := range statements {
		if _, err := s.db.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

func (s *store) save(ctx context.Context, title, content string, tags []string) (int64, error) {
	now := nowString()
	res, err := s.db.ExecContext(ctx, `
  INSERT INTO memories (
    title,
    content,
    tags,
    created_at,
    updated_at
  ) VALUES (?, ?, ?, ?, ?)
`, strings.TrimSpace(title), content, strings.Join(normalizeTags(tags), ","), now, now)
	if err != nil {
		return 0, fmt.Errorf("salvar memória: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("obter id da memória: %w", err)
	}
	return id, nil
}

func (s *store) forget(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM memories WHERE id = ?", id)
	if err != nil {
		return false, fmt.Errorf("remover memória: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("contar remoções: %w", err)
	}
	return n > 0, nil
}

func (s *store) search(ctx context.Context, query string, tags []string, limit int) ([]entry, error) {
	if strings.TrimSpace(query) == "" {
		return s.list(ctx, tags, limit)
	}
	if s.fts {
		return s.searchFTS(ctx, query, tags, limit)
	}
	return s.searchLike(ctx, query, tags, limit)
}

func (s *store) searchFTS(ctx context.Context, query string, tags []string, limit int) ([]entry, error) {
	match := ftsQuery(query)
	if match == "" {
		return s.list(ctx, tags, limit)
	}
	b := strings.Builder{}
	b.WriteString(`
  SELECT
    m.id,
    m.title,
    m.content,
    m.tags,
    m.created_at,
    m.updated_at
  FROM memories_fts f
  JOIN memories m ON m.id = f.rowid
  WHERE memories_fts MATCH ?
`)
	args := []any{match}
	filter, filterArgs := tagFilter(tags)
	b.WriteString(filter)
	args = append(args, filterArgs...)
	b.WriteString(" ORDER BY bm25(memories_fts), m.id DESC LIMIT ?")
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("buscar memórias: %w", err)
	}
	defer rows.Close()
	return scanEntries(rows)
}

func (s *store) searchLike(ctx context.Context, query string, tags []string, limit int) ([]entry, error) {
	pattern := likePattern(query)
	b := strings.Builder{}
	b.WriteString(`
  SELECT
    m.id,
    m.title,
    m.content,
    m.tags,
    m.created_at,
    m.updated_at
  FROM memories m
  WHERE (
    m.title LIKE ? ESCAPE '\'
    OR m.content LIKE ? ESCAPE '\'
    OR m.tags LIKE ? ESCAPE '\'
  )
`)
	args := []any{pattern, pattern, pattern}
	filter, filterArgs := tagFilter(tags)
	b.WriteString(filter)
	args = append(args, filterArgs...)
	b.WriteString(" ORDER BY m.id DESC LIMIT ?")
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("buscar memórias: %w", err)
	}
	defer rows.Close()
	return scanEntries(rows)
}

func (s *store) list(ctx context.Context, tags []string, limit int) ([]entry, error) {
	b := strings.Builder{}
	b.WriteString(`
  SELECT
    m.id,
    m.title,
    m.content,
    m.tags,
    m.created_at,
    m.updated_at
  FROM memories m
  WHERE 1 = 1
`)
	args := []any{}
	filter, filterArgs := tagFilter(tags)
	b.WriteString(filter)
	args = append(args, filterArgs...)
	b.WriteString(" ORDER BY m.id DESC LIMIT ?")
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("listar memórias: %w", err)
	}
	defer rows.Close()
	return scanEntries(rows)
}

func scanEntries(rows *sql.Rows) ([]entry, error) {
	items := []entry{}
	for rows.Next() {
		e := entry{}
		if err := rows.Scan(&e.ID, &e.Title, &e.Content, &e.Tags, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func tagFilter(tags []string) (string, []any) {
	conds := make([]string, 0, len(tags))
	args := make([]any, 0, len(tags))
	for _, tag := range tags {
		v := normalizeTag(tag)
		if v == "" {
			continue
		}
		conds = append(conds, "(',' || m.tags || ',') LIKE ?")
		args = append(args, fmt.Sprintf(",%s,", v))
	}
	if len(conds) == 0 {
		return "", args
	}
	return fmt.Sprintf(" AND %s", strings.Join(conds, " AND ")), args
}

func ftsQuery(query string) string {
	fields := strings.Fields(query)
	terms := make([]string, 0, len(fields))
	for _, field := range fields {
		clean := strings.ReplaceAll(field, `"`, `""`)
		if !hasWord(clean) {
			continue
		}
		terms = append(terms, fmt.Sprintf(`"%s"`, clean))
	}
	return strings.Join(terms, " ")
}

func hasWord(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
		if unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func likePattern(query string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return fmt.Sprintf("%%%s%%", r.Replace(strings.TrimSpace(query)))
}

func normalizeTag(tag string) string {
	v := strings.ToLower(strings.TrimSpace(tag))
	v = strings.ReplaceAll(v, ",", " ")
	return strings.Join(strings.Fields(v), "-")
}

func normalizeTags(tags []string) []string {
	out := []string{}
	seen := map[string]struct{}{}
	for _, tag := range tags {
		v := normalizeTag(tag)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	slices.Sort(out)
	return out
}

func nowString() string {
	return time.Now().UTC().Format(time.RFC3339)
}
