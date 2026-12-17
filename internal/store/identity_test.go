package store

import (
	"errors"
	"testing"

	"github.com/omriariav/whts-cli/internal/fixture"
)

func TestSharedChatID(t *testing.T) {
	spec := fixture.Spec{Chats: []fixture.Chat{
		{JID: fixture.JIDAlice, Messages: []fixture.Message{{}}},
		{JID: " " + fixture.JIDAlice, Messages: []fixture.Message{{}}},
	}}
	readFixture(t, spec, func(s *Store) {
		if _, err := s.resolve(t.Context(), fixture.JIDAlice); !errors.Is(err, ErrAmbiguous) {
			t.Fatal("expected ambiguous JID")
		}
		all := chats(t, s, ChatFilter{}, false)
		if len(all) != 2 {
			t.Fatal("expected both chats")
		}
		for i, c := range all {
			if c.ID != []string{"pk:1", "pk:2"}[i] || c.Kind != "direct" || !value(c.Phone, "12125550101") {
				t.Fatal("duplicate JID lost its unique key or identity")
			}
			ms := messages(t, s, c.ID, MessageFilter{}, false)
			if len(ms) != 1 || ms[0].ChatID != c.ID || ms[0].Sender == nil || !value(ms[0].Sender.ID, fixture.JIDAlice) {
				t.Fatal("chat or sender ID did not round trip")
			}
		}
	})
}

func TestAlternateIdentityNames(t *testing.T) {
	const phone = fixture.PhoneDave + "@s.whatsapp.net"
	for _, tc := range []struct{ name, id, other string }{
		{"lid to phone", fixture.JIDDaveLID, phone},
		{"phone to lid", phone, fixture.JIDDaveLID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := fixture.Spec{LID: fixture.LIDPresent, LIDRows: []fixture.LIDRow{{Phone: fixture.PhoneDave, Identifier: fixture.JIDDaveLID}},
				Chats:     []fixture.Chat{{JID: fixture.JIDGroup, Messages: []fixture.Message{{Sender: tc.id}}}},
				PushNames: []fixture.PushName{{JID: tc.other, Name: "Alias push"}}}
			check := func(want string) {
				t.Helper()
				readFixture(t, spec, func(s *Store) {
					sender := messages(t, s, fixture.JIDGroup, MessageFilter{}, false)[0].Sender
					if sender == nil || !value(sender.ID, tc.id) || (want == "" && sender.Name != nil) || (want != "" && !value(sender.Name, want)) {
						t.Fatalf("bad name resolution, wanted %q", want)
					}
				})
			}
			check("Alias push")
			spec.PushNames = append(spec.PushNames, fixture.PushName{JID: tc.id, Name: "Exact push"})
			check("Exact push")
			spec.Chats = append(spec.Chats, fixture.Chat{JID: tc.other, Name: "Alias saved"})
			check("Alias saved")
			spec.Chats = append(spec.Chats, fixture.Chat{JID: tc.id, Name: "Exact saved"})
			check("Exact saved")
			spec.Chats = spec.Chats[:2]
			spec.PushNames = nil
			spec.LIDRows = append(spec.LIDRows, fixture.LIDRow{Phone: fixture.PhoneDave, Identifier: fixture.JIDLidChat})
			check("")
			spec.LIDRows[1] = fixture.LIDRow{Phone: fixture.PhoneErin, Identifier: fixture.JIDDaveLID}
			check("")
		})
	}
}

func TestSenderPhoneDomains(t *testing.T) {
	const lid, phone, legacy = fixture.JIDDaveLID, fixture.PhoneDave + "@s.whatsapp.net", fixture.PhoneDave + "@c.us"
	for _, tc := range []struct {
		test, saved, other, exact, push, otherPush, want string
	}{
		{test: "legacy saved", other: "Example", want: "Example"},
		{test: "same name", saved: "Example", other: "Example", want: "Example"},
		{test: "conflicting saved", saved: "One", other: "Two", push: "Fallback"},
		{test: "exact wins", saved: "One", other: "Two", exact: "Exact", want: "Exact"},
		{test: "legacy push", otherPush: "Example", want: "Example"},
		{test: "conflicting push", push: "One", otherPush: "Two"},
	} {
		t.Run(tc.test, func(t *testing.T) {
			spec := fixture.Spec{
				LID: fixture.LIDPresent, LIDRows: []fixture.LIDRow{{Phone: fixture.PhoneDave, Identifier: lid}},
				Chats: []fixture.Chat{
					{JID: fixture.JIDGroup, Messages: []fixture.Message{{Sender: lid, Text: fixture.Ptr("needle")}}},
					{JID: phone, Name: tc.saved}, {JID: legacy, Name: tc.other}, {JID: lid, Name: tc.exact},
				},
				PushNames: []fixture.PushName{{JID: phone, Name: tc.push}, {JID: legacy, Name: tc.otherPush}},
			}
			readFixture(t, spec, func(s *Store) {
				m := messages(t, s, fixture.JIDGroup, MessageFilter{}, false)[0]
				hit := search(t, s, "needle", SearchFilter{}, false)[0]
				for _, sender := range []*Sender{m.Sender, hit.Sender} {
					if sender == nil || !value(sender.ID, lid) || !value(sender.Phone, fixture.PhoneDave) ||
						(tc.want == "" && sender.Name != nil) || (tc.want != "" && !value(sender.Name, tc.want)) {
						t.Errorf("sender %+v, want name %q", sender, tc.want)
					}
				}
			})
		})
	}
}
