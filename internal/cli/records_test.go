package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/omriariav/whts-cli/internal/output"
	"github.com/omriariav/whts-cli/internal/store"
)

func sp(s string) *string { return &s }
func ip(n int64) *int64   { return &n }

func tp(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return &t
}

// render writes records through the real writer and returns stdout.
func render(t *testing.T, f output.Format, recs ...any) string {
	t.Helper()
	var b bytes.Buffer
	w := output.NewWriter(&b, f, "test", time.UTC)
	for _, r := range recs {
		if err := w.Item(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(false); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// Field names, their order and null handling are the contract in
// docs/output.md. These lines must not change without a schema version.
func TestRecordJSONContract(t *testing.T) {
	cases := []struct {
		rec  any
		want string
	}{
		{chatRow{ID: "12025550100@s.whatsapp.net", Phone: sp("12025550100"), Name: sp("Alex Example"),
			Kind: "direct", LastMessageAt: tp("2026-11-30T18:04:11Z"), MessageCount: 42},
			`{"id":"12025550100@s.whatsapp.net","phone":"12025550100","name":"Alex Example","kind":"direct","last_message_at":"2026-11-30T18:04:11Z","message_count":42}`},
		{chatRow{ID: "pk:7", Kind: "other"},
			`{"id":"pk:7","phone":null,"name":null,"kind":"other","last_message_at":null,"message_count":0}`},
		{messageRow{ID: "1001", ChatID: "12025550101-1600000000@g.us", Time: tp("2026-11-29T07:15:00Z"),
			Sender: &store.Sender{ID: sp("90000000000001@lid"), Name: sp("Sam Sample")}, Type: "image",
			RawType: ip(1), Text: sp("look"), Attachment: &store.Attachment{Kind: "image", Status: "pending",
				FileName: sp("photo.jpg"), MIMEType: sp("image/jpeg"), SizeBytes: ip(2048)}},
			`{"id":"1001","chat_id":"12025550101-1600000000@g.us","time":"2026-11-29T07:15:00Z","from_me":false,` +
				`"sender":{"id":"90000000000001@lid","phone":null,"name":"Sam Sample"},"type":"image","raw_type":1,"text":"look",` +
				`"attachment":{"kind":"image","status":"pending","file_name":"photo.jpg","mime_type":"image/jpeg","size_bytes":2048,"title":null}}`},
		{messageRow{ID: "1002", ChatID: "pk:7", FromMe: true, Type: "system"},
			`{"id":"1002","chat_id":"pk:7","time":null,"from_me":true,"sender":null,"type":"system","raw_type":null,"text":null,"attachment":null}`},
	}
	for _, c := range cases {
		got := strings.TrimSuffix(render(t, output.JSONL, c.rec), "\n")
		if got != c.want {
			t.Errorf("got  %s\nwant %s", got, c.want)
		}
	}
}

func TestChatText(t *testing.T) {
	got := render(t, output.Text,
		chatRow{ID: "12025550100@s.whatsapp.net", Name: sp("Alex Example"), Kind: "direct",
			LastMessageAt: tp("2026-11-30T18:04:11Z"), MessageCount: 42},
		chatRow{ID: "pk:7", Kind: "other"},
		chatRow{ID: "12025550101-1600000000@g.us", Name: sp("Book\x1b[2J Club\nnew line"), Kind: "group", MessageCount: 1280},
	)
	want := "" +
		"2026-11-30 18:04  direct     42      Alex Example  12025550100@s.whatsapp.net\n" +
		"-  other      0       -  pk:7\n" +
		"-  group      1280    Book\\x1b[2J Club\\nnew line  12025550101-1600000000@g.us\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestMessageText(t *testing.T) {
	got := render(t, output.Text,
		messageRow{Time: tp("2026-11-30T18:04:00Z"), Sender: &store.Sender{Name: sp("Alex Example")}, Type: "text",
			Text: sp("see you at 6\nbring the map")},
		messageRow{Time: tp("2026-11-30T18:05:00Z"), FromMe: true, Type: "image", Text: sp("the view"),
			Attachment: &store.Attachment{Kind: "image", Status: "pending", FileName: sp("photo.jpg")}},
		messageRow{Time: tp("2026-11-30T18:06:00Z"), Sender: &store.Sender{Phone: sp("12025550102")}, Type: "document",
			Attachment: &store.Attachment{Kind: "document", Status: "available", FileName: sp("plan.pdf")}},
		messageRow{Type: "system"},
		messageRow{Time: tp("2026-11-30T18:07:00Z"), Sender: &store.Sender{ID: sp("90000000000001@lid")}, Type: "unknown", RawType: ip(99)},
		messageRow{Time: tp("2026-11-30T18:08:00Z"), Sender: &store.Sender{Name: sp("שירה")}, Type: "text",
			Text: sp("שלום 👋 \u202eevil\x07")},
	)
	want := "" +
		"2026-11-30 18:04  Alex Example  see you at 6\n    bring the map\n" +
		"2026-11-30 18:05  me  [image photo.jpg, pending] the view\n" +
		"2026-11-30 18:06  12025550102  [document plan.pdf]\n" +
		"-  ?  [system]\n" +
		"2026-11-30 18:07  90000000000001@lid  [unknown type 99]\n" +
		"2026-11-30 18:08  שירה  שלום 👋 \\u202eevil\\x07\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRecordsAreValidJSONEnvelope(t *testing.T) {
	out := render(t, output.JSON, chatRow{ID: "pk:1", Kind: "other"}, chatRow{ID: "pk:2", Kind: "other"})
	var env struct {
		Items []chatRow `json:"items"`
		Count int       `json:"count"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || env.Count != 2 || env.Items[1].ID != "pk:2" {
		t.Fatalf("err %v env %+v\n%s", err, env, out)
	}
}
