package contracts

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestProgressUpdatedMatchesSpecExample(t *testing.T) {
	line, err := EncodeLine(NewProgressUpdated("one-piece", 25, 2))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(line, []byte("\n")) {
		t.Fatal("TCP messages must end with a newline delimiter")
	}
	if bytes.Count(line, []byte("\n")) != 1 {
		t.Fatal("exactly one newline expected (framing)")
	}
	want := `{"type":"progress_updated","manga_id":"one-piece","chapter":25,"version":2}`
	if got := strings.TrimSpace(string(line)); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestProgressChapterZeroIsKept(t *testing.T) {
	// chapter 0 is valid; a plain int with omitempty would drop it.
	line, _ := EncodeLine(NewProgressUpdated("x", 0, 1))
	if !strings.Contains(string(line), `"chapter":0`) {
		t.Fatalf("chapter 0 was dropped: %s", line)
	}
}

func TestDecodeLine(t *testing.T) {
	var m TCPMessage
	if err := DecodeLine([]byte(`{"type":"auth","token":"abc"}`+"\r\n"), &m); err != nil {
		t.Fatal(err)
	}
	if m.Type != TypeAuth || m.Token != "abc" {
		t.Fatalf("decoded wrong: %+v", m)
	}
	if err := DecodeLine([]byte("\n"), &m); err == nil {
		t.Fatal("empty line must be an error")
	}
	if err := DecodeLine([]byte("{not json}"), &m); err == nil {
		t.Fatal("bad JSON must be an error")
	}
}

func TestUDPNewChapterMatchesSpecExample(t *testing.T) {
	b, _ := json.Marshal(UDPMessage{Type: TypeNewChapter, MangaID: "one-piece", Chapter: 26})
	want := `{"type":"new_chapter","manga_id":"one-piece","chapter":26}`
	if string(b) != want {
		t.Fatalf("got %s want %s", b, want)
	}
}

func TestWSValidateClient(t *testing.T) {
	ok := WSMessage{Type: TypeChat, Room: "general", Text: "Chapter 26 is out!"}
	if err := ok.ValidateClient(); err != nil {
		t.Fatal(err)
	}
	bad := []WSMessage{
		{Type: TypeChat, Room: "", Text: "hi"},
		{Type: TypeChat, Room: "general", Text: "  "},
		{Type: TypeChat, Room: "general", Text: strings.Repeat("a", MaxChatLen+1)},
		{Type: TypeChat, Room: strings.Repeat("r", MaxRoomLen+1), Text: "hi"},
		{Type: TypeJoin},
		{Type: "teleport", Room: "general"},
	}
	for i, m := range bad {
		if m.ValidateClient() == nil {
			t.Errorf("case %d should be rejected: %+v", i, m)
		}
	}
}

func TestValidStatus(t *testing.T) {
	for _, s := range []string{StatusPlanToRead, StatusReading, StatusCompleted} {
		if !ValidStatus(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	if ValidStatus("dropped") || ValidStatus("") {
		t.Error("unknown statuses must be rejected")
	}
}

func TestErrorResponseShape(t *testing.T) {
	b, _ := json.Marshal(NewError(CodeInvalidInput, "chapter out of range"))
	want := `{"error":{"code":"invalid_input","message":"chapter out of range"}}`
	if string(b) != want {
		t.Fatalf("got %s want %s", b, want)
	}
}
