package store

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/omriariav/whts-cli/internal/e2e"
	"github.com/omriariav/whts-cli/internal/fixture"
)

func readFixture(t *testing.T, spec fixture.Spec, fn func(*Store)) {
	t.Helper()
	f := fixture.Build(t, spec)
	tempRoot(t)
	before := e2e.Record(t, f.Dir)
	err := With(t.Context(), f.Dir, func(s *Store) error { fn(s); return nil })
	e2e.AssertSame(t, f.Dir, before)
	if err != nil {
		t.Fatal(err)
	}
}

func chats(t *testing.T, s *Store, filter ChatFilter, truncated bool) []Chat {
	t.Helper()
	var list []Chat
	got, err := s.Chats(t.Context(), filter, func(c Chat) error { list = append(list, c); return nil })
	if err != nil || got != truncated {
		t.Fatalf("truncated=%v err=%v", got, err)
	}
	return list
}

func TestChats(t *testing.T) {
	spec := fixture.Standard()
	spec.Chats = append(spec.Chats, fixture.Chat{JID: "   "})
	readFixture(t, spec, func(s *Store) {
		all := chats(t, s, ChatFilter{}, false)
		if len(all) != len(spec.Chats) {
			t.Fatal("wrong chat count")
		}
		empty := all[len(all)-1]
		if empty.ID != "pk:"+strconv.Itoa(len(spec.Chats)) || empty.Kind != "other" || empty.MessageCount != 0 || empty.LastMessageAt != nil {
			t.Fatal("incorrect empty chat")
		}
		byKind := map[string][]string{}
		for i, c := range all {
			if i > 0 && c.LastMessageAt != nil && (all[i-1].LastMessageAt == nil || c.LastMessageAt.After(*all[i-1].LastMessageAt)) {
				t.Fatal("chats out of order")
			}
			byKind[c.Kind] = append(byKind[c.Kind], c.ID)
			switch c.ID {
			case fixture.JIDChannel:
				if c.Kind != "channel" {
					t.Fatal("channel kind")
				}
			case fixture.JIDLidChat:
				if !value(c.Phone, fixture.PhoneErin) {
					t.Fatal("LID phone")
				}
			case fixture.JIDNumber:
				if c.Name != nil || c.Phone == nil {
					t.Fatal("phone-like name")
				}
			case fixture.JIDAlice:
				if c.MessageCount != 11 || c.Name == nil || *c.Name != "Alice Example" {
					t.Fatal("incorrect chat stats")
				}
			case fixture.JIDStatus:
				if c.Kind != "broadcast" {
					t.Fatal("bad broadcast kind")
				}
			}
			matched, err := s.resolve(t.Context(), c.ID)
			if err != nil || s.chat(matched).ID != c.ID {
				t.Fatal("chat id does not round trip")
			}
		}
		for _, kind := range []string{"group", "direct", "channel", "broadcast", "other"} {
			ids := byKind[kind]
			got := chats(t, s, ChatFilter{Kind: kind, Max: 1}, len(ids) > 1)
			if len(ids) == 0 || len(got) != 1 || got[0].ID != ids[0] {
				t.Fatalf("%s filter", kind)
			}
		}
	})
}

func TestSelectorPrecedence(t *testing.T) {
	const phone = fixture.PhoneErin + "@s.whatsapp.net"
	spec := fixture.Standard()
	spec.Chats = append(spec.Chats, fixture.Chat{JID: fixture.JIDDaveLID}, fixture.Chat{JID: fixture.JIDGroup})
	readFixture(t, spec, func(s *Store) {
		for sel, want := range map[string]error{fixture.JIDGroup: ErrAmbiguous, "pk:no": ErrNotFound, "pk:999": ErrNotFound, "": ErrNotFound, "' OR 1=1": ErrNotFound} {
			if _, err := s.resolve(t.Context(), sel); !errors.Is(err, want) {
				t.Fatalf("got %v", err)
			}
		}
		for sel, want := range map[string]int64{"pk:4": 4, phone: 8, fixture.PhoneDave + "@s.whatsapp.net": int64(len(spec.Chats) - 1)} {
			c, err := s.resolve(t.Context(), sel)
			if err != nil || c.pk != want {
				t.Fatalf("pk %d, %v", c.pk, err)
			}
		}
	})
	spec.LIDRows[0].Phone = fixture.PhoneErin
	readFixture(t, spec, func(s *Store) {
		if _, err := s.resolve(t.Context(), phone); !errors.Is(err, ErrAmbiguous) {
			t.Fatal(err)
		}
	})
	spec.Chats = append(spec.Chats, fixture.Chat{JID: phone})
	readFixture(t, spec, func(s *Store) {
		c, err := s.resolve(t.Context(), phone)
		if err != nil || c.pk != int64(len(spec.Chats)) {
			t.Fatal("exact id must win")
		}
	})
}

func TestOptionalLID(t *testing.T) {
	for _, mode := range []fixture.LIDMode{fixture.LIDNone, fixture.LIDMalformed, fixture.LIDNoTable, fixture.LIDBadSchema} {
		spec := fixture.Standard()
		spec.LID = mode
		readFixture(t, spec, func(s *Store) {
			if s.phone(fixture.JIDLidChat) != nil {
				t.Fatal("unexpected mapping")
			}
			if _, err := s.resolve(t.Context(), fixture.JIDLidChat); err != nil {
				t.Fatal(err)
			}
		})
	}
	spec := fixture.Standard()
	spec.LIDRows = []fixture.LIDRow{
		{Phone: fixture.PhoneDave, Identifier: fixture.JIDDaveLID},
		{Phone: fixture.PhoneErin, Identifier: fixture.JIDDaveLID},
		{Phone: "junk", Identifier: fixture.JIDLidChat},
	}
	readFixture(t, spec, func(s *Store) {
		if s.phone(fixture.JIDDaveLID) != nil || len(s.phones) != 1 {
			t.Fatal("conflicting or junk mapping")
		}
	})
}

func TestChatStreamStops(t *testing.T) {
	readFixture(t, fixture.Standard(), func(s *Store) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		calls := 0
		_, err := s.Chats(ctx, ChatFilter{}, func(Chat) error { calls++; cancel(); return nil })
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	})
}
