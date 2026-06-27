package utils

import (
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGenSubdomain(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		s := GenSubdomain()
		if len(s) != 16 {
			t.Fatalf("GenSubdomain len = %d, want 16: %q", len(s), s)
		}
		// 首字符必须是字母（CHARS[10:] 区间）
		if s[0] >= '0' && s[0] <= '9' {
			t.Fatalf("GenSubdomain must start with a letter, got %q", s)
		}
		for _, c := range s {
			if !strings.ContainsRune(CHARS, c) {
				t.Fatalf("GenSubdomain has invalid char %q in %q", c, s)
			}
		}
		seen[s] = true
		// 连续调用使用相同 seed 时可能重复，这里加微小间隔降低碰撞
		time.Sleep(time.Microsecond)
	}
	// 不强求 100 个全不同，但至少应有较高的多样性
	if len(seen) < 50 {
		t.Fatalf("GenSubdomain diversity too low: %d distinct of 100", len(seen))
	}
}

func TestGetUUID(t *testing.T) {
	id := GetUUID()
	if len(id) != 32 {
		t.Fatalf("GetUUID len = %d, want 32: %q", len(id), id)
	}
	if strings.Contains(id, "-") {
		t.Fatalf("GetUUID should not contain dashes: %q", id)
	}
	if id == GetUUID() {
		t.Fatal("GetUUID returned duplicate ids")
	}
}

func TestReadOneLine(t *testing.T) {
	r := strings.NewReader("GET / HTTP/1.1\r\nHost: example.com\r\n\r\n")
	line, err := ReadOneLine(r)
	if err != nil {
		t.Fatalf("read line 1: %v", err)
	}
	if line != "GET / HTTP/1.1" {
		t.Fatalf("line 1 = %q", line)
	}
	line, err = ReadOneLine(r)
	if err != nil {
		t.Fatalf("read line 2: %v", err)
	}
	if line != "Host: example.com" {
		t.Fatalf("line 2 = %q", line)
	}
	// 空行（仅 \r\n）应返回空字符串
	line, err = ReadOneLine(r)
	if err != nil {
		t.Fatalf("read empty line: %v", err)
	}
	if line != "" {
		t.Fatalf("expected empty line, got %q", line)
	}
}

func TestReadOneLineEOF(t *testing.T) {
	r := strings.NewReader("no newline")
	if _, err := ReadOneLine(r); err == nil {
		t.Fatal("expected error on unterminated input, got nil")
	}
}

func TestParseHttpHeader(t *testing.T) {
	c, s := net.Pipe()
	defer c.Close()
	defer s.Close()

	go func() {
		c.Write([]byte("POST /submit HTTP/1.1\r\nHost: demo.example.com\r\nContent-Length: 0\r\n\r\n"))
	}()

	req, err := ParseHttpHeader(s)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if req.Method != "POST" {
		t.Errorf("method = %q, want POST", req.Method)
	}
	if req.Path != "/submit" {
		t.Errorf("path = %q, want /submit", req.Path)
	}
	if req.Version != "HTTP/1.1" {
		t.Errorf("version = %q, want HTTP/1.1", req.Version)
	}
	if req.Headers["Host"] != "demo.example.com" {
		t.Errorf("Host = %q", req.Headers["Host"])
	}
	if req.Headers["Content-Length"] != "0" {
		t.Errorf("Content-Length = %q", req.Headers["Content-Length"])
	}
	// RawBuffer 应保留原始请求行与头部，可直接转发
	if !strings.HasPrefix(string(req.RawBuffer), "POST /submit HTTP/1.1\r\n") {
		t.Errorf("RawBuffer prefix wrong: %q", string(req.RawBuffer))
	}
	if !strings.Contains(string(req.RawBuffer), "Host: demo.example.com\r\n") {
		t.Errorf("RawBuffer missing Host: %q", string(req.RawBuffer))
	}
}

func TestParseHttpHeaderInvalid(t *testing.T) {
	c, s := net.Pipe()
	defer c.Close()
	defer s.Close()

	go func() {
		// 请求行字段不足 3 段
		c.Write([]byte("BADREQUEST\r\n\r\n"))
	}()

	if _, err := ParseHttpHeader(s); err == nil {
		t.Fatal("expected error for malformed request line, got nil")
	}
}

func TestGetNowInt64String(t *testing.T) {
	s := GetNowInt64String()
	ms, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		t.Fatalf("GetNowInt64String not numeric: %q", s)
	}
	now := time.Now().UnixNano() / 1e6
	if diff := now - ms; diff < -1000 || diff > 1000 {
		t.Fatalf("timestamp drift too large: got %d, now %d", ms, now)
	}
}

func TestGetNowInt64Bytes(t *testing.T) {
	b := GetNowInt64Bytes()
	if _, err := strconv.ParseInt(string(b), 10, 64); err != nil {
		t.Fatalf("GetNowInt64Bytes not numeric: %q", string(b))
	}
}
