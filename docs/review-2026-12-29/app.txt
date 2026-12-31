package app

import (
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func TestReviewDec29UnrelatedLogFile(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logs, 0700); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(logs, "notes.txt")
	if err := os.WriteFile(extra, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	old, writer, prev := slog.Default(), log.Writer(), logger
	defer func() { CloseLogger(); logger = prev; slog.SetDefault(old); log.SetOutput(writer) }()
	InitLogger(dir, false)
	if _, err := os.Stat(extra); os.IsNotExist(err) {
		t.Fatal("logger removed unrelated notes.txt")
	}
}
