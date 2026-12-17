package core

import (
	"database/sql"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const LogLimit = 100

var ValidLogCategories = map[string]bool{
	"communication": true,
	"control":       true,
	"update":        true,
	"alarm":         true,
}

var sensitivePattern = regexp.MustCompile(`(?i)://|authorization|bearer\s|basic\s|token|secret|password|passwd|api[_-]?key|凭证\s*[=:：]|密码\s*[=:：]|-----BEGIN|[\r\n]|[{}]`)

type LogEntry struct {
	At       string `json:"at"`
	Category string `json:"category"`
	Subject  string `json:"subject"`
	Message  string `json:"message"`
	Error    bool   `json:"error"`
}

func PublicMessage(value, fallback string) string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fallback
	}
	if sensitivePattern.MatchString(trimmed) {
		return fallback
	}
	runes := []rune(trimmed)
	if len(runes) > 180 {
		return string(runes[:180])
	}
	return trimmed
}

func NewLogEntry(at time.Time, category, subject, message string, isErr bool) LogEntry {
	return LogEntry{
		At:       at.UTC().Format(time.RFC3339Nano),
		Category: category,
		Subject:  subject,
		Message:  PublicMessage(message, "未取得详细原因"),
		Error:    isErr,
	}
}

type DiagnosticStore struct {
	db     *sql.DB
	mu     sync.Mutex
	active map[string]faultRecord
}

type faultRecord struct {
	message string
	at      time.Time
}

func NewDiagnosticStore(db *sql.DB) (*DiagnosticStore, error) {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS diagnostic_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	at TEXT NOT NULL,
	category TEXT NOT NULL,
	subject TEXT NOT NULL,
	message TEXT NOT NULL,
	error INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_diag_cat_at ON diagnostic_logs(category, at DESC, id DESC);
`)
	if err != nil {
		return nil, err
	}
	return &DiagnosticStore{
		db:     db,
		active: make(map[string]faultRecord),
	}, nil
}

func (s *DiagnosticStore) Append(entries ...LogEntry) {
	if len(entries) == 0 {
		return
	}
	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	stmt, err := tx.Prepare(`INSERT INTO diagnostic_logs(at, category, subject, message, error) VALUES(?, ?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		return
	}
	defer stmt.Close()
	for _, e := range entries {
		errInt := 0
		if e.Error {
			errInt = 1
		}
		_, _ = stmt.Exec(e.At, e.Category, e.Subject, PublicMessage(e.Message, "未取得详细原因"), errInt)
	}
	// 保持最多 500 条诊断记录，防止长期运行膨胀
	_, _ = tx.Exec(`DELETE FROM diagnostic_logs WHERE id <= COALESCE((SELECT id FROM diagnostic_logs ORDER BY id DESC LIMIT 1 OFFSET 500), 0)`)
	_ = tx.Commit()
}

// ObserveDevice 首次通信异常立即记录，相同原因 5 分钟内去重；恢复正常读数时记录恢复条目。
func (s *DiagnosticStore) ObserveDevice(deviceID, contextPrefix, errReason string) {
	now := time.Now()
	s.mu.Lock()
	prev, hadPrev := s.active[deviceID]
	var toRecord *LogEntry
	if errReason != "" {
		msg := contextPrefix + "读取失败，" + errReason
		if hadPrev && prev.message == msg && now.Sub(prev.at) < 5*time.Minute {
			s.mu.Unlock()
			return
		}
		s.active[deviceID] = faultRecord{message: msg, at: now}
		entry := NewLogEntry(now, "communication", deviceID, msg, true)
		toRecord = &entry
	} else if hadPrev {
		delete(s.active, deviceID)
		msg := contextPrefix + "已重新取得有效读数"
		entry := NewLogEntry(now, "communication", deviceID, msg, false)
		toRecord = &entry
	}
	s.mu.Unlock()

	if toRecord != nil {
		s.Append(*toRecord)
	}
}

func (s *DiagnosticStore) Query(category string, subjectNames map[string]string, extra ...LogEntry) ([]LogEntry, error) {
	if category != "" && !ValidLogCategories[category] {
		return nil, errors.New("日志分类无效")
	}
	var rows *sql.Rows
	var err error
	if category != "" {
		rows, err = s.db.Query(`SELECT at, category, subject, message, error FROM diagnostic_logs WHERE category = ? ORDER BY at DESC, id DESC LIMIT ?`, category, LogLimit)
	} else {
		rows, err = s.db.Query(`SELECT at, category, subject, message, error FROM diagnostic_logs ORDER BY at DESC, id DESC LIMIT ?`, LogLimit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LogEntry
	for rows.Next() {
		var e LogEntry
		var errInt int
		if err := rows.Scan(&e.At, &e.Category, &e.Subject, &e.Message, &errInt); err == nil {
			if mapped, ok := subjectNames[e.Subject]; ok && mapped != "" {
				e.Subject = mapped
			}
			e.Message = PublicMessage(e.Message, "未取得详细原因")
			e.Error = errInt != 0
			out = append(out, e)
		}
	}
	for _, ex := range extra {
		if category == "" || ex.Category == category {
			if mapped, ok := subjectNames[ex.Subject]; ok && mapped != "" {
				ex.Subject = mapped
			}
			ex.Message = PublicMessage(ex.Message, "未取得详细原因")
			out = append(out, ex)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].At > out[j].At
	})
	if len(out) > LogLimit {
		out = out[:LogLimit]
	}
	if out == nil {
		out = []LogEntry{}
	}
	return out, nil
}
