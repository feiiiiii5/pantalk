package upstream

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/pantalk/pantalk/internal/protocol"
)

type telegramReplyTransport func(*http.Request) (*http.Response, error)

func (send telegramReplyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return send(req)
}

func TestTelegramMarkdownRetriesOnlyRejectedMarkup(t *testing.T) {
	for _, tc := range []struct {
		name, format, description string
		status, sends             int
		wantErr                   bool
	}{
		{"markdown parse rejection", "md", "Bad Request: can't parse entities: Unsupported start tag", 400, 2, false},
		{"markdown accepted", "markdown", "", 200, 1, false},
		{"other bad request", "markdown", "Bad Request: chat not found", 400, 1, true},
		{"server failure", "markdown", "Bad Request: can't parse entities", 500, 1, true},
		{"explicit html", "html", "Bad Request: can't parse entities", 400, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent []tgSendMessageRequest
			var published []protocol.Event
			conn := &TelegramConnector{
				baseURL:  "https://telegram.invalid/botfixture",
				channels: make(map[string]struct{}),
				publish:  func(event protocol.Event) { published = append(published, event) },
				httpClient: &http.Client{Transport: telegramReplyTransport(func(req *http.Request) (*http.Response, error) {
					var payload tgSendMessageRequest
					if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
						return nil, err
					}
					sent = append(sent, payload)
					status := tc.status
					data := `{"ok":true,"result":{"message_id":11,"chat":{"id":5}}}`
					if len(sent) == 1 && status != http.StatusOK {
						raw, err := json.Marshal(map[string]any{
							"ok": false, "error_code": status, "description": tc.description,
						})
						if err != nil {
							return nil, err
						}
						data = string(raw)
					} else {
						status = http.StatusOK
					}
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(data))}, nil
				})},
			}
			ev, err := conn.Send(context.Background(), protocol.Request{
				Channel: "5", Thread: "7", Format: tc.format, Text: "**Hello** world",
			})
			if (err != nil) != tc.wantErr || len(sent) != tc.sends {
				t.Fatalf("Send: error=%v, sends=%d; want error=%v, sends=%d", err, len(sent), tc.wantErr, tc.sends)
			}
			if tc.wantErr {
				if len(published) != 0 {
					t.Fatalf("rejected send published %d events", len(published))
				}
				return
			}
			if len(published) != 1 || published[0].Text != ev.Text {
				t.Fatalf("published=%+v, returned=%+v", published, ev)
			}
			if tc.sends == 2 {
				if sent[0].ParseMode != "HTML" || sent[1].ParseMode != "" ||
					sent[1].Text != "Hello world" || ev.Text != sent[1].Text ||
					sent[1].ChatID != sent[0].ChatID || sent[1].ReplyToMessageID != sent[0].ReplyToMessageID {
					t.Fatalf("incorrect fallback payload: %+v", sent)
				}
			}
		})
	}
}
