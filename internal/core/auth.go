package core

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/pbkdf2"
)

var sixDigitsRe = regexp.MustCompile(`^[0-9]{6}$`)

const saltChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

type PasswordError struct {
	Message string
	Status  int
}

func (e *PasswordError) Error() string { return e.Message }

// MakeDjangoPBKDF2 生成与 Django 5.2 兼容的 pbkdf2_sha256$iterations$salt$b64hash
func MakeDjangoPBKDF2(password string, iterations int) (string, error) {
	if iterations <= 0 {
		iterations = 600000
	}
	salt := make([]byte, 22)
	for i := range salt {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(saltChars))))
		if err != nil {
			return "", err
		}
		salt[i] = saltChars[n.Int64()]
	}
	dk := pbkdf2.Key([]byte(password), salt, iterations, 32, sha256.New)
	b64 := base64.StdEncoding.EncodeToString(dk)
	return fmt.Sprintf("pbkdf2_sha256$%d$%s$%s", iterations, string(salt), b64), nil
}

func CheckDjangoPBKDF2(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2_sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter <= 0 {
		return false
	}
	expected, err := base64.StdEncoding.DecodeString(parts[3])
	if err != nil || len(expected) == 0 {
		return false
	}
	dk := pbkdf2.Key([]byte(password), []byte(parts[2]), iter, len(expected), sha256.New)
	return subtle.ConstantTimeCompare(dk, expected) == 1
}

// SaltedHMACSHA1 兼容 Django salted_hmac(key_salt, value, secret, sha1)
func SaltedHMACSHA1(keySalt, value, secret string) string {
	k := sha1.Sum([]byte(keySalt + secret))
	mac := hmac.New(sha1.New, k[:])
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

type SessionData struct {
	ID             string
	CSRFToken      string
	Unlocked       bool
	Fingerprint    string
	ConfirmedUntil time.Time
	UpdatedAt      time.Time
}

type AuthManager struct {
	db              *sql.DB
	defaultPIN      string
	secretKey       string
	cookieName      string
	csrfCookieName  string
	mu              sync.Mutex
	sessions        map[string]*SessionData
}

func NewAuthManager(db *sql.DB, defaultPIN, secretKey, cookiePrefix string) (*AuthManager, error) {
	if !sixDigitsRe.MatchString(defaultPIN) {
		defaultPIN = "123456"
	}
	if secretKey == "" {
		secretKey = "ihmeng-local-screen-secret-key"
	}
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS console_access (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	pin_hash TEXT NOT NULL DEFAULT '',
	failed_attempts INTEGER NOT NULL DEFAULT 0,
	locked_until TEXT NOT NULL DEFAULT ''
);
INSERT OR IGNORE INTO console_access(id, pin_hash, failed_attempts, locked_until) VALUES(1, '', 0, '');
`)
	if err != nil {
		return nil, err
	}
	return &AuthManager{
		db:             db,
		defaultPIN:     defaultPIN,
		secretKey:      secretKey,
		cookieName:     cookiePrefix + "_sessionid",
		csrfCookieName: "csrftoken",
		sessions:       make(map[string]*SessionData),
	}, nil
}

func (m *AuthManager) CurrentFingerprint() string {
	var pinHash string
	_ = m.db.QueryRow(`SELECT pin_hash FROM console_access WHERE id = 1`).Scan(&pinHash)
	return m.fingerprintFor(pinHash)
}

func (m *AuthManager) fingerprintFor(pinHash string) string {
	if pinHash != "" {
		return SaltedHMACSHA1("screen-lock-password-hash", pinHash, m.secretKey)
	}
	return SaltedHMACSHA1("screen-lock-password", m.defaultPIN, m.secretKey)
}

func (m *AuthManager) VerifyOrUpdatePIN(candidate string, newPIN *string) (string, *PasswordError) {
	if len(candidate) < 1 || len(candidate) > 128 {
		return "", &PasswordError{Message: "请输入密码。", Status: http.StatusBadRequest}
	}
	if newPIN != nil && !sixDigitsRe.MatchString(*newPIN) {
		return "", &PasswordError{Message: "新密码须为六位数字。", Status: http.StatusBadRequest}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var pinHash, lockedUntilStr string
	var failed int
	err := m.db.QueryRow(`SELECT pin_hash, failed_attempts, locked_until FROM console_access WHERE id = 1`).Scan(&pinHash, &failed, &lockedUntilStr)
	if err != nil {
		return "", &PasswordError{Message: "读取凭证状态失败。", Status: http.StatusInternalServerError}
	}
	now := time.Now().UTC()
	if lockedUntilStr != "" {
		if lu, err := time.Parse(time.RFC3339Nano, lockedUntilStr); err == nil && lu.After(now) {
			return "", &PasswordError{Message: "尝试过多，请一分钟后重试。", Status: http.StatusTooManyRequests}
		}
	}

	var valid bool
	if pinHash != "" {
		valid = CheckDjangoPBKDF2(candidate, pinHash)
	} else {
		valid = subtle.ConstantTimeCompare([]byte(candidate), []byte(m.defaultPIN)) == 1
	}

	nextHash := pinHash
	if valid && newPIN != nil {
		h, err := MakeDjangoPBKDF2(*newPIN, 600000)
		if err != nil {
			return "", &PasswordError{Message: "密码加密失败。", Status: http.StatusInternalServerError}
		}
		nextHash = h
	}

	failures := 0
	if !valid {
		failures = failed + 1
	}
	blocked := failures >= 5
	saveFailed := failures
	nextLocked := ""
	if blocked {
		saveFailed = 0
		nextLocked = now.Add(time.Minute).Format(time.RFC3339Nano)
	}

	_, _ = m.db.Exec(`UPDATE console_access SET pin_hash = ?, failed_attempts = ?, locked_until = ? WHERE id = 1`, nextHash, saveFailed, nextLocked)
	if !valid {
		return "", &PasswordError{Message: "密码不正确。", Status: http.StatusForbidden}
	}
	return m.fingerprintFor(nextHash), nil
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (m *AuthManager) GetOrCreateSession(w http.ResponseWriter, r *http.Request) *SessionData {
	m.mu.Lock()
	defer m.mu.Unlock()

	var sess *SessionData
	if c, err := r.Cookie(m.cookieName); err == nil && c.Value != "" {
		sess = m.sessions[c.Value]
	}
	if sess == nil {
		// 清理超过 24 小时未活动的过期会话
		cutoff := time.Now().Add(-24 * time.Hour)
		for k, v := range m.sessions {
			if v.UpdatedAt.Before(cutoff) {
				delete(m.sessions, k)
			}
		}
		sess = &SessionData{
			ID:        randomHex(24),
			CSRFToken: randomHex(24),
			UpdatedAt: time.Now(),
		}
		m.sessions[sess.ID] = sess
		http.SetCookie(w, &http.Cookie{
			Name:     m.cookieName,
			Value:    sess.ID,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})
	} else {
		sess.UpdatedAt = time.Now()
	}

	// 同步写入 csrftoken cookie 兼容前端读取
	if c, err := r.Cookie(m.csrfCookieName); err != nil || c.Value != sess.CSRFToken {
		http.SetCookie(w, &http.Cookie{
			Name:     m.csrfCookieName,
			Value:    sess.CSRFToken,
			Path:     "/",
			HttpOnly: false,
			SameSite: http.SameSiteLaxMode,
		})
	}
	return sess
}

func (m *AuthManager) IsUnlocked(r *http.Request) (*SessionData, bool) {
	fp := m.CurrentFingerprint()
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := r.Cookie(m.cookieName)
	if err != nil || c.Value == "" {
		return nil, false
	}
	sess := m.sessions[c.Value]
	if sess == nil || !sess.Unlocked {
		return sess, false
	}
	if sess.Fingerprint != fp {
		sess.Unlocked = false
		sess.ConfirmedUntil = time.Time{}
		return sess, false
	}
	sess.UpdatedAt = time.Now()
	return sess, true
}

func (m *AuthManager) UnlockSession(w http.ResponseWriter, r *http.Request, fingerprint string) *SessionData {
	sess := m.GetOrCreateSession(w, r)
	m.mu.Lock()
	sess.Unlocked = true
	sess.Fingerprint = fingerprint
	sess.UpdatedAt = time.Now()
	m.mu.Unlock()
	return sess
}

func (m *AuthManager) LockSession(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	if c, err := r.Cookie(m.cookieName); err == nil && c.Value != "" {
		if sess := m.sessions[c.Value]; sess != nil {
			sess.Unlocked = false
			sess.ConfirmedUntil = time.Time{}
		}
	}
	m.mu.Unlock()
}

func (m *AuthManager) ConfirmFiveMinutes(sess *SessionData) time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	until := time.Now().UTC().Add(5 * time.Minute)
	sess.ConfirmedUntil = until
	return until
}

func (m *AuthManager) IsConfirmed(sess *SessionData) (bool, time.Time) {
	if sess == nil {
		return false, time.Time{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if sess.ConfirmedUntil.IsZero() || !sess.ConfirmedUntil.After(time.Now().UTC()) {
		return false, time.Time{}
	}
	return true, sess.ConfirmedUntil
}

func (m *AuthManager) VerifyCSRF(r *http.Request, sess *SessionData) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}
	if sess == nil {
		return false
	}
	hdr := r.Header.Get("X-CSRFToken")
	if hdr == "" {
		hdr = r.Header.Get("X-Csrf-Token")
	}
	if hdr == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hdr), []byte(sess.CSRFToken)) == 1
}
