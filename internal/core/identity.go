package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

var deviceCodeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func hasControlRune(s string) bool {
	for _, r := range s {
		if r < 32 {
			return true
		}
	}
	return false
}

func ValidateIdentity(name, code string) (string, string, error) {
	trimmed := strings.TrimSpace(name)
	n := utf8.RuneCountInString(trimmed)
	if n < 1 || n > 40 || hasControlRune(name) {
		return "", "", errors.New("设备名称需为 1–40 个字符。")
	}
	if !deviceCodeRe.MatchString(code) {
		return "", "", errors.New("设备编码需为 1–64 位字母、数字、短横线或下划线，以字母或数字开头。")
	}
	return trimmed, code, nil
}

func ValidateLockName(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	n := utf8.RuneCountInString(trimmed)
	if n < 1 || n > 40 || hasControlRune(value) {
		return "", errors.New("锁屏名称需为 1–40 个字符。")
	}
	return trimmed, nil
}

type IdentityRecord struct {
	Name     string `json:"name"`
	Code     string `json:"code"`
	LockName string `json:"lock_name,omitempty"`
}

type IdentityStore struct {
	mu       sync.RWMutex
	path     string
	fallback IdentityRecord
}

func NewIdentityStore(path string, fallback IdentityRecord) (*IdentityStore, error) {
	s := &IdentityStore{path: path, fallback: fallback}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		_ = WriteAtomicJSON(path, fallback)
	}
	return s, nil
}

func (s *IdentityStore) Load() IdentityRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return s.fallback
	}
	var rec IdentityRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return s.fallback
	}
	if strings.TrimSpace(rec.Name) == "" {
		rec.Name = s.fallback.Name
	}
	if strings.TrimSpace(rec.Code) == "" {
		rec.Code = s.fallback.Code
	}
	if strings.TrimSpace(rec.LockName) == "" {
		rec.LockName = s.fallback.LockName
	}
	return rec
}

func (s *IdentityStore) Save(rec IdentityRecord) error {
	name, code, err := ValidateIdentity(rec.Name, rec.Code)
	if err != nil {
		return err
	}
	rec.Name = name
	rec.Code = code
	if rec.LockName != "" {
		ln, err := ValidateLockName(rec.LockName)
		if err != nil {
			return err
		}
		rec.LockName = ln
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return WriteAtomicJSON(s.path, rec)
}

func WriteAtomicJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
