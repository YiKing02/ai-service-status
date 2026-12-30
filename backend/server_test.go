package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPublicRoutesExposeOnlyStatusHealthAndSelectedStaticFiles(t *testing.T) {
	publicDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(publicDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"index.html": "<html>status</html>", "source.tar.gz": "source", "secret.env": "must-not-leak",
		"assets/app.js": "console.log('ok')",
	} {
		path := filepath.Join(publicDir, filepath.FromSlash(name))
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pipeline := PipelineConfig{DisplayName: "gpt-plus", GroupName: "gpt-plus", Kind: "service-line", ProbeModel: "gpt-6.1-sol", BaseURLEnv: "TEST_BASE", KeyEnv: "TEST_KEY"}
	if err := json.Unmarshal([]byte(`{"token_group_names":["Current OpenAI group"]}`), &pipeline); err != nil {
		t.Fatal(err)
	}
	store := &MemoryProbeStore{records: []ProbeRecord{{GroupName: "gpt-plus", ModelName: "gpt-6.1-sol", Period: "1h", TestTime: 1_999_900, Success: true, ResponseMs: 100}}}
	app := NewApp(RuntimeConfig{Pipelines: []PipelineConfig{pipeline}, PublicDir: publicDir}, store, EmptyHistoryReader{})
	app.now = func() time.Time { return time.Unix(2_000_000, 0) }
	server := httptest.NewServer(app.Routes())
	defer server.Close()

	response, err := http.Get(server.URL + "/api/service_status?window=24h")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.Header.Get("X-Service-Status-Cache") != "miss" {
		t.Fatalf("unexpected status response: %d %q", response.StatusCode, response.Header.Get("X-Service-Status-Cache"))
	}
	body := struct {
		Success bool `json:"success"`
		Data    struct {
			Pipelines []ServiceStatusPipeline `json:"pipelines"`
			Targets   []struct {
				TokenGroups []string `json:"token_group_names"`
			} `json:"target_pipelines"`
		} `json:"data"`
	}{}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if !body.Success || body.Data.Pipelines[0].State != "normal" {
		t.Fatalf("unexpected service status body: %+v", body)
	}
	if len(body.Data.Targets) != 1 || len(body.Data.Targets[0].TokenGroups) != 1 || body.Data.Targets[0].TokenGroups[0] != "Current OpenAI group" {
		t.Fatalf("public metadata lost the token group mapping: %+v", body.Data.Targets)
	}

	for path, expected := range map[string]int{
		"/healthz": http.StatusOK, "/": http.StatusOK, "/service-status": http.StatusOK,
		"/assets/app.js": http.StatusOK, "/source.tar.gz": http.StatusOK,
		"/secret.env": http.StatusNotFound, "/config/pipelines.json": http.StatusNotFound,
		"/assets/": http.StatusNotFound,
	} {
		response, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != expected {
			t.Fatalf("%s returned %d, want %d", path, response.StatusCode, expected)
		}
	}
}

func TestValidateExamplePipelineConfig(t *testing.T) {
	configBytes, err := os.ReadFile(filepath.Join("..", "config", "pipelines.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	config := FileConfig{}
	if err := json.Unmarshal(configBytes, &config); err != nil {
		t.Fatal(err)
	}
	if err := validatePipelines(config.Pipelines); err != nil {
		t.Fatal(err)
	}
	if len(config.Pipelines) == 0 {
		t.Fatal("example monitoring configuration is empty")
	}
	for _, pipeline := range config.Pipelines {
		if pipeline.GroupName == "gemini-primary" {
			if pipeline.DisplayName != "Gemini Primary" || pipeline.ProbeModel != "gemini-2.5-flash" ||
				pipeline.BaseURLEnv != "SERVICE_STATUS_PROBE_BASE_URL" ||
				pipeline.KeyEnv != "SERVICE_STATUS_PROBE_GEMINI_API_KEY" {
				t.Fatalf("unexpected gemini-primary configuration: %+v", pipeline)
			}
			return
		}
	}
	t.Fatal("gemini-primary pipeline is missing")
}
