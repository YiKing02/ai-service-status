package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestProbeStoreReadsOnlyRequestedDaysAcrossRestart(t *testing.T) {
	directory := t.TempDir()
	store, err := NewJSONLProbeStore(directory)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 13, 0, 1, 0, 0, time.UTC).Unix()
	for _, timestamp := range []int64{now - 120, now} {
		if err := store.Append(ProbeRecord{TestTime: timestamp, GroupName: "gpt-plus", ModelName: "gpt-6.1-sol", Period: "1h", Success: true}); err != nil {
			t.Fatal(err)
		}
	}
	// A damaged older archive must not take the current monitoring window down.
	if err := os.WriteFile(filepath.Join(directory, "probes-2026-10-01.jsonl"), []byte("bad older archive\n"), 0600); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewJSONLProbeStore(directory)
	if err != nil {
		t.Fatal(err)
	}
	records, err := reopened.ReadSince(now - 86400)
	if err != nil || len(records) != 2 {
		t.Fatalf("restart records=%d error=%v", len(records), err)
	}
	records, err = reopened.ReadSince(now)
	if err != nil || len(records) != 1 || records[0].TestTime != now {
		t.Fatalf("window records=%+v error=%v", records, err)
	}
}
