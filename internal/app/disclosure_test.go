package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestDisclosureDefaultsToPrivateAndFailsClosed(t *testing.T) {
	if got := normalizeDisclosure(""); got != disclosurePrivate {
		t.Fatalf("empty tier = %q, want private", got)
	}
	if got := normalizeDisclosure("everyone"); got != disclosurePrivate {
		t.Fatalf("unknown tier = %q, want private", got)
	}
	if _, err := validDisclosure("everyone"); err == nil {
		t.Fatal("invalid tier accepted")
	}
	if got, err := validDisclosure(""); err != nil || got != disclosurePrivate {
		t.Fatalf("empty validDisclosure = %q, %v", got, err)
	}
}

func TestMemoryDisclosureRoundTrip(t *testing.T) {
	s, err := OpenStore(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	bot, err := s.CreateBot("bot", "instructions", "model")
	if err != nil {
		t.Fatal(err)
	}
	conv := bot.DMConversationID

	plain, err := s.AddMemoryWithMetadata(conv, bot.ID, MemoryInput{Title: "t", Description: "d", Content: "likes tea"})
	if err != nil {
		t.Fatal(err)
	}
	if plain.Disclosure != disclosurePrivate {
		t.Fatalf("default disclosure = %q, want private", plain.Disclosure)
	}

	open, err := s.AddMemoryWithMetadata(conv, bot.ID, MemoryInput{Title: "t", Description: "d", Content: "works at Acme", Disclosure: disclosurePublic})
	if err != nil {
		t.Fatal(err)
	}
	if open.Disclosure != disclosurePublic {
		t.Fatalf("explicit disclosure = %q, want public", open.Disclosure)
	}

	if _, err := s.AddMemoryWithMetadata(conv, bot.ID, MemoryInput{Content: "x", Disclosure: "everyone"}); err == nil {
		t.Fatal("invalid disclosure accepted on save")
	}

	tier := disclosureNegotiable
	patched, err := s.PatchMemory(plain.ID, MemoryPatch{Disclosure: &tier})
	if err != nil {
		t.Fatal(err)
	}
	if patched.Disclosure != disclosureNegotiable {
		t.Fatalf("patched disclosure = %q, want negotiable", patched.Disclosure)
	}
	again, err := s.GetMemory(plain.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.Disclosure != disclosureNegotiable {
		t.Fatalf("stored disclosure = %q, want negotiable", again.Disclosure)
	}

	bad := "everyone"
	if _, err := s.PatchMemory(plain.ID, MemoryPatch{Disclosure: &bad}); err == nil {
		t.Fatal("invalid disclosure accepted on patch")
	}

	ctx := memoryContext([]Memory{again})
	if !strings.Contains(ctx, "disclosure=negotiable") {
		t.Fatalf("memory context missing tier label: %q", ctx)
	}
}

func TestSetMemoryDisclosureTool(t *testing.T) {
	srv, err := NewServer(Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	bot, err := srv.store.CreateBot("bot", "instructions", "model")
	if err != nil {
		t.Fatal(err)
	}
	c, err := srv.store.GetConversation(bot.DMConversationID)
	if err != nil {
		t.Fatal(err)
	}
	m, err := srv.store.AddMemoryWithMetadata(c.ID, bot.ID, MemoryInput{Title: "t", Description: "d", Content: "busy Friday"})
	if err != nil {
		t.Fatal(err)
	}
	var tool *Tool
	for _, candidate := range srv.longTermMemoryTools(c, Run{BotID: bot.ID}) {
		if candidate.Name == "set_memory_disclosure" {
			copied := candidate
			tool = &copied
		}
	}
	if tool == nil {
		t.Fatal("set_memory_disclosure tool missing")
	}
	raw, _ := json.Marshal(map[string]string{"id": m.ID, "disclosure": disclosureNegotiable})
	out, err := tool.Execute(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"disclosure":"negotiable"`) {
		t.Fatalf("tool output missing tier: %s", out)
	}
	raw, _ = json.Marshal(map[string]string{"id": m.ID, "disclosure": "everyone"})
	if _, err := tool.Execute(context.Background(), raw); err == nil {
		t.Fatal("tool accepted invalid tier")
	}
}

func TestDisclosureGuidanceCoversTiers(t *testing.T) {
	for _, want := range []string{"public", "negotiable", "private", "never disclosed", "escalate"} {
		if !strings.Contains(disclosureGuidance, want) {
			t.Fatalf("guidance missing %q", want)
		}
	}
}
