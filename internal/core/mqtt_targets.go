package core

import (
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/google/uuid"
)

const MaxMqttTargets = 16

type MqttTargetState struct {
	Connected  bool    `json:"connected"`
	Message    string  `json:"message"`
	LastSentAt *string `json:"last_sent_at"`
}

type MqttTargetDTO struct {
	ID              string          `json:"id"`
	Server          string          `json:"server"`
	Topic           string          `json:"topic"`
	Username        string          `json:"username"`
	PasswordSet     bool            `json:"password_set"`
	Enabled         bool            `json:"enabled"`
	IntervalSeconds int             `json:"interval_seconds"`
	Revision        int             `json:"revision"`
	State           MqttTargetState `json:"state"`
}

type mqttTargetRow struct {
	ID              string
	Server          string
	Topic           string
	Username        string
	Password        string
	Enabled         bool
	IntervalSeconds int
	Revision        int
}

type mqttWorker struct {
	row        mqttTargetRow
	stopCh     chan struct{}
	sendNowCh  chan struct{}
	mu         sync.RWMutex
	connected  bool
	message    string
	lastSentAt *string
}

type PayloadBuilder func() ([]byte, error)

type MqttManager struct {
	db      *sql.DB
	builder PayloadBuilder
	mu      sync.Mutex
	workers map[string]*mqttWorker
	closed  bool
}

func NewMqttManager(db *sql.DB, builder PayloadBuilder) (*MqttManager, error) {
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS mqtt_targets (
	id TEXT PRIMARY KEY,
	server TEXT NOT NULL,
	topic TEXT NOT NULL,
	username TEXT NOT NULL DEFAULT '',
	password TEXT NOT NULL DEFAULT '',
	enabled INTEGER NOT NULL DEFAULT 1,
	interval_seconds INTEGER NOT NULL DEFAULT 10,
	revision INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL
);
`)
	if err != nil {
		return nil, err
	}
	m := &MqttManager{
		db:      db,
		builder: builder,
		workers: make(map[string]*mqttWorker),
	}
	m.ReloadWorkers()
	return m, nil
}

func ValidateMqttServer(raw string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", errors.New("请填写 MQTT 服务器地址。")
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "mqtt://" + trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", "", errors.New("MQTT 服务器地址格式无效，请使用 mqtt://主机:端口 或 mqtts://主机:端口。")
	}
	scheme := strings.ToLower(u.Scheme)
	var brokerScheme, defaultPort string
	switch scheme {
	case "mqtt", "tcp":
		scheme = "mqtt"
		brokerScheme = "tcp"
		defaultPort = "1883"
	case "mqtts", "ssl", "tls":
		scheme = "mqtts"
		brokerScheme = "ssl"
		defaultPort = "8883"
	default:
		return "", "", errors.New("MQTT 仅支持 mqtt:// 或 mqtts:// 协议。")
	}
	host := u.Hostname()
	port := u.Port()
	if host == "" {
		return "", "", errors.New("请填写有效的 MQTT 主机名或 IP。")
	}
	if port == "" {
		port = defaultPort
	}
	canonical := fmt.Sprintf("%s://%s:%s", scheme, host, port)
	brokerURL := fmt.Sprintf("%s://%s:%s", brokerScheme, host, port)
	return canonical, brokerURL, nil
}

func ValidateMqttTopic(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	if len(t) == 0 || len([]rune(t)) > 240 || strings.ContainsAny(t, "+#") || hasControlRune(t) {
		return "", errors.New("Topic 需为 1–240 个有效字符，且不能包含通配符 + 或 #。")
	}
	return t, nil
}

func (m *MqttManager) loadRows() ([]mqttTargetRow, error) {
	rows, err := m.db.Query(`SELECT id, server, topic, username, password, enabled, interval_seconds, revision FROM mqtt_targets ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []mqttTargetRow
	for rows.Next() {
		var r mqttTargetRow
		var en int
		if err := rows.Scan(&r.ID, &r.Server, &r.Topic, &r.Username, &r.Password, &en, &r.IntervalSeconds, &r.Revision); err == nil {
			r.Enabled = en != 0
			list = append(list, r)
		}
	}
	return list, nil
}

func (m *MqttManager) ReloadWorkers() {
	rows, err := m.loadRows()
	if err != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	active := make(map[string]bool)
	for _, r := range rows {
		active[r.ID] = true
		existing, ok := m.workers[r.ID]
		if ok && existing.row == r {
			continue
		}
		if ok {
			close(existing.stopCh)
			delete(m.workers, r.ID)
		}
		if r.Enabled {
			w := &mqttWorker{
				row:       r,
				stopCh:    make(chan struct{}),
				sendNowCh: make(chan struct{}, 1),
				message:   "连接中",
			}
			m.workers[r.ID] = w
			go m.runWorker(w)
		}
	}
	for id, w := range m.workers {
		if !active[id] {
			close(w.stopCh)
			delete(m.workers, id)
		}
	}
}

func (m *MqttManager) runWorker(w *mqttWorker) {
	_, brokerURL, err := ValidateMqttServer(w.row.Server)
	if err != nil {
		w.mu.Lock()
		w.connected = false
		w.message = "地址无效"
		w.mu.Unlock()
		return
	}
	opts := mqtt.NewClientOptions().
		AddBroker(brokerURL).
		SetClientID("ihmeng-" + w.row.ID[:8] + "-" + randomHex(3)).
		SetAutoReconnect(true).
		SetConnectRetry(true).
		SetConnectRetryInterval(5 * time.Second).
		SetConnectTimeout(5 * time.Second).
		SetWriteTimeout(5 * time.Second)
	if w.row.Username != "" {
		opts.SetUsername(w.row.Username)
		opts.SetPassword(w.row.Password)
	}
	if strings.HasPrefix(brokerURL, "ssl://") {
		opts.SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12})
	}
	opts.OnConnect = func(_ mqtt.Client) {
		w.mu.Lock()
		w.connected = true
		if w.lastSentAt == nil {
			w.message = "已连接"
		}
		w.mu.Unlock()
	}
	opts.OnConnectionLost = func(_ mqtt.Client, _ error) {
		w.mu.Lock()
		w.connected = false
		w.message = "连接断开，正在重连"
		w.mu.Unlock()
	}

	client := mqtt.NewClient(opts)
	tok := client.Connect()
	_ = tok.WaitTimeout(3 * time.Second)
	defer client.Disconnect(200)

	interval := time.Duration(w.row.IntervalSeconds) * time.Second
	if interval < time.Second {
		interval = 10 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	publishOnce := func() {
		if !client.IsConnectionOpen() || m.builder == nil {
			return
		}
		payload, err := m.builder()
		if err != nil || len(payload) == 0 {
			return
		}
		pt := client.Publish(w.row.Topic, 0, false, payload)
		if pt.WaitTimeout(4*time.Second) && pt.Error() == nil {
			ts := time.Now().UTC().Format(time.RFC3339Nano)
			w.mu.Lock()
			w.connected = true
			w.message = "已发送"
			w.lastSentAt = &ts
			w.mu.Unlock()
		} else {
			w.mu.Lock()
			w.message = "发送失败"
			w.mu.Unlock()
		}
	}

	for {
		select {
		case <-w.stopCh:
			return
		case <-w.sendNowCh:
			publishOnce()
		case <-ticker.C:
			publishOnce()
		}
	}
}

func (m *MqttManager) AnyConnected() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.workers {
		w.mu.RLock()
		c := w.connected
		w.mu.RUnlock()
		if c {
			return true
		}
	}
	return false
}

// PublishNow 非阻塞触发所有已启用 MQTT 目标立即推送一帧（如任务结束即时推送 finished_at）。
func (m *MqttManager) PublishNow() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.workers {
		select {
		case w.sendNowCh <- struct{}{}:
		default:
		}
	}
}

func (m *MqttManager) toDTO(r mqttTargetRow) MqttTargetDTO {
	st := MqttTargetState{Connected: false, Message: "未启用"}
	if r.Enabled {
		st.Message = "连接中"
		m.mu.Lock()
		w := m.workers[r.ID]
		m.mu.Unlock()
		if w != nil {
			w.mu.RLock()
			st.Connected = w.connected
			st.Message = w.message
			st.LastSentAt = w.lastSentAt
			w.mu.RUnlock()
		}
	}
	return MqttTargetDTO{
		ID:              r.ID,
		Server:          r.Server,
		Topic:           r.Topic,
		Username:        r.Username,
		PasswordSet:     r.Password != "",
		Enabled:         r.Enabled,
		IntervalSeconds: r.IntervalSeconds,
		Revision:        r.Revision,
		State:           st,
	}
}

func (m *MqttManager) List() ([]MqttTargetDTO, error) {
	rows, err := m.loadRows()
	if err != nil {
		return nil, err
	}
	out := make([]MqttTargetDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, m.toDTO(r))
	}
	return out, nil
}

type MqttUpsertInput struct {
	Server          string  `json:"server"`
	Topic           string  `json:"topic"`
	Username        string  `json:"username"`
	Password        *string `json:"password,omitempty"`
	Enabled         bool    `json:"enabled"`
	IntervalSeconds int     `json:"interval_seconds"`
	Revision        int     `json:"revision,omitempty"`
}

func (m *MqttManager) Create(in MqttUpsertInput) (MqttTargetDTO, int, error) {
	srv, _, err := ValidateMqttServer(in.Server)
	if err != nil {
		return MqttTargetDTO{}, 400, err
	}
	topic, err := ValidateMqttTopic(in.Topic)
	if err != nil {
		return MqttTargetDTO{}, 400, err
	}
	if in.IntervalSeconds < 1 || in.IntervalSeconds > 86400 {
		return MqttTargetDTO{}, 400, errors.New("上传间隔须为 1–86400 秒的整数。")
	}
	var count int
	_ = m.db.QueryRow(`SELECT COUNT(*) FROM mqtt_targets`).Scan(&count)
	if count >= MaxMqttTargets {
		return MqttTargetDTO{}, 400, fmt.Errorf("最多可配置 %d 个上传目标。", MaxMqttTargets)
	}
	pw := ""
	if in.Password != nil {
		pw = *in.Password
	}
	id := uuid.NewString()
	en := 0
	if in.Enabled {
		en = 1
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = m.db.Exec(`INSERT INTO mqtt_targets(id, server, topic, username, password, enabled, interval_seconds, revision, created_at) VALUES(?,?,?,?,?,?,?,1,?)`,
		id, srv, topic, strings.TrimSpace(in.Username), pw, en, in.IntervalSeconds, now)
	if err != nil {
		return MqttTargetDTO{}, 500, errors.New("保存上传目标失败。")
	}
	m.ReloadWorkers()
	return m.toDTO(mqttTargetRow{
		ID: id, Server: srv, Topic: topic, Username: strings.TrimSpace(in.Username),
		Password: pw, Enabled: in.Enabled, IntervalSeconds: in.IntervalSeconds, Revision: 1,
	}), 201, nil
}

func (m *MqttManager) Update(id string, rawBody []byte) (MqttTargetDTO, int, error) {
	var in MqttUpsertInput
	if err := json.Unmarshal(rawBody, &in); err != nil {
		return MqttTargetDTO{}, 400, errors.New("请求格式不正确。")
	}
	var rawMap map[string]json.RawMessage
	_ = json.Unmarshal(rawBody, &rawMap)
	_, hasPasswordField := rawMap["password"]

	srv, _, err := ValidateMqttServer(in.Server)
	if err != nil {
		return MqttTargetDTO{}, 400, err
	}
	topic, err := ValidateMqttTopic(in.Topic)
	if err != nil {
		return MqttTargetDTO{}, 400, err
	}
	if in.IntervalSeconds < 1 || in.IntervalSeconds > 86400 || in.Revision < 1 {
		return MqttTargetDTO{}, 400, errors.New("上传间隔须为 1–86400 秒的整数，并提交有效版本号。")
	}

	var curPw string
	var curRev int
	err = m.db.QueryRow(`SELECT password, revision FROM mqtt_targets WHERE id = ?`, id).Scan(&curPw, &curRev)
	if errors.Is(err, sql.ErrNoRows) {
		return MqttTargetDTO{}, 404, errors.New("目标已删除。")
	}
	if err != nil {
		return MqttTargetDTO{}, 500, errors.New("读取上传目标失败。")
	}
	if curRev != in.Revision {
		return MqttTargetDTO{}, 409, errors.New("目标已被修改，请重新载入。")
	}

	nextPw := curPw
	if hasPasswordField {
		if in.Password == nil {
			nextPw = ""
		} else {
			nextPw = *in.Password
		}
	}
	en := 0
	if in.Enabled {
		en = 1
	}
	res, err := m.db.Exec(`UPDATE mqtt_targets SET server=?, topic=?, username=?, password=?, enabled=?, interval_seconds=?, revision=revision+1 WHERE id=? AND revision=?`,
		srv, topic, strings.TrimSpace(in.Username), nextPw, en, in.IntervalSeconds, id, in.Revision)
	if err != nil {
		return MqttTargetDTO{}, 500, errors.New("更新上传目标失败。")
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return MqttTargetDTO{}, 409, errors.New("目标已被修改，请重新载入。")
	}
	m.ReloadWorkers()
	return m.toDTO(mqttTargetRow{
		ID: id, Server: srv, Topic: topic, Username: strings.TrimSpace(in.Username),
		Password: nextPw, Enabled: in.Enabled, IntervalSeconds: in.IntervalSeconds, Revision: in.Revision + 1,
	}), 200, nil
}

func (m *MqttManager) Delete(id string, revision int) (int, error) {
	if revision < 1 {
		return 400, errors.New("缺少有效版本号。")
	}
	res, err := m.db.Exec(`DELETE FROM mqtt_targets WHERE id = ? AND revision = ?`, id, revision)
	if err != nil {
		return 500, errors.New("删除上传目标失败。")
	}
	if aff, _ := res.RowsAffected(); aff == 0 {
		return 409, errors.New("目标已被修改或已删除，请刷新重试。")
	}
	m.ReloadWorkers()
	return 200, nil
}

func (m *MqttManager) SendNow(id string) (int, error) {
	m.mu.Lock()
	w := m.workers[id]
	m.mu.Unlock()
	if w == nil {
		return 409, errors.New("目标尚未连接，或配置正在应用，请稍后重试。")
	}
	w.mu.RLock()
	conn := w.connected
	w.mu.RUnlock()
	if !conn {
		return 409, errors.New("目标尚未连接，或配置正在应用，请稍后重试。")
	}
	select {
	case w.sendNowCh <- struct{}{}:
	default:
	}
	return 202, nil
}

func (m *MqttManager) Close() {
	m.mu.Lock()
	m.closed = true
	for id, w := range m.workers {
		close(w.stopCh)
		delete(m.workers, id)
	}
	m.mu.Unlock()
}
