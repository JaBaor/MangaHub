package api

import (
	"context"
	"path/filepath"
	"testing"

	"mangahub/internal/config"
	"mangahub/internal/contracts"
)

func TestChatHistoryPersistsAcrossDatabaseReopenAndStaysRoomScoped(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "backend.db")
	db, err := OpenDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	users, err := NewUsers(db, &config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := users.Register(ctx, "alice", testPassword); err != nil {
		t.Fatal(err)
	}
	user, err := users.Authenticate(ctx, "alice", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	repository := NewChatRepository(db)
	first := contracts.WSMessage{Type: contracts.TypeChat, Room: "general", User: "alice", Text: "first", TS: 100}
	second := contracts.WSMessage{Type: contracts.TypeChat, Room: "general", User: "alice", Text: "second", TS: 101}
	if err := repository.SaveChat(ctx, user.ID, user.Username, first); err != nil {
		t.Fatal(err)
	}
	if err := repository.SaveChat(ctx, user.ID, user.Username, second); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = OpenDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repository = NewChatRepository(db)
	got, err := repository.ListChat(ctx, "general", maxRoomHistory)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Text != "first" || got[1].Text != "second" || got[0].User != "alice" {
		t.Fatalf("history did not persist in chronological order: %+v", got)
	}
	other, err := repository.ListChat(ctx, "other", maxRoomHistory)
	if err != nil || len(other) != 0 {
		t.Fatalf("room isolation failed: messages=%+v err=%v", other, err)
	}
}
