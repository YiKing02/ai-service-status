package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTruncatedTailKeepsCommittedRowsAndRecoversNextAppend(t *testing.T) {
	directory := t.TempDir()
	store, err := NewJSONLProbeStore(directory)
	if err != nil {
		t.Fatal(err)
	}
	timestamp := time.Date(2026, 10, 13, 9, 0, 0, 0, time.UTC).Unix()
	first := ProbeRecord{GroupName: "gpt-plus", Period: "1h", TestTime: timestamp, Success: true}
	if err := store.Append(first); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "probes-2026-10-13.jsonl")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"group_name":"uncommitted`); err != nil {
		t.Fatal(err)
	}
	file.Close()
	records, err := store.ReadSince(timestamp)
	if err != nil || len(records) != 1 || !records[0].Success {
		t.Fatalf("committed records lost: %+v error=%v", records, err)
	}
	second := first
	second.TestTime += 120
	if err := store.Append(second); err != nil {
		t.Fatal(err)
	}
	records, err = store.ReadSince(timestamp)
	if err != nil || len(records) != 2 || records[0].TestTime != first.TestTime || records[1].TestTime != second.TestTime {
		t.Fatalf("tail recovery failed: %+v error=%v", records, err)
	}
}
