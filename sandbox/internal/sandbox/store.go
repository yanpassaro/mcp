package sandbox

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	MAX_FILE_BYTES    = 5 * 1024 * 1024
	MAX_WRITE_BYTES   = 5 * 1024 * 1024
	MAX_IMAGE_BYTES   = 32 * 1024 * 1024
	MAX_IMAGE_PIXELS  = 64 * 1024 * 1024
	MAX_ARCHIVE_BYTES = 32 * 1024 * 1024
)

type Entry struct {
	Name  string
	Lines int
	Size  int64
}

type Store struct {
	Root          string
	MaxTotalBytes int64
	MaxFiles      int
}

func NewStore(root string) *Store {
	return &Store{Root: root}
}

func (s *Store) List() ([]Entry, error) {
	return s.ListDir("")
}

func (s *Store) ListDir(rel string) ([]Entry, error) {
	full := s.Root
	rel = strings.TrimSpace(rel)
	if rel != "" {
		resolved, err := s.resolve(rel)
		if err != nil {
			return nil, err
		}
		full = resolved
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		name := e.Name()
		info, err := e.Info()
		if err != nil {
			continue
		}
		n, _ := countLines(filepath.Join(full, name))
		out = append(out, Entry{Name: name, Lines: n, Size: info.Size()})
	}
	slices.SortFunc(out, func(a, b Entry) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func (s *Store) Read(name string) (string, error) {
	full, err := s.resolve(name)
	if err != nil {
		return "", err
	}
	fi, err := os.Stat(full)
	if err != nil {
		return "", err
	}
	if fi.IsDir() {
		return "", fmt.Errorf("%s é uma pasta, não um arquivo", name)
	}
	if fi.Size() > MAX_FILE_BYTES {
		return "", fmt.Errorf("arquivo %s excede %d bytes", name, MAX_FILE_BYTES)
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (s *Store) ReadLines(name string) ([]string, error) {
	full, err := s.resolve(name)
	if err != nil {
		return nil, err
	}
	return readLines(full)
}

func (s *Store) Write(name, content string) (int, error) {
	full, err := s.resolve(name)
	if err != nil {
		return 0, err
	}
	if len(content) > MAX_WRITE_BYTES {
		return 0, fmt.Errorf("conteúdo excede %d bytes", MAX_WRITE_BYTES)
	}
	if err := s.enforceLimits(full, len(content)); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return 0, err
	}
	return len(content), nil
}

func (s *Store) WriteBytes(name string, data []byte) (int, error) {
	full, err := s.resolve(name)
	if err != nil {
		return 0, err
	}
	if len(data) > MAX_FILE_BYTES {
		return 0, fmt.Errorf("conteúdo excede %d bytes", MAX_FILE_BYTES)
	}
	if err := s.enforceLimits(full, len(data)); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return 0, err
	}
	return len(data), nil
}

func (s *Store) ReadLimited(name string, limit int64) ([]byte, error) {
	full, err := s.resolve(name)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(full)
	if err != nil {
		return nil, err
	}
	if fi.IsDir() {
		return nil, fmt.Errorf("%s é uma pasta, não um arquivo", name)
	}
	if limit > 0 {
		if fi.Size() > limit {
			return nil, fmt.Errorf("arquivo %s excede %d bytes", name, limit)
		}
	}
	return os.ReadFile(full)
}

func (s *Store) WriteLimited(name string, data []byte, limit int64) (int, error) {
	full, err := s.resolve(name)
	if err != nil {
		return 0, err
	}
	if limit > 0 {
		if int64(len(data)) > limit {
			return 0, fmt.Errorf("conteúdo excede %d bytes", limit)
		}
	}
	if err := s.enforceLimits(full, len(data)); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return 0, err
	}
	return len(data), nil
}

func (s *Store) Append(name, content string) (int, error) {
	full, err := s.resolve(name)
	if err != nil {
		return 0, err
	}
	buf := []byte{}
	fi, serr := os.Stat(full)
	if serr == nil {
		if !fi.IsDir() {
			if fi.Size() > MAX_FILE_BYTES {
				return 0, fmt.Errorf("arquivo %s excede %d bytes", name, MAX_FILE_BYTES)
			}
			b, rerr := os.ReadFile(full)
			if rerr != nil {
				return 0, rerr
			}
			buf = b
		}
	}
	if len(buf)+len(content) > MAX_WRITE_BYTES {
		return 0, fmt.Errorf("conteúdo excede %d bytes", MAX_WRITE_BYTES)
	}
	if err := s.enforceLimits(full, len(content)); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return 0, err
	}
	buf = append(buf, content...)
	if err := os.WriteFile(full, buf, 0o644); err != nil {
		return 0, err
	}
	return len(buf), nil
}

type FileStat struct {
	Name   string
	Exists bool
	IsDir  bool
	Size   int64
	Lines  int
}

func (s *Store) Stat(name string) (FileStat, error) {
	full, err := s.resolve(name)
	if err != nil {
		return FileStat{}, err
	}
	fi, err := os.Stat(full)
	if err != nil {
		if os.IsNotExist(err) {
			return FileStat{Name: name}, nil
		}
		return FileStat{}, err
	}
	st := FileStat{Name: name, Exists: true, IsDir: fi.IsDir(), Size: fi.Size()}
	if !fi.IsDir() {
		if n, cerr := countLines(full); cerr == nil {
			st.Lines = n
		}
	}
	return st, nil
}

func (s *Store) Delete(name string) error {
	full, err := s.resolve(name)
	if err != nil {
		return err
	}
	fi, err := os.Stat(full)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return fmt.Errorf("%s é uma pasta; só removo arquivos", name)
	}
	return os.Remove(full)
}

func (s *Store) resolve(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("nome de arquivo vazio")
	}
	if filepath.IsAbs(name) {
		return "", fmt.Errorf("caminho absoluto fora do sandbox: %s", name)
	}
	full := filepath.Join(s.Root, name)
	rel, err := filepath.Rel(s.Root, full)
	if err != nil {
		return "", err
	}
	if rel == ".." {
		return "", fmt.Errorf("arquivo fora da pasta do sandbox: %s", name)
	}
	if strings.HasPrefix(rel, fmt.Sprintf("..%c", os.PathSeparator)) {
		return "", fmt.Errorf("arquivo fora da pasta do sandbox: %s", name)
	}
	return full, nil
}

func (s *Store) enforceLimits(full string, extraBytes int) error {
	if s.MaxTotalBytes <= 0 {
		if s.MaxFiles <= 0 {
			return nil
		}
	}
	total := int64(0)
	count := 0
	targetSize := int64(0)
	targetExists := false
	cleaned := filepath.Clean(full)
	err := filepath.WalkDir(s.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return nil
		}
		total += info.Size()
		count++
		if filepath.Clean(path) == cleaned {
			targetSize = info.Size()
			targetExists = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	totalAfter := total - targetSize + int64(extraBytes)
	countAfter := count
	if !targetExists {
		countAfter++
	}
	if s.MaxTotalBytes > 0 {
		if totalAfter > s.MaxTotalBytes {
			return fmt.Errorf("limite de espaço do sandbox excedido (%d MiB)", s.MaxTotalBytes/(1024*1024))
		}
	}
	if s.MaxFiles > 0 {
		if countAfter > s.MaxFiles {
			return fmt.Errorf("limite de arquivos do sandbox excedido (%d)", s.MaxFiles)
		}
	}
	return nil
}

func countLines(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	n := 0
	for sc.Scan() {
		n++
	}
	return n, sc.Err()
}

func readLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var out []string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out, sc.Err()
}
