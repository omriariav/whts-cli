package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/omriariav/whts-cli/internal/fixture"
)

func messages(t *testing.T, s *Store, sel string, f MessageFilter, wantTruncated bool) []Message {
	t.Helper()
	var list []Message
	got, err := s.Messages(t.Context(), sel, f, func(m Message) error { list = append(list, m); return nil })
	if err != nil || got != wantTruncated {
		t.Fatalf("truncated=%v err=%v", got, err)
	}
	return list
}

func value[T comparable](p *T, want T) bool { return p != nil && *p == want }

func TestMessages(t *testing.T) {
	spec := fixture.Standard()
	spec.WAL = fixture.WALUncheckpointed
	readFixture(t, spec, func(s *Store) {
		ms := messages(t, s, fixture.JIDAlice, MessageFilter{}, false)
		if len(ms) != 11 || ms[0].ID != "8" || ms[0].Time != nil || !value(ms[10].Text, fixture.WALOnlyText) {
			t.Fatal("message order or WAL row")
		}
		want := []string{"text", "text", "text", "image", "image", "deleted", "system", "unknown", "text", "contact", "text"}
		for i, m := range ms {
			if m.ChatID != fixture.JIDAlice || m.Type != want[i] || m.FromMe != (m.Sender == nil) {
				t.Fatalf("unexpected record %d", i)
			}
			if !m.FromMe && (!value(m.Sender.ID, fixture.JIDAlice) || !value(m.Sender.Name, "Alice Example") || !value(m.Sender.Phone, "12125550101")) {
				t.Fatal("direct sender")
			}
		}
		if ms[6].Text != nil || !value(ms[7].RawType, int64(999)) || ms[7].Text == nil || ms[8].Text != nil {
			t.Fatal("system, unknown or null text")
		}
		if a := ms[3].Attachment; a == nil || a.Kind != "image" || !value(a.SizeBytes, int64(31)) || !value(a.FileName, "photo-one.jpg") || a.StoredPath == "" {
			t.Fatal("image metadata")
		}
		if a := ms[9].Attachment; a == nil || a.MIMEType != nil || a.FileName != nil || a.Kind != "other" {
			t.Fatal("contact card became a MIME type")
		}
		lid := messages(t, s, fixture.PhoneErin+"@s.whatsapp.net", MessageFilter{}, false)
		if len(lid) != 1 || lid[0].ChatID != fixture.JIDLidChat || lid[0].Sender == nil || !value(lid[0].Sender.Phone, fixture.PhoneErin) {
			t.Fatal("incoming LID sender")
		}

		group := messages(t, s, fixture.JIDGroup, MessageFilter{}, false)
		if len(group) != 5 || group[3].Sender != nil {
			t.Fatal("group sender count")
		}
		for _, i := range []int{0, 1, 2, 4} {
			if group[i].Sender == nil {
				t.Fatalf("missing sender %d", i)
			}
		}
		if !value(group[0].Sender.Name, "Carol Example") || !value(group[1].Sender.ID, fixture.JIDDaveLID) || !value(group[1].Sender.Phone, fixture.PhoneDave) ||
			!value(group[2].Sender.Name, "Ghost Pushname") || group[2].Sender.Phone != nil || !value(group[4].Sender.ID, fixture.JIDUnmappedID) {
			t.Fatal("group sender resolution")
		}

		texts := messages(t, s, fixture.JIDTexts, MessageFilter{}, false)
		for i, m := range texts {
			if !value(m.Text, *spec.Chats[5].Messages[i].Text) {
				t.Fatalf("text changed at %d", i)
			}
		}
	})
}

func TestFractionalOrderAndRange(t *testing.T) {
	a, b := fixture.At(100*time.Millisecond), fixture.At(900*time.Millisecond)
	spec := fixture.Spec{Chats: []fixture.Chat{
		{JID: fixture.JIDAlice, Messages: []fixture.Message{{Date: b}, {Date: a}, {Date: nil}, {Date: a}, {Date: nil}}},
		{JID: fixture.JIDNumber, Messages: []fixture.Message{{Date: fixture.At(950 * time.Millisecond)}}},
	}}
	readFixture(t, spec, func(s *Store) {
		c := chats(t, s, ChatFilter{}, false)
		if c[0].ID != fixture.JIDNumber || !value(c[0].LastMessageAt, *fixture.At(0)) {
			t.Fatal("chat sorting or display precision")
		}
		for _, tc := range []struct {
			filter    MessageFilter
			truncated bool
			ids       []string
		}{
			{MessageFilter{}, false, []string{"3", "5", "2", "4", "1"}},
			{MessageFilter{Max: 4}, true, []string{"5", "2", "4", "1"}},
			{MessageFilter{Max: 2}, true, []string{"4", "1"}},
			{MessageFilter{Max: 5}, false, []string{"3", "5", "2", "4", "1"}},
			{MessageFilter{Since: a, Until: b, Max: 1}, true, []string{"4"}},
			{MessageFilter{Until: b}, false, []string{"2", "4"}},
			{MessageFilter{Since: b}, false, []string{"1"}},
			{MessageFilter{Since: a, Until: a}, false, nil},
		} {
			var ids []string
			for _, m := range messages(t, s, fixture.JIDAlice, tc.filter, tc.truncated) {
				ids = append(ids, m.ID)
				if m.Time != nil && !value(m.Time, *fixture.At(0)) {
					t.Fatal("fraction leaked into output")
				}
			}
			if !slices.Equal(ids, tc.ids) {
				t.Fatalf("got %v want %v", ids, tc.ids)
			}
		}
	})
}

func TestNamePriority(t *testing.T) {
	spec := fixture.Standard()
	group := &spec.Chats[3]
	group.Members[1].Name = "+1 (212) 555-0105"
	spec.Chats = append(spec.Chats, fixture.Chat{JID: fixture.JIDCarol, Name: "Saved Carol"}, fixture.Chat{JID: fixture.JIDDaveLID, Name: "Saved Dave"})
	spec.PushNames = append(spec.PushNames, fixture.PushName{JID: fixture.JIDDaveLID, Name: "Push Dave"})
	readFixture(t, spec, func(s *Store) {
		ms := messages(t, s, fixture.JIDGroup, MessageFilter{}, false)
		for i, want := range []string{"Carol Example", "Saved Dave", "Ghost Pushname"} {
			if ms[i].Sender == nil || !value(ms[i].Sender.Name, want) {
				t.Fatalf("wrong name at %d", i)
			}
		}
	})
}

func TestResidueAndAttachment(t *testing.T) {
	const mixed = "hello " + fixture.JIDAlice
	const stored = "private-folder/subfolder/report.pdf"
	spec := fixture.Spec{Chats: []fixture.Chat{{JID: fixture.JIDAlice, Messages: []fixture.Message{
		{Text: fixture.Ptr(fixture.JIDAlice + ", \n" + fixture.JIDGroup)},
		{Text: fixture.Ptr(mixed)},
		{Type: fixture.TypeDocument, Media: &fixture.Media{Path: fixture.Ptr(stored), VCard: "APPLICATION/PDF", Title: "Quarterly report", Size: 123}},
	}}}}
	readFixture(t, spec, func(s *Store) {
		ms := messages(t, s, fixture.JIDAlice, MessageFilter{}, false)
		if ms[0].Type != "system" || ms[0].Text != nil || !value(ms[1].Text, mixed) {
			t.Fatal("JID residue detection")
		}
		a := ms[2].Attachment
		if a == nil || a.Kind != "document" || !value(a.MIMEType, "application/pdf") || !value(a.Title, "Quarterly report") || !value(a.FileName, "report.pdf") || a.StoredPath != stored {
			t.Fatal("document metadata")
		}
		b, err := json.Marshal(ms)
		if err != nil || strings.Contains(string(b), "private-folder") || strings.Contains(string(b), "StoredPath") {
			t.Fatal("private path in JSON")
		}
	})
}

func TestEachOptionalOmission(t *testing.T) {
	check := func(t *testing.T, spec fixture.Spec) {
		readFixture(t, spec, func(s *Store) {
			for i, chat := range spec.Chats {
				// Includes blank and duplicate JIDs.
				ms := messages(t, s, "pk:"+strconv.Itoa(i+1), MessageFilter{}, false)
				if len(ms) != len(chat.Messages) {
					t.Fatal("lost or duplicated rows")
				}
				for _, m := range ms {
					if !s.schema.has("ZWAMESSAGE", "ZMESSAGETYPE") && m.RawType != nil {
						t.Fatal("invented raw type")
					}
					if (!s.schema.has("ZWAMEDIAITEM", "Z_PK") || !s.schema.has("ZWAMESSAGE", "ZMEDIAITEM")) && m.Attachment != nil {
						t.Fatal("spurious attachment")
					}
				}
			}
		})
	}
	for _, table := range chatSchema {
		if len(table.required) == 0 {
			t.Run(table.name, func(t *testing.T) { check(t, fixture.Standard().WithoutTable(table.name)) })
		}
		for _, col := range table.optional {
			t.Run(table.name+"."+col, func(t *testing.T) { check(t, fixture.Standard().WithoutColumn(table.name, col)) })
		}
	}
}

func TestMessageStreamStops(t *testing.T) {
	f := fixture.Build(t, fixture.Standard())
	tempRoot(t)
	for _, cancelStream := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		err := With(ctx, f.Dir, func(s *Store) error {
			_, err := s.Messages(ctx, fixture.JIDAlice, MessageFilter{}, func(Message) error {
				calls++
				if cancelStream {
					cancel()
					return nil
				}
				return syscall.EPIPE
			})
			return err
		})
		cancel()
		var want error = syscall.EPIPE
		if cancelStream {
			want = context.Canceled
		}
		if !errors.Is(err, want) || calls != 1 {
			t.Fatalf("calls %d, err %v", calls, err)
		}
	}
}

func TestMissingRequired(t *testing.T) {
	f := fixture.Build(t, fixture.Standard().WithoutColumn(fixture.TChat, "ZCONTACTJID"))
	tempRoot(t)
	err := With(t.Context(), f.Dir, func(*Store) error { t.Fatal("unusable schema accepted"); return nil })
	if !errors.Is(err, ErrSchema) {
		t.Fatal(err)
	}
}

func TestCaptions(t *testing.T) {
	spec := fixture.Spec{Chats: []fixture.Chat{{JID: fixture.JIDAlice}}}
	for _, kind := range []int{fixture.TypeImage, fixture.TypeVideo, 11, fixture.TypeDocument} {
		for _, text := range []*string{nil, fixture.Ptr("body")} {
			c := &spec.Chats[0]
			c.Messages = append(c.Messages, fixture.Message{Type: kind, Text: text, Media: &fixture.Media{Title: "title"}})
		}
	}
	readFixture(t, spec, func(s *Store) {
		ms := messages(t, s, fixture.JIDAlice, MessageFilter{}, false)
		for i, m := range ms {
			if m.Attachment == nil {
				t.Fatal("missing attachment")
			}
			switch {
			case i%2 == 1:
				if !value(m.Text, "body") || !value(m.Attachment.Title, "title") {
					t.Fatal("lost one of two fields")
				}
			case m.Type == "document":
				if m.Text != nil || !value(m.Attachment.Title, "title") {
					t.Fatal("document title lost")
				}
			default:
				if !value(m.Text, "title") || m.Attachment.Title != nil {
					t.Fatalf("missing %s caption", m.Type)
				}
			}
		}
	})
}

func TestJIDShape(t *testing.T) {
	for _, text := range []string{"lunch@bot", "alice@status", "user@lid", "123-abc@g.us", "12:3x@lid", "123@example.org", "status@broadcast and more"} {
		if jidOnly(text) {
			t.Errorf("suppressed typed text %q", text)
		}
	}
	for _, text := range []string{"status@broadcast", "12125550101-1600000000:7@g.us", "123:4@lid, 567@bot", "1@status"} {
		if !jidOnly(text) {
			t.Errorf("missed residue %q", text)
		}
	}
}

func TestMIMEFallback(t *testing.T) {
	spec := fixture.Spec{Chats: []fixture.Chat{{JID: fixture.JIDAlice}}}
	for _, mime := range []string{"IMAGE/JPEG", "video/mp4", "audio/ogg", "application/pdf", "junk"} {
		c := &spec.Chats[0]
		c.Messages = append(c.Messages, fixture.Message{Type: fixture.TypeUnknown, Text: fixture.Ptr("body"), Media: &fixture.Media{VCard: mime}})
	}
	for _, sc := range []fixture.Spec{spec, spec.WithoutColumn(fixture.TMessage, "ZMESSAGETYPE")} {
		readFixture(t, sc, func(s *Store) {
			ms := messages(t, s, fixture.JIDAlice, MessageFilter{}, false)
			for i, kind := range []string{"image", "video", "audio", "document", "other"} {
				if ms[i].Attachment == nil || ms[i].Attachment.Kind != kind {
					t.Errorf("wrong fallback for %s", kind)
				}
			}
		})
	}
}

func TestPrintableDateBounds(t *testing.T) {
	first := time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	before, last := first.Add(-time.Second/2), end.Add(-time.Second/2)
	msg := func(date *time.Time) fixture.Message {
		return fixture.Message{Date: date, Text: fixture.Ptr("edge")}
	}
	spec := fixture.Spec{Chats: []fixture.Chat{
		{JID: fixture.JIDAlice, Messages: []fixture.Message{msg(&end), msg(&last), msg(nil), msg(&first), msg(&before)}},
		{JID: fixture.JIDNumber, Messages: []fixture.Message{msg(&end)}},
		{JID: fixture.JIDGroup, Messages: []fixture.Message{msg(&first)}},
	}}
	readFixture(t, spec, func(s *Store) {
		cs := chats(t, s, ChatFilter{}, false)
		if len(cs) != 3 || cs[0].ID != fixture.JIDAlice || cs[0].MessageCount != 5 ||
			!value(cs[0].LastMessageAt, last.Truncate(time.Second)) || cs[1].ID != fixture.JIDGroup ||
			!value(cs[1].LastMessageAt, first) || cs[2].LastMessageAt != nil {
			t.Errorf("chat dates: %+v", cs)
		}
		for _, tc := range []struct {
			filter MessageFilter
			want   []string
		}{
			{MessageFilter{}, []string{"1", "3", "5", "4", "2"}},
			{MessageFilter{Max: 3}, []string{"5", "4", "2"}},
			{MessageFilter{Since: &first}, []string{"4", "2"}},
			{MessageFilter{Until: &last}, []string{"4"}},
			{MessageFilter{Since: &before, Until: fixture.Ptr(end.Add(time.Second))}, []string{"4", "2"}},
		} {
			f := tc.filter
			var got []string
			for _, m := range messages(t, s, fixture.JIDAlice, f, f.Max > 0) {
				got = append(got, m.ID)
				if (m.Time != nil) != (m.ID == "2" || m.ID == "4") {
					t.Errorf("id %s time %v", m.ID, m.Time)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("messages %+v: got %v, want %v", f, got, tc.want)
			}
			sf := SearchFilter{Chat: fixture.JIDAlice, Since: f.Since, Until: f.Until, Max: f.Max}
			want := slices.Clone(tc.want)
			slices.Reverse(want)
			if got := ids(search(t, s, "edge", sf, f.Max > 0)); !slices.Equal(got, want) {
				t.Errorf("search %+v: got %v, want %v", f, got, want)
			}
		}
	})
}
