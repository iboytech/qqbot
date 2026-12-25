package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseBody(t *testing.T) {
	t.Run("valid json", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/send_private_msg", strings.NewReader(`{"user_id": 547142436, "message": "hello\nworld"}`))
		req.Header.Set("Content-Type", "application/json")
		got := parseBody(req)
		if got["user_id"] != float64(547142436) && strField(got, "user_id") != "547142436" {
			t.Fatalf("unexpected user_id: %v", got["user_id"])
		}
		if strField(got, "message") != "hello\nworld" {
			t.Fatalf("unexpected message: %q", strField(got, "message"))
		}
	})

	t.Run("malformed json with raw newlines from template webhook", func(t *testing.T) {
		raw := "{\"user_id\": 547142436, \"message\": \"系统资源告警\nCPU 使用率 91.0% (阈值 80%)\n时间: 03:13\"}"
		req := httptest.NewRequest("POST", "/send_private_msg", strings.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		got := parseBody(req)
		if got["user_id"] != float64(547142436) && strField(got, "user_id") != "547142436" {
			t.Fatalf("unexpected user_id: %v", got["user_id"])
		}
		want := "系统资源告警\nCPU 使用率 91.0% (阈值 80%)\n时间: 03:13"
		if strField(got, "message") != want {
			t.Fatalf("got %q, want %q", strField(got, "message"), want)
		}
	})

	t.Run("malformed json with unescaped quotes and newlines", func(t *testing.T) {
		raw := "{\"user_id\": 547142436, \"message\": \"告警\n包含 \"双引号\" 的内容\"}"
		req := httptest.NewRequest("POST", "/send_private_msg", strings.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		got := parseBody(req)
		if got["user_id"] != float64(547142436) && strField(got, "user_id") != "547142436" {
			t.Fatalf("unexpected user_id: %v", got["user_id"])
		}
		if !strings.Contains(strField(got, "message"), `包含 "双引号" 的内容`) {
			t.Fatalf("unexpected message: %q", strField(got, "message"))
		}
	})

	t.Run("form urlencoded body", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/send_private_msg", strings.NewReader("user_id=547142436&message=line1%0Aline2"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		got := parseBody(req)
		if got["user_id"] != float64(547142436) && strField(got, "user_id") != "547142436" || strField(got, "message") != "line1\nline2" {
			t.Fatalf("unexpected form parse: %+v", got)
		}
	})

	t.Run("plain text fallback", func(t *testing.T) {
		req := httptest.NewRequest("POST", "/send_private_msg", strings.NewReader("CPU alert 91%"))
		req.Header.Set("Content-Type", "text/plain")
		got := parseBody(req)
		if strField(got, "message") != "CPU alert 91%" {
			t.Fatalf("unexpected plain text parse: %+v", got)
		}
	})
}
