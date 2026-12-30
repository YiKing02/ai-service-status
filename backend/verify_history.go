package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"time"
)

// Fixed timestamps separate migration differences from new production traffic.
func verifyHistoricalSnapshot(path string) error {
	snapshotBytes, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var previous ServiceStatusResponse
	if err := json.Unmarshal(snapshotBytes, &previous); err != nil {
		return err
	}
	config, err := loadRuntimeConfig()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	history, err := NewPostgresHistoryReader(ctx, config.DatabaseURL)
	if err != nil {
		return err
	}
	defer history.Close()
	app := NewApp(config, &MemoryProbeStore{}, history)
	current, err := app.buildStatusPayload(ctx, previous.Data.RefreshedAt)
	if err != nil {
		return err
	}
	byGroup := make(map[string]ServiceStatusPipeline, len(current.Pipelines))
	for _, pipeline := range current.Pipelines {
		byGroup[pipeline.GroupName] = pipeline
	}
	differences := make(map[string][]string)
	for _, original := range previous.Data.Pipelines {
		candidate, exists := byGroup[original.GroupName]
		if !exists {
			return fmt.Errorf("missing preserved pipeline %s", original.GroupName)
		}
		original.ProbeModel = candidate.ProbeModel
		beforeBytes, _ := json.Marshal(original)
		afterBytes, _ := json.Marshal(candidate)
		var beforeFields, afterFields map[string]any
		_ = json.Unmarshal(beforeBytes, &beforeFields)
		_ = json.Unmarshal(afterBytes, &afterFields)
		for field, before := range beforeFields {
			if !reflect.DeepEqual(before, afterFields[field]) {
				differences[original.GroupName] = append(differences[original.GroupName], field)
			}
		}
	}
	encoded, _ := json.Marshal(map[string]any{"timestamp": previous.Data.RefreshedAt, "preserved_pipelines": len(previous.Data.Pipelines), "differences": differences})
	fmt.Println(string(encoded))
	if len(differences) > 0 {
		return fmt.Errorf("historical aggregation differs in %d pipelines", len(differences))
	}
	return nil
}
