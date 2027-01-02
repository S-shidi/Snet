package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/S-shidi/snet/shared/protocol"
)

func TestParseAIStreamTextAndToolCalls(t *testing.T) {
	stream := strings.Join([]string{
		": keepalive",
		"",
		`data: {"choices":[{"delta":{"content":"你"}}]}`,
		`data: {"choices":[{"delta":{"content":"好"},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_2","type":"function","function":{"name":"ask_user","arguments":"{\"question\":"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"\"继续吗？\"}"}}]}}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"run_command","arguments":"{\"command\":\"ls\"}"}}]}}]}`,
		"data: [DONE]",
		"",
	}, "\n")
	var deltas strings.Builder
	reply, err := parseAIStream(strings.NewReader(stream), func(delta string) { deltas.WriteString(delta) })
	if err != nil {
		t.Fatal(err)
	}
	if reply.Content != "你好" || deltas.String() != "你好" || !reply.Streamed {
		t.Fatalf("reply content=%q deltas=%q streamed=%v", reply.Content, deltas.String(), reply.Streamed)
	}
	if len(reply.ToolCalls) != 2 {
		t.Fatalf("tool calls = %+v", reply.ToolCalls)
	}
	if reply.ToolCalls[0].ID != "call_1" || reply.ToolCalls[0].Function.Name != "run_command" || reply.ToolCalls[0].Function.Arguments != `{"command":"ls"}` {
		t.Fatalf("tool call 0 = %+v", reply.ToolCalls[0])
	}
	if reply.ToolCalls[1].ID != "call_2" || reply.ToolCalls[1].Function.Name != "ask_user" || reply.ToolCalls[1].Function.Arguments != `{"question":"继续吗？"}` {
		t.Fatalf("tool call 1 = %+v", reply.ToolCalls[1])
	}
}

func TestParseAIStreamError(t *testing.T) {
	_, err := parseAIStream(strings.NewReader(`data: {"error":{"message":"rate limited"}}`), nil)
	if err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("err = %v", err)
	}
}

func TestSSHAIStreamingEvents(t *testing.T) {
	requests := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] != true {
			t.Errorf("stream field = %v", body["stream"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"你\"}}]}\n\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"好\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer model.Close()
	d := NewDaemonAt(&Config{
		WireguardPort: protocol.DefaultWGPort,
		SSHAI:         SSHAIConfig{BaseURL: model.URL, Model: "m", ApprovalMode: "smart"},
	}, "")
	defer d.Close()
	s := newSSHSession(d.sshSessions, "N1", "NODE1", "target", "10.0.0.2", "linux", 2222)
	s.id = "ssh_test_ai_stream"
	s.status = "connected"
	s.ai = newSSHAISession(d, s)
	d.sshSessions.add(s)
	if err := s.ai.sendMessage("hi"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	var after int64
	var deltas strings.Builder
	final := ""
	for time.Now().Before(deadline) && final == "" {
		events, _ := d.SSHSessionEvents(context.Background(), s.id, after, 1)
		for _, ev := range events {
			if ev.Seq > after {
				after = ev.Seq
			}
			if ev.Type == "ai_message_delta" {
				deltas.WriteString(ev.Data)
			}
			if ev.Type == "ai_message" {
				final = ev.Data
			}
		}
	}
	if final != "你好" || deltas.String() != "你好" {
		t.Fatalf("final=%q deltas=%q requests=%d", final, deltas.String(), requests)
	}
}

func TestSSHAIStreamingFallbackToJSON(t *testing.T) {
	streamAttempts := 0
	jsonAttempts := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["stream"] == true {
			streamAttempts++
			http.Error(w, "stream is not supported", http.StatusBadRequest)
			return
		}
		jsonAttempts++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "fallback"}}},
		})
	}))
	defer model.Close()
	d := NewDaemonAt(&Config{
		WireguardPort: protocol.DefaultWGPort,
		SSHAI:         SSHAIConfig{BaseURL: model.URL, Model: "m", ApprovalMode: "smart"},
	}, "")
	defer d.Close()
	s := newSSHSession(d.sshSessions, "N1", "NODE1", "target", "10.0.0.2", "linux", 2222)
	s.id = "ssh_test_ai_stream_fallback"
	s.status = "connected"
	s.ai = newSSHAISession(d, s)
	d.sshSessions.add(s)
	if err := s.ai.sendMessage("hi"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	var after int64
	final := ""
	for time.Now().Before(deadline) && final == "" {
		events, _ := d.SSHSessionEvents(context.Background(), s.id, after, 1)
		for _, ev := range events {
			if ev.Seq > after {
				after = ev.Seq
			}
			if ev.Type == "ai_message" {
				final = ev.Data
			}
		}
	}
	if final != "fallback" || streamAttempts != 1 || jsonAttempts != 1 {
		t.Fatalf("final=%q stream=%d json=%d", final, streamAttempts, jsonAttempts)
	}
}
