package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Config struct {
	AppID         string
	AppSecret     string
	AccessToken   string
	DefaultOpenID string
	UserMap       map[string]string
	GroupMap      map[string]string
	Port          string
	BotNickname   string
}

type TokenCache struct {
	mu        sync.Mutex
	value     string
	expiresAt time.Time
}

type SentMsgRef struct {
	TargetType string // "users" or "groups"
	OpenID     string
}

type MsgHistory struct {
	mu    sync.Mutex
	order []string
	items map[string]SentMsgRef
}

func (h *MsgHistory) Put(msgID, targetType, openid string) {
	if msgID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.items == nil {
		h.items = make(map[string]SentMsgRef)
	}
	if _, exists := h.items[msgID]; !exists {
		h.order = append(h.order, msgID)
	}
	h.items[msgID] = SentMsgRef{TargetType: targetType, OpenID: openid}
	for len(h.order) > 500 {
		oldest := h.order[0]
		h.order = h.order[1:]
		delete(h.items, oldest)
	}
}

func (h *MsgHistory) Get(msgID string) (SentMsgRef, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ref, ok := h.items[msgID]
	return ref, ok
}

var (
	cfg        Config
	tokenCache TokenCache
	msgHistory MsgHistory
	httpClient = &http.Client{Timeout: 30 * time.Second}
	cqImgRe    = regexp.MustCompile(`\[CQ:image,[^\]]*(?:url|file)=([^,\]]+)[^\]]*\]`)
)

func loadConfig() Config {
	userMap := map[string]string{}
	if raw := os.Getenv("USER_MAP_JSON"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &userMap); err != nil {
			log.Fatalf("invalid USER_MAP_JSON: %v", err)
		}
	}
	groupMap := map[string]string{}
	if raw := os.Getenv("GROUP_MAP_JSON"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &groupMap); err != nil {
			log.Fatalf("invalid GROUP_MAP_JSON: %v", err)
		}
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "5707"
	}
	appID := os.Getenv("QQ_APP_ID")
	secret := os.Getenv("QQ_APP_SECRET")
	if appID == "" || secret == "" {
		log.Fatal("QQ_APP_ID and QQ_APP_SECRET are required")
	}
	nickname := os.Getenv("BOT_NICKNAME")
	if nickname == "" {
		nickname = "QQBot"
	}
	return Config{
		AppID:         appID,
		AppSecret:     secret,
		AccessToken:   os.Getenv("ONEBOT_ACCESS_TOKEN"),
		DefaultOpenID: os.Getenv("DEFAULT_OPENID"),
		UserMap:       userMap,
		GroupMap:      groupMap,
		Port:          port,
		BotNickname:   nickname,
	}
}

func getQQToken(forceRefresh bool) (string, error) {
	tokenCache.mu.Lock()
	defer tokenCache.mu.Unlock()

	if !forceRefresh && tokenCache.value != "" && time.Now().Before(tokenCache.expiresAt.Add(-2*time.Minute)) {
		return tokenCache.value, nil
	}

	payload, _ := json.Marshal(map[string]string{
		"appId":        cfg.AppID,
		"clientSecret": cfg.AppSecret,
	})
	resp, err := httpClient.Post("https://bots.qq.com/app/getAppAccessToken", "application/json", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token HTTP %d: %s", resp.StatusCode, string(body))
	}

	var res struct {
		AccessToken string          `json:"access_token"`
		ExpiresIn   json.RawMessage `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.AccessToken == "" {
		return "", fmt.Errorf("invalid token response: %s", string(body))
	}

	expSec := 7200
	expStr := strings.Trim(string(res.ExpiresIn), "\" ")
	if n, err := strconv.Atoi(expStr); err == nil && n > 0 {
		expSec = n
	}

	tokenCache.value = res.AccessToken
	tokenCache.expiresAt = time.Now().Add(time.Duration(expSec) * time.Second)
	log.Printf("[token] refreshed, expires_in=%ds", expSec)
	return tokenCache.value, nil
}

func isHex32(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func stringifyID(raw any) string {
	switch v := raw.(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatInt(int64(v), 10)
	case int64:
		return strconv.FormatInt(v, 10)
	default:
		return ""
	}
}

func resolveUserOpenID(raw any) (string, error) {
	uid := stringifyID(raw)
	if openid, ok := cfg.UserMap[uid]; ok {
		return openid, nil
	}
	if isHex32(uid) {
		return uid, nil
	}
	if cfg.DefaultOpenID != "" {
		return cfg.DefaultOpenID, nil
	}
	return "", fmt.Errorf("unknown user_id: %s", uid)
}

func resolveGroupOpenID(raw any) (string, error) {
	gid := stringifyID(raw)
	if openid, ok := cfg.GroupMap[gid]; ok {
		return openid, nil
	}
	if isHex32(gid) {
		return gid, nil
	}
	return "", fmt.Errorf("unknown group_id: %s (configure GROUP_MAP_JSON)", gid)
}

func extractCQImage(s string) (cleanText, imgURL, imgB64 string) {
	matches := cqImgRe.FindStringSubmatch(s)
	if len(matches) < 2 {
		return s, "", ""
	}
	val := strings.TrimSpace(matches[1])
	val = strings.ReplaceAll(val, "&amp;", "&")
	if strings.HasPrefix(val, "http://") || strings.HasPrefix(val, "https://") {
		imgURL = val
	} else if strings.HasPrefix(val, "base64://") {
		imgB64 = strings.TrimPrefix(val, "base64://")
	}
	cleanText = strings.TrimSpace(cqImgRe.ReplaceAllString(s, ""))
	return cleanText, imgURL, imgB64
}

func extractSegments(msg any) (text string, imgURL string, imgB64 string) {
	switch v := msg.(type) {
	case string:
		return extractCQImage(v)
	case []any:
		var b strings.Builder
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				b.WriteString(fmt.Sprint(item))
				continue
			}
			t := fmt.Sprint(m["type"])
			data, _ := m["data"].(map[string]any)
			if t == "text" && data != nil {
				b.WriteString(fmt.Sprint(data["text"]))
			} else if t == "image" && data != nil {
				u := strings.TrimSpace(fmt.Sprint(data["url"]))
				f := strings.TrimSpace(fmt.Sprint(data["file"]))
				if u != "" && u != "<nil>" {
					imgURL = u
				} else if strings.HasPrefix(f, "http://") || strings.HasPrefix(f, "https://") {
					imgURL = f
				} else if strings.HasPrefix(f, "base64://") {
					imgB64 = strings.TrimPrefix(f, "base64://")
				}
			} else {
				b.WriteString(fmt.Sprintf("[%s]", t))
			}
		}
		return b.String(), imgURL, imgB64
	default:
		if msg == nil {
			return "", "", ""
		}
		return extractCQImage(fmt.Sprint(msg))
	}
}

func callQQAPI(method, url string, payload map[string]any) (map[string]any, error) {
	var raw []byte
	var err error
	if payload != nil {
		raw, err = json.Marshal(payload)
		if err != nil {
			return nil, err
		}
	}

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		token, err := getQQToken(attempt > 0)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * 500 * time.Millisecond)
			continue
		}
		var bodyReader io.Reader
		if raw != nil {
			bodyReader = bytes.NewReader(raw)
		}
		req, _ := http.NewRequest(method, url, bodyReader)
		req.Header.Set("Authorization", "QQBot "+token)
		if raw != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = err
			time.Sleep(time.Duration(attempt+1) * 500 * time.Millisecond)
			continue
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			out := map[string]any{}
			if len(bytes.TrimSpace(body)) > 0 {
				_ = json.Unmarshal(body, &out)
			}
			return out, nil
		}
		lastErr = fmt.Errorf("QQ API HTTP %d: %s", resp.StatusCode, string(body))
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode >= 500 {
			time.Sleep(time.Duration(attempt+1) * 500 * time.Millisecond)
			continue
		}
		break
	}
	return nil, lastErr
}

func sendQQPayload(targetType, openid string, payload map[string]any) (map[string]any, error) {
	url := fmt.Sprintf("https://api.sgroup.qq.com/v2/%s/%s/messages", targetType, openid)
	res, err := callQQAPI(http.MethodPost, url, payload)
	if err == nil {
		if id, ok := res["id"].(string); ok && id != "" {
			msgHistory.Put(id, targetType, openid)
		}
	}
	return res, err
}

func sendQQMedia(targetType, openid string, fileType int, mediaURL, fileData, caption string) (map[string]any, error) {
	uploadPayload := map[string]any{
		"file_type":    fileType,
		"srv_send_msg": false,
	}
	if strings.TrimSpace(mediaURL) != "" {
		uploadPayload["url"] = strings.TrimSpace(mediaURL)
	} else if strings.TrimSpace(fileData) != "" {
		b64 := strings.TrimSpace(fileData)
		if idx := strings.Index(b64, ";base64,"); idx != -1 {
			b64 = b64[idx+len(";base64,"):]
		}
		uploadPayload["file_data"] = b64
	} else {
		return nil, errors.New("either url or file_data (base64) is required")
	}

	uploadURL := fmt.Sprintf("https://api.sgroup.qq.com/v2/%s/%s/files", targetType, openid)
	upRes, err := callQQAPI(http.MethodPost, uploadURL, uploadPayload)
	if err != nil {
		return nil, fmt.Errorf("upload failed: %w", err)
	}
	fileInfo := fmt.Sprint(upRes["file_info"])
	if fileInfo == "" || fileInfo == "<nil>" {
		return nil, fmt.Errorf("missing file_info in upload response: %v", upRes)
	}

	msgPayload := map[string]any{
		"msg_type": 7,
		"media":    map[string]any{"file_info": fileInfo},
	}
	if strings.TrimSpace(caption) != "" {
		msgPayload["content"] = trimText(caption)
	}
	return sendQQPayload(targetType, openid, msgPayload)
}


var (
	botNickMu sync.Mutex
	botNick   string
)

func getBotNickname() string {
	if cfg.BotNickname != "" && cfg.BotNickname != "QQBot" {
		return cfg.BotNickname
	}
	botNickMu.Lock()
	defer botNickMu.Unlock()
	if botNick != "" {
		return botNick
	}
	res, err := callQQAPI(http.MethodGet, "https://api.sgroup.qq.com/users/@me", nil)
	if err == nil {
		if name, ok := res["username"].(string); ok && strings.TrimSpace(name) != "" {
			botNick = strings.TrimSpace(name)
			log.Printf("[bot] fetched nickname from QQ API: %s", botNick)
			return botNick
		}
	}
	return "QQBot"
}

func writeJSON(w http.ResponseWriter, code int, obj any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(obj)
}

func writeFail(w http.ResponseWriter, httpCode, retcode int, msg string) {
	writeJSON(w, httpCode, map[string]any{
		"status":  "failed",
		"retcode": retcode,
		"data":    nil,
		"message": msg,
		"wording": msg,
	})
}

// checkAuth returns (httpStatus, retcode, errMsg); httpStatus == 0 means authorized.
func checkAuth(r *http.Request) (int, int, string) {
	if cfg.AccessToken == "" {
		return 0, 0, ""
	}
	qsToken := r.URL.Query().Get("access_token")
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if qsToken == "" && authHeader == "" {
		return http.StatusUnauthorized, 1401, "missing access_token"
	}
	if qsToken == cfg.AccessToken || authHeader == "Bearer "+cfg.AccessToken || authHeader == "Token "+cfg.AccessToken || authHeader == cfg.AccessToken {
		return 0, 0, ""
	}
	return http.StatusForbidden, 1403, "invalid access_token"
}

var (
	looseUserIDRe  = regexp.MustCompile(`"user_id"\s*:\s*"?(\d+)"?`)
	looseGroupIDRe = regexp.MustCompile(`"group_id"\s*:\s*"?(\d+)"?`)
	looseMsgKeyRe  = regexp.MustCompile(`"message"\s*:\s*"`)
)

// escapeJSONControlChars escapes raw control bytes (e.g. unescaped \n/\r/\t from template webhooks)
// inside JSON string literals so json.Unmarshal can recover the payload.
func escapeJSONControlChars(raw []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(raw) + 16)
	inStr := false
	escaped := false
	for _, b := range raw {
		if !inStr {
			if b == '"' {
				inStr = true
			}
			out.WriteByte(b)
			continue
		}
		if escaped {
			out.WriteByte(b)
			escaped = false
			continue
		}
		if b == '\\' {
			out.WriteByte(b)
			escaped = true
			continue
		}
		if b == '"' {
			inStr = false
			out.WriteByte(b)
			continue
		}
		switch b {
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if b < 0x20 {
				fmt.Fprintf(&out, `\u%04x`, b)
			} else {
				out.WriteByte(b)
			}
		}
	}
	return out.Bytes()
}

// extractLooseJSONFields extracts common OneBot fields when raw JSON still fails
// (e.g. unescaped double quotes inside "message").
func extractLooseJSONFields(raw []byte) map[string]any {
	res := map[string]any{}
	s := string(raw)
	if m := looseUserIDRe.FindStringSubmatch(s); len(m) == 2 {
		res["user_id"] = m[1]
	}
	if m := looseGroupIDRe.FindStringSubmatch(s); len(m) == 2 {
		res["group_id"] = m[1]
	}
	if loc := looseMsgKeyRe.FindStringIndex(s); loc != nil {
		rest := s[loc[1]:]
		end := strings.LastIndex(rest, `"`)
		if end > 0 {
			msg := rest[:end]
			msg = strings.NewReplacer(`\n`, "\n", `\r`, "\r", `\t`, "\t", `\"`, `"`, `\\`, `\`).Replace(msg)
			res["message"] = msg
		}
	}
	return res
}

func parseBody(r *http.Request) map[string]any {
	res := map[string]any{}
	if r.Body == nil {
		return res
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 15<<20))
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return res
	}
	if err := json.Unmarshal(trimmed, &res); err == nil {
		return res
	} else if trimmed[0] == '{' {
		sanitized := escapeJSONControlChars(trimmed)
		if err2 := json.Unmarshal(sanitized, &res); err2 == nil {
			log.Printf("[parseBody] recovered malformed json (escaped control chars), len=%d", len(trimmed))
			return res
		}
		if loose := extractLooseJSONFields(trimmed); len(loose) > 0 && strField(loose, "message") != "" {
			log.Printf("[parseBody] recovered malformed json via loose extractor, len=%d err=%v", len(trimmed), err)
			return loose
		}
		log.Printf("[parseBody] json unmarshal failed: %v (len=%d)", err, len(trimmed))
	}

	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.Contains(ct, "application/x-www-form-urlencoded") || (trimmed[0] != '{' && bytes.Contains(trimmed, []byte("="))) {
		if vals, err := url.ParseQuery(string(trimmed)); err == nil && len(vals) > 0 {
			hasKnown := false
			for k, v := range vals {
				if len(v) > 0 {
					res[k] = v[0]
					switch k {
					case "message", "markdown", "user_id", "group_id", "title", "content", "text":
						hasKnown = true
					}
				}
			}
			if strings.Contains(ct, "application/x-www-form-urlencoded") || hasKnown {
				return res
			}
			res = map[string]any{}
		}
	}

	if strings.HasPrefix(ct, "text/plain") || (trimmed[0] != '{' && len(trimmed) > 0) {
		log.Printf("[parseBody] fallback raw body as message, ct=%q len=%d", ct, len(trimmed))
		res["message"] = string(trimmed)
	}
	return res
}

func trimText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "(empty message)"
	}
	runes := []rune(s)
	if len(runes) > 1800 {
		return string(runes[:1790]) + "\n...(truncated)"
	}
	return s
}

func strField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	s := fmt.Sprint(v)
	if s == "<nil>" {
		return ""
	}
	return s
}

func dispatchSend(w http.ResponseWriter, r *http.Request, body map[string]any, targetType, openid string) {
	if md := strField(body, "markdown"); strings.TrimSpace(md) != "" {
		payload := map[string]any{"msg_type": 2, "markdown": map[string]any{"content": trimText(md)}}
		if kb, ok := body["keyboard"]; ok && kb != nil {
			payload["keyboard"] = kb
		}
		res, err := sendQQPayload(targetType, openid, payload)
		if err != nil {
			log.Printf("[send/%s/md] err: %v", targetType, err)
			writeFail(w, http.StatusInternalServerError, 1500, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "retcode": 0, "data": map[string]any{"message_id": res["id"]}})
		return
	}

	msgRaw, exists := body["message"]
	if !exists || strings.TrimSpace(fmt.Sprint(msgRaw)) == "" {
		if qm := r.URL.Query().Get("message"); strings.TrimSpace(qm) != "" {
			msgRaw = qm
		} else {
			title := strings.TrimSpace(strField(body, "title"))
			content := strings.TrimSpace(strField(body, "content"))
			if content == "" {
				content = strings.TrimSpace(strField(body, "text"))
			}
			switch {
			case title != "" && content != "":
				msgRaw = title + "\n" + content
			case content != "":
				msgRaw = content
			case title != "":
				msgRaw = title
			}
		}
	}
	text, imgURL, imgB64 := extractSegments(msgRaw)
	var res map[string]any
	var err error
	if imgURL != "" || imgB64 != "" {
		res, err = sendQQMedia(targetType, openid, 1, imgURL, imgB64, text)
	} else {
		res, err = sendQQPayload(targetType, openid, map[string]any{"msg_type": 0, "content": trimText(text)})
	}
	if err != nil {
		log.Printf("[send/%s] err: %v", targetType, err)
		writeFail(w, http.StatusInternalServerError, 1500, err.Error())
		return
	}
	log.Printf("[send/%s] ok openid=%s... msg_id=%v", targetType, openid[:8], res["id"])
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "retcode": 0, "data": map[string]any{"message_id": res["id"]}})
}

func handler(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	if path == "" {
		path = "/"
	}

	if path == "/health" {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
		return
	}
	if code, rc, msg := checkAuth(r); code != 0 {
		writeFail(w, code, rc, msg)
		return
	}

	switch path {
	case "/get_status", "/get_login_info":
		uid, _ := strconv.ParseInt(cfg.AppID, 10, 64)
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"retcode": 0,
			"data": map[string]any{
				"online":   true,
				"good":     true,
				"user_id":  uid,
				"nickname": getBotNickname(),
			},
		})

	case "/get_version_info":
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"retcode": 0,
			"data": map[string]any{
				"app_name":         "qqbot-go",
				"app_version":      "1.2.1",
				"protocol_version": "v11",
			},
		})

	case "/can_send_image", "/can_send_record":
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"retcode": 0,
			"data":    map[string]any{"yes": true},
		})

	case "/get_friend_list":
		friends := make([]map[string]any, 0, len(cfg.UserMap))
		for k, openid := range cfg.UserMap {
			uid, _ := strconv.ParseInt(k, 10, 64)
			friends = append(friends, map[string]any{
				"user_id":  uid,
				"nickname": k,
				"remark":   openid,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "retcode": 0, "data": friends})

	case "/get_group_list":
		groups := make([]map[string]any, 0, len(cfg.GroupMap))
		for k, openid := range cfg.GroupMap {
			gid, _ := strconv.ParseInt(k, 10, 64)
			groups = append(groups, map[string]any{
				"group_id":   gid,
				"group_name": openid,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "retcode": 0, "data": groups})

	case "/send_private_msg":
		body := parseBody(r)
		userID := body["user_id"]
		if userID == nil || fmt.Sprint(userID) == "" {
			userID = r.URL.Query().Get("user_id")
		}
		openid, err := resolveUserOpenID(userID)
		if err != nil {
			writeFail(w, http.StatusBadRequest, 1400, err.Error())
			return
		}
		dispatchSend(w, r, body, "users", openid)

	case "/send_group_msg":
		body := parseBody(r)
		groupID := body["group_id"]
		if groupID == nil || fmt.Sprint(groupID) == "" {
			groupID = r.URL.Query().Get("group_id")
		}
		openid, err := resolveGroupOpenID(groupID)
		if err != nil {
			writeFail(w, http.StatusBadRequest, 1400, err.Error())
			return
		}
		dispatchSend(w, r, body, "groups", openid)

	case "/send_msg":
		body := parseBody(r)
		msgType := strField(body, "message_type")
		if msgType == "" {
			msgType = r.URL.Query().Get("message_type")
		}
		groupID := body["group_id"]
		if groupID == nil || fmt.Sprint(groupID) == "" {
			groupID = r.URL.Query().Get("group_id")
		}
		if msgType == "group" || (msgType == "" && stringifyID(groupID) != "") {
			openid, err := resolveGroupOpenID(groupID)
			if err != nil {
				writeFail(w, http.StatusBadRequest, 1400, err.Error())
				return
			}
			dispatchSend(w, r, body, "groups", openid)
			return
		}
		userID := body["user_id"]
		if userID == nil || fmt.Sprint(userID) == "" {
			userID = r.URL.Query().Get("user_id")
		}
		openid, err := resolveUserOpenID(userID)
		if err != nil {
			writeFail(w, http.StatusBadRequest, 1400, err.Error())
			return
		}
		dispatchSend(w, r, body, "users", openid)

	case "/delete_msg":
		body := parseBody(r)
		msgID := strField(body, "message_id")
		if msgID == "" {
			msgID = r.URL.Query().Get("message_id")
		}
		if msgID == "" {
			writeFail(w, http.StatusBadRequest, 1400, "message_id is required")
			return
		}
		targetType := "users"
		openid := ""
		if ref, ok := msgHistory.Get(msgID); ok {
			targetType = ref.TargetType
			openid = ref.OpenID
		} else {
			if g := stringifyID(body["group_id"]); g != "" {
				var err error
				targetType = "groups"
				openid, err = resolveGroupOpenID(g)
				if err != nil {
					writeFail(w, http.StatusBadRequest, 1400, err.Error())
					return
				}
			} else {
				var err error
				openid, err = resolveUserOpenID(body["user_id"])
				if err != nil {
					writeFail(w, http.StatusBadRequest, 1400, err.Error())
					return
				}
			}
		}
		delURL := fmt.Sprintf("https://api.sgroup.qq.com/v2/%s/%s/messages/%s", targetType, openid, msgID)
		if _, err := callQQAPI(http.MethodDelete, delURL, nil); err != nil {
			log.Printf("[delete_msg] err: %v", err)
			writeFail(w, http.StatusInternalServerError, 1500, err.Error())
			return
		}
		log.Printf("[delete_msg] ok target=%s msg_id=%s", targetType, msgID)
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "retcode": 0, "data": nil})

	case "/send_image", "/send_media":
		body := parseBody(r)
		targetType := "users"
		var openid string
		var err error
		if g := stringifyID(body["group_id"]); g != "" {
			targetType = "groups"
			openid, err = resolveGroupOpenID(g)
		} else {
			userID := body["user_id"]
			if userID == nil || fmt.Sprint(userID) == "" {
				userID = r.URL.Query().Get("user_id")
			}
			openid, err = resolveUserOpenID(userID)
		}
		if err != nil {
			writeFail(w, http.StatusBadRequest, 1400, err.Error())
			return
		}
		fileType := 1
		if ft, ok := body["file_type"].(float64); ok && int(ft) > 0 {
			fileType = int(ft)
		}
		res, err := sendQQMedia(targetType, openid, fileType, strField(body, "url"), strField(body, "file_data"), strField(body, "content"))
		if err != nil {
			log.Printf("[%s] err: %v", path, err)
			writeFail(w, http.StatusInternalServerError, 1500, err.Error())
			return
		}
		log.Printf("[%s] ok target=%s file_type=%d msg_id=%v", path, targetType, fileType, res["id"])
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "retcode": 0, "data": map[string]any{"message_id": res["id"]}})

	case "/send_markdown":
		body := parseBody(r)
		targetType := "users"
		var openid string
		var err error
		if g := stringifyID(body["group_id"]); g != "" {
			targetType = "groups"
			openid, err = resolveGroupOpenID(g)
		} else {
			openid, err = resolveUserOpenID(body["user_id"])
		}
		if err != nil {
			writeFail(w, http.StatusBadRequest, 1400, err.Error())
			return
		}
		content := trimText(strField(body, "content"))
		payload := map[string]any{"msg_type": 2, "markdown": map[string]any{"content": content}}
		if kb, ok := body["keyboard"]; ok && kb != nil {
			payload["keyboard"] = kb
		}
		res, err := sendQQPayload(targetType, openid, payload)
		if err != nil {
			log.Printf("[send_markdown] err: %v", err)
			writeFail(w, http.StatusInternalServerError, 1500, err.Error())
			return
		}
		log.Printf("[send_markdown] ok target=%s msg_id=%v", targetType, res["id"])
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "retcode": 0, "data": map[string]any{"message_id": res["id"]}})

	case "/send_approval":
		body := parseBody(r)
		openid, err := resolveUserOpenID(body["user_id"])
		if err != nil {
			writeFail(w, http.StatusBadRequest, 1400, err.Error())
			return
		}
		title := strField(body, "title")
		if title == "" {
			title = "审批通知"
		}
		detail := strField(body, "content")
		approvalID := strField(body, "approval_id")
		if approvalID == "" {
			approvalID = strconv.FormatInt(time.Now().Unix(), 10)
		}
		md := fmt.Sprintf("### %s\n%s", title, detail)
		payload := map[string]any{
			"msg_type": 2,
			"markdown": map[string]any{"content": trimText(md)},
			"keyboard": map[string]any{
				"content": map[string]any{
					"rows": []map[string]any{
						{
							"buttons": []map[string]any{
								{
									"id":          "approve",
									"render_data": map[string]any{"label": "同意", "visited_label": "已同意", "style": 1},
									"action":      map[string]any{"type": 1, "permission": map[string]any{"type": 2}, "data": "approve:" + approvalID},
								},
								{
									"id":          "reject",
									"render_data": map[string]any{"label": "拒绝", "visited_label": "已拒绝", "style": 0},
									"action":      map[string]any{"type": 1, "permission": map[string]any{"type": 2}, "data": "reject:" + approvalID},
								},
							},
						},
					},
				},
			},
		}
		res, err := sendQQPayload("users", openid, payload)
		if err != nil {
			log.Printf("[send_approval] err: %v", err)
			writeFail(w, http.StatusInternalServerError, 1500, err.Error())
			return
		}
		log.Printf("[send_approval] ok approval_id=%s msg_id=%v", approvalID, res["id"])
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "retcode": 0, "data": map[string]any{"message_id": res["id"]}})

	default:
		writeFail(w, http.StatusNotFound, 1404, "unsupported action: " + path)
	}
}

func main() {
	cfg = loadConfig()
	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           http.HandlerFunc(handler),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("qqbot-go v1.2.0 listening on 0.0.0.0:%s", cfg.Port)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
