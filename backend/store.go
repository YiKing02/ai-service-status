package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type ProbeStore interface {
	Append(ProbeRecord) error
	ReadSince(int64) ([]ProbeRecord, error)
}

type JSONLProbeStore struct {
	directory string
	mu        sync.RWMutex
}

func NewJSONLProbeStore(dataDir string) (*JSONLProbeStore, error) {
	cleanDir := filepath.Clean(dataDir)
	if err := os.MkdirAll(cleanDir, 0o750); err != nil {
		return nil, fmt.Errorf("create probe data directory: %w", err)
	}
	return &JSONLProbeStore{directory: cleanDir}, nil
}

func (store *JSONLProbeStore) Append(record ProbeRecord) error {
	encoded, err := json.Marshal(record)
	if err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	file, err := os.OpenFile(filepath.Join(store.directory, "probes-"+time.Unix(record.TestTime, 0).UTC().Format("2006-01-02")+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o640)
	if err != nil {
		return fmt.Errorf("open probe store: %w", err)
	}
	defer file.Close()
	if err := truncateIncompleteProbeTail(file); err != nil {
		return fmt.Errorf("recover incomplete probe append: %w", err)
	}
	encoded = append(encoded, '\n')
	if _, err := file.Write(encoded); err != nil {
		return fmt.Errorf("append probe store: %w", err)
	}
	return file.Sync()
}

// A power loss may leave an unacknowledged fragment after the last complete line.
// Repair only that fragment in this service's own store; committed rows remain.
func truncateIncompleteProbeTail(file *os.File) error {
	metadata, err := file.Stat()
	if err != nil || metadata.Size() == 0 {
		return err
	}
	var lastByte [1]byte
	if _, err := file.ReadAt(lastByte[:], metadata.Size()-1); err != nil {
		return err
	}
	if lastByte[0] == '\n' {
		return nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	reader := bufio.NewReader(file)
	var committedBytes int64
	for {
		line, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		committedBytes += int64(len(line))
	}
	return file.Truncate(committedBytes)
}

func (store *JSONLProbeStore) ReadSince(startTimestamp int64) ([]ProbeRecord, error) {
	store.mu.RLock()
	defer store.mu.RUnlock()
	paths, err := filepath.Glob(filepath.Join(store.directory, "probes-*.jsonl"))
	if err != nil {
		return nil, err
	}
	firstDay := time.Unix(startTimestamp, 0).UTC().Format("2006-01-02")
	records := make([]ProbeRecord, 0)
	for _, path := range paths {
		name := filepath.Base(path)
		if name < "probes-"+firstDay+".jsonl" {
			continue
		}
		selected, err := readProbeFile(path, startTimestamp)
		if err != nil {
			return nil, err
		}
		records = append(records, selected...)
	}
	return records, nil
}

func readProbeFile(path string, startTimestamp int64) ([]ProbeRecord, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return []ProbeRecord{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open probe store: %w", err)
	}
	defer file.Close()
	records := make([]ProbeRecord, 0)
	reader := bufio.NewReader(file)
	lineNumber := 0
	for {
		line, readErr := reader.ReadBytes('\n')
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, fmt.Errorf("read probe store: %w", readErr)
		}
		if len(line) > 1<<20 {
			return nil, errors.New("probe record exceeds size limit")
		}
		lineNumber++
		record := ProbeRecord{}
		if err := json.Unmarshal(line, &record); err != nil {
			return nil, fmt.Errorf("decode probe store line %d: %w", lineNumber, err)
		}
		if record.TestTime >= startTimestamp {
			records = append(records, record)
		}
	}
	return records, nil
}

type MemoryProbeStore struct {
	mu      sync.RWMutex
	records []ProbeRecord
}

func (store *MemoryProbeStore) Append(record ProbeRecord) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.records = append(store.records, record)
	return nil
}

func (store *MemoryProbeStore) ReadSince(startTimestamp int64) ([]ProbeRecord, error) {
	store.mu.RLock()
	defer store.mu.RUnlock()
	records := make([]ProbeRecord, 0, len(store.records))
	for _, record := range store.records {
		if record.TestTime >= startTimestamp {
			records = append(records, record)
		}
	}
	return records, nil
}
