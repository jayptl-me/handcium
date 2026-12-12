package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jayptl-me/handcium/internal/sysutil"
)

// HermesEnv is the Hermes env file the bot token falls back to.
var HermesEnv string

func init() {
	home, _ := os.UserHomeDir()
	HermesEnv = filepath.Join(home, ".hermes", ".env")
}

// tokenShape is what a bot token looks like. No left word boundary: a token
// in a URL reads /bot123456789:AAA... and \b fails between t and 1.
var tokenShapeRe = regexp.MustCompile(`\d{6,12}:[A-Za-z0-9_-]{30,}`)

// Scrub removes bot-token shapes from any text that leaves this package.
func Scrub(text string) string {
	return tokenShapeRe.ReplaceAllString(text, "<bot-token>")
}

// Log writes one scrubbed line to stderr.
func Log(message string) {
	fmt.Fprintf(os.Stderr, "[notify] %s\n", Scrub(message))
}

// Config is where a message goes. The token is never logged by this package.
type Config struct {
	Token    string
	ChatID   string
	ThreadID string
}

// fromFile reads the wanted values at call time, never logs them.
func fromFile(path string) map[string]string {
	if path == "" {
		path = HermesEnv
	}
	wanted := map[string]bool{
		"TELEGRAM_BOT_TOKEN": true, "TELEGRAM_HOME_CHANNEL": true,
		"TELEGRAM_HOME_CHANNEL_THREAD_ID": true,
	}
	found := map[string]string{}
	data, err := os.ReadFile(path)
	if err != nil {
		return found
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || !strings.Contains(line, "=") {
			continue
		}
		key, value, _ := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if wanted[key] {
			found[key] = strings.Trim(strings.TrimSpace(value), "\"'")
		}
	}
	return found
}

// NotifyConfig: environment wins, the Hermes file is the fallback.
func NotifyConfig() Config {
	f := fromFile("")
	token := os.Getenv("TELEGRAM_BOT_TOKEN")
	if token == "" {
		token = f["TELEGRAM_BOT_TOKEN"]
	}
	chatID := os.Getenv("TELEGRAM_HOME_CHANNEL")
	if chatID == "" {
		chatID = f["TELEGRAM_HOME_CHANNEL"]
	}
	threadID := os.Getenv("TELEGRAM_HOME_CHANNEL_THREAD_ID")
	if threadID == "" {
		threadID = f["TELEGRAM_HOME_CHANNEL_THREAD_ID"]
	}
	return Config{Token: token, ChatID: chatID, ThreadID: threadID}
}

// ReadyInfo says whether a message could be sent, without sending.
type ReadyInfo struct {
	OK       bool   `json:"ok"`
	HasToken bool   `json:"has_token"`
	HasChat  bool   `json:"has_chat"`
	Source   string `json:"source"`
}

// Ready never returns the token.
func Ready() ReadyInfo {
	cfg := NotifyConfig()
	source := "environment only"
	if _, err := os.Stat(HermesEnv); err == nil {
		source = HermesEnv
	}
	return ReadyInfo{
		OK:       cfg.Token != "" && cfg.ChatID != "",
		HasToken: cfg.Token != "", HasChat: cfg.ChatID != "", Source: source,
	}
}

// SendOptions tunes one Send. Timeout 0 means 15 s.
type SendOptions struct {
	ThreadID string
	DryRun   bool
	Timeout  time.Duration
}

// SendResult reports what happened. Never raises, never echoes the token.
type SendResult struct {
	OK        bool   `json:"ok"`
	Sent      bool   `json:"sent"`
	Error     string `json:"error,omitempty"`
	DryRun    bool   `json:"dry_run,omitempty"`
	WouldSend string `json:"would_send,omitempty"`
	Chat      string `json:"chat,omitempty"`
	Thread    string `json:"thread,omitempty"`
	MessageID any    `json:"messageId,omitempty"`
}

// Send posts one message to Jay's phone via the existing Hermes bot.
func Send(text string, opts SendOptions) SendResult {
	body := Scrub(strings.TrimSpace(text))
	if body == "" {
		return SendResult{OK: false, Sent: false,
			Error: "nothing to say: an empty message would buzz his phone for no reason"}
	}
	cfg := NotifyConfig()
	if cfg.Token == "" {
		return SendResult{OK: false, Sent: false,
			Error: fmt.Sprintf("no bot token: set TELEGRAM_BOT_TOKEN, or put one in %s", HermesEnv)}
	}
	if cfg.ChatID == "" {
		return SendResult{OK: false, Sent: false,
			Error: "no chat to send to: TELEGRAM_HOME_CHANNEL is not set"}
	}
	said := sysutil.TruncateRunes(body, 3500)
	payload := map[string]any{
		"chat_id": cfg.ChatID, "text": said, "disable_web_page_preview": true,
	}
	topic := strings.TrimSpace(firstNonEmpty(opts.ThreadID, cfg.ThreadID))
	if isAllDigits(topic) {
		payload["message_thread_id"] = atoiSafe(topic)
	}
	if opts.DryRun {
		return SendResult{OK: true, Sent: false, DryRun: true, WouldSend: said,
			Chat: cfg.ChatID, Thread: topic}
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	data, _ := json.Marshal(payload)
	url := "https://api.telegram.org/bot" + cfg.Token + "/sendMessage"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		Log("send failed: " + err.Error())
		return SendResult{OK: false, Sent: false, Error: Scrub(err.Error())}
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		Log("send failed: " + err.Error())
		return SendResult{OK: false, Sent: false, Error: Scrub(err.Error())}
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	var answer struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	_ = json.Unmarshal(respBody, &answer)
	if resp.StatusCode != http.StatusOK {
		detail := answer.Description
		Log(fmt.Sprintf("send failed: %d %s", resp.StatusCode, detail))
		if detail == "" {
			detail = resp.Status
		}
		return SendResult{OK: false, Sent: false,
			Error: Scrub(fmt.Sprintf("the bot refused (%d): %s", resp.StatusCode, detail))}
	}
	if !answer.OK {
		reason := answer.Description
		if reason == "" {
			reason = "no reason"
		}
		return SendResult{OK: false, Sent: false,
			Error: Scrub("the bot refused: " + reason)}
	}
	var result struct {
		MessageID any `json:"message_id"`
		Chat      struct {
			ID any `json:"id"`
		} `json:"chat"`
	}
	_ = json.Unmarshal(answer.Result, &result)
	chat := cfg.ChatID
	if result.Chat.ID != nil {
		chat = fmt.Sprint(result.Chat.ID)
	}
	return SendResult{OK: true, Sent: true, MessageID: result.MessageID,
		Chat: chat, Thread: topic}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Link is where the bot is, for when a message never arrives.
func Link(botUsername string) string {
	name := strings.TrimLeft(botUsername, "@")
	if name == "" {
		name = "the bot"
	}
	return "https://t.me/" + name
}
