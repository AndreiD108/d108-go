package doctor

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/internal/agentprobe"
	"github.com/AndreiD108/d108-go/internal/otelres"
	"github.com/AndreiD108/d108-go/logging"
)

func TestMain(m *testing.M) {
	restore := agentprobe.Off()
	code := m.Run()
	restore()
	os.Exit(code)
}

var id = identity.Identity{Name: "tool", Version: "1.2.3", InstanceID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", PID: 42}

func section(r *Report, name string) map[string]Item {
	for _, s := range r.Sections {
		if s.Name == name {
			m := map[string]Item{}
			for _, it := range s.Items {
				m[it.Key] = it
			}
			return m
		}
	}
	return nil
}

func TestLoggingSectionFollowsTheEnvironment(t *testing.T) {
	t.Setenv("TOOL_LOG_OUTPUT", "stderr")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("TOOL_LOG_LEVEL", "")
	s := section(Build(t.Context(), id), "logging")
	assert.Equal(t, "stderr", s["output"].Value)
	assert.Equal(t, "TOOL_LOG_OUTPUT", s["output"].Source)
	assert.Equal(t, "debug", s["level"].Value)
	assert.Equal(t, "LOG_LEVEL", s["level"].Source)
	assert.NotContains(t, s, "file", "file item with output stderr")
	assert.Contains(t, s["level"].Note, "TOOL_LOG_LEVEL")
}

func TestFileItemNamesTodaysFile(t *testing.T) {
	t.Setenv("TOOL_LOG_OUTPUT", "file")
	dir := t.TempDir()
	t.Setenv("TOOL_STATE_DIR", dir)
	s := section(Build(t.Context(), id), "logging")
	file := s["file"].Value
	assert.True(t, strings.HasPrefix(file, dir), "file %q", file)
	assert.True(t, strings.HasSuffix(file, ".jsonl"), "file %q", file)
	assert.Contains(t, file, "/logs/tool.20")
}

func TestLoggerInContextWins(t *testing.T) {
	t.Setenv("TOOL_LOG_OUTPUT", "stdout")
	dir := t.TempDir()
	log := logging.New(id, logging.Output(logging.OutputFile), logging.Dir(dir), logging.Level(slog.LevelWarn))
	s := section(Build(logging.NewContext(t.Context(), log), id), "logging")
	assert.Equal(t, "file", s["output"].Value)
	assert.Equal(t, "logging.Output option", s["output"].Source)
	assert.Equal(t, "warn", s["level"].Value)
	assert.Equal(t, "logging.Level option", s["level"].Source)
	assert.True(t, strings.HasPrefix(s["file"].Value, dir+"/tool."), "file %+v", s["file"])
}

func TestFallbackIsReported(t *testing.T) {
	file := filepath.Join(t.TempDir(), "notadir")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	log := logging.New(id, logging.Output(logging.OutputFile), logging.Dir(filepath.Join(file, "logs")))
	s := section(Build(logging.NewContext(t.Context(), log), id), "logging")
	assert.Equal(t, "stderr", s["output"].Value)
	assert.True(t, strings.HasPrefix(s["output"].Source, "fallback: cannot open the log file"), "output %+v", s["output"])
}

func TestBadSettingIsAnItem(t *testing.T) {
	t.Setenv("TOOL_LOG_LEVEL", "loud")
	s := section(Build(t.Context(), id), "logging")
	assert.Contains(t, s["error"].Value, "loud")
}

func TestTelemetry(t *testing.T) {
	t.Setenv(otelres.DisabledVar, "true")
	s := section(Build(t.Context(), id), "telemetry")
	assert.Equal(t, "off", s["tracing"].Value)
	assert.Equal(t, otelres.DisabledVar+"=true", s["tracing"].Source)
	t.Setenv(otelres.DisabledVar, "")
	t.Setenv(otelres.EndpointVar, "")
	s = section(Build(t.Context(), id), "telemetry")
	assert.Equal(t, "on", s["tracing"].Value)
	assert.Equal(t, "default http://127.0.0.1:4318", s["tracing"].Source)
	t.Setenv(otelres.EndpointVar, "http://collector:4318")
	s = section(Build(t.Context(), id), "telemetry")
	assert.Equal(t, otelres.EndpointVar+"=http://collector:4318", s["tracing"].Source)
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "http://traces:4318/v1/traces")
	s = section(Build(t.Context(), id), "telemetry")
	assert.Equal(t, "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=http://traces:4318/v1/traces", s["tracing"].Source, "the signal's own variable wins")
}

func TestAddSectionsInOrderAndReplace(t *testing.T) {
	t.Cleanup(func() { added, fns = nil, nil })
	Add("settings", func() []Item { return []Item{{Key: "workers", Value: "4", Source: "default"}} })
	Add("secrets", func() []Item { return []Item{{Key: "token", Value: "stored"}} })
	Add("settings", func() []Item { return []Item{{Key: "workers", Value: "8", Source: "env"}} })
	r := Build(t.Context(), id)
	names := make([]string, len(r.Sections))
	for i, s := range r.Sections {
		names[i] = s.Name
	}
	assert.Equal(t, []string{"program", "logging", "telemetry", "settings", "secrets"}, names)
	assert.Equal(t, "8", section(r, "settings")["workers"].Value, "replaced section")
}

func TestTextAndJSON(t *testing.T) {
	r := &Report{Sections: []Section{
		{Name: "program", Items: []Item{{Key: "name", Value: "tool"}, {Key: "version", Value: "1.2.3", Source: "build"}}},
		{Name: "logging", Items: []Item{{Key: "output", Value: "file", Source: "default", Note: "set LOG_OUTPUT"}}},
	}}
	want := "program\n" +
		"  name     tool\n" +
		"  version  1.2.3  (build)\n" +
		"\n" +
		"logging\n" +
		"  output  file  (default)\n" +
		"          set LOG_OUTPUT\n"
	assert.Equal(t, want, r.Text())
	raw, err := json.Marshal(r)
	require.NoError(t, err)
	wantJSON := `{"program":{"name":{"value":"tool"},"version":{"value":"1.2.3","source":"build"}},` +
		`"logging":{"output":{"value":"file","source":"default","note":"set LOG_OUTPUT"}}}`
	assert.Equal(t, wantJSON, string(raw)) //nolint:testifylint // JSONEq ignores key order, which is the section order here
}
