package store

import (
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
	"github.com/omriariav/whts-cli/internal/media"
)

func TestMessageAttachmentStatus(t *testing.T) {
	readFixture(t, fixture.Standard(), func(s *Store) {
		alice := messages(t, s, fixture.JIDAlice, MessageFilter{}, false)
		if a := alice[3].Attachment; a == nil || a.Status != media.Available {
			t.Fatal("downloaded file")
		}
		if a := alice[4].Attachment; a == nil || a.Status != media.Missing {
			t.Fatal("stored path without a file")
		}
		if a := alice[9].Attachment; a == nil || a.Status != media.Pending {
			t.Fatal("no stored path")
		}

		statuses := map[string]int{}
		for _, m := range messages(t, s, fixture.JIDMallory, MessageFilter{}, false) {
			a := m.Attachment
			if a == nil {
				t.Fatal("attachment lost")
			}
			statuses[a.Status]++
			want := media.Refused
			switch a.StoredPath {
			case "":
				want = media.Pending
			case "Media/mallory-3b/dots..ok.jpg":
				want = media.Available
			}
			if a.Status != want {
				t.Errorf("message %s: got %s want %s", m.ID, a.Status, want)
			}
		}
		if statuses[media.Available] != 1 || statuses[media.Pending] != 2 || statuses[media.Refused] != 7 {
			t.Fatal(statuses)
		}
	})
}

func TestMessagePartialFile(t *testing.T) {
	spec := fixture.Spec{Chats: []fixture.Chat{{JID: fixture.JIDAlice, Messages: []fixture.Message{{Type: fixture.TypeDocument, Media: &fixture.Media{
		Path: fixture.Ptr("partial.pdf"), File: fixture.FileRegular, Size: 10, Content: []byte("part"),
	}}}}}}
	readFixture(t, spec, func(s *Store) {
		m := messages(t, s, fixture.JIDAlice, MessageFilter{}, false)[0]
		if m.Attachment == nil || m.Attachment.Status != media.Pending {
			t.Fatal("partial file must be pending")
		}
	})
}

func TestDeletedMessageHidesResidue(t *testing.T) {
	spec := fixture.Spec{Chats: []fixture.Chat{{JID: fixture.JIDAlice, Messages: []fixture.Message{
		{Type: fixture.TypeDeleted, Text: fixture.Ptr(fixture.JIDCarol), Media: &fixture.Media{Title: "stanza-marker"}},
		{Type: fixture.TypeDeleted, Text: fixture.Ptr("deleted body")},
	}}}}
	readFixture(t, spec, func(s *Store) {
		ms := messages(t, s, fixture.JIDAlice, MessageFilter{}, false)
		if len(ms) != 2 || ms[0].Attachment == nil || ms[0].Attachment.Title != nil {
			t.Fatal("deleted attachment exposed a title or lost its row")
		}
		for _, m := range ms {
			if m.Type != "deleted" || m.Text != nil || !value(m.RawType, int64(fixture.TypeDeleted)) {
				t.Fatal("deleted message was reclassified or exposed text")
			}
		}
	})
}

func TestAttachmentNameControls(t *testing.T) {
	cases := []struct {
		path, status, name string
	}{
		{"sub/nul\x00.jpg", media.Refused, ""},
		{"sub/line\nbreak.jpg", media.Available, ""},
		{"sub/escape\x1b.jpg", media.Available, ""},
		{"sub/delete\x7f.jpg", media.Available, ""},
		{"sub/control\u0085.jpg", media.Available, ""},
		{"folder\tname/שלום.jpg", media.Available, "שלום.jpg"},
	}
	chat := fixture.Chat{JID: fixture.JIDAlice}
	for _, tc := range cases {
		chat.Messages = append(chat.Messages, fixture.Message{Type: fixture.TypeImage, Media: &fixture.Media{
			Path: fixture.Ptr(tc.path), File: fixture.FileRegular,
		}})
	}
	readFixture(t, fixture.Spec{Chats: []fixture.Chat{chat}}, func(s *Store) {
		ms := messages(t, s, chat.JID, MessageFilter{}, false)
		if len(ms) != len(cases) {
			t.Fatal("attachment count changed")
		}
		for i, tc := range cases {
			a := ms[i].Attachment
			if a == nil || a.StoredPath != tc.path || a.Status != tc.status {
				t.Fatalf("case %d: path or status changed", i)
			}
			if tc.name == "" && a.FileName != nil || tc.name != "" && !value(a.FileName, tc.name) {
				t.Errorf("case %d: unexpected file_name", i)
			}
		}
	})
}
