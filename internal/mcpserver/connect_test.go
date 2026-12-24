package mcpserver

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	go_json "github.com/goccy/go-json"
)

func TestConnectClaudeDesktopMergesConfig(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "claude_desktop_config.json")
	existing := `{"mcpServers":{"other":{"command":"other","args":["serve"]}},"theme":"dark"}`
	writeFile(t, path, existing)

	result, err := ConnectClaudeDesktop(path)
	if err != nil {
		t.Fatal(err)
	}
	if result.Target != "claude-desktop" {
		t.Fatalf("target = %q", result.Target)
	}

	// #nosec G304 -- path is created by this test under t.TempDir.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := go_json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	servers := cfg["mcpServers"].(map[string]any)
	if _, ok := servers["other"]; !ok {
		t.Fatal("existing server was not preserved")
	}
	thoop := servers[mcpServerName].(map[string]any)
	if got := thoop["command"]; got != mcpServerName {
		t.Fatalf("command = %v", got)
	}
}

func TestUpsertCodexBlock(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		existing string
		want     []string
		reject   []string
	}{
		{
			name: "replaces existing block and preserves siblings",
			existing: strings.Join([]string{
				`model = "gpt-5"`,
				"",
				"[mcp_servers.other]",
				`command = "other"`,
				`args = ["serve"]`,
				"",
				"[mcp_servers.thoop]",
				`command = "old"`,
				`args = ["old"]`,
				"",
				"[history]",
				`persistence = "save-all"`,
			}, "\n"),
			want: []string{
				"[mcp_servers.other]",
				"[history]",
				`args = ["mcp", "serve"]`,
			},
			reject: []string{`command = "old"`},
		},
		{
			name: "recognizes headers with comments",
			existing: strings.Join([]string{
				"[mcp_servers.thoop] # local",
				`command = "stale"`,
				"",
				"# keep history",
				"[history] # on disk",
				`persistence = "save-all"`,
			}, "\n"),
			want:   []string{"# keep history\n[history] # on disk\npersistence = \"save-all\""},
			reject: []string{"[mcp_servers.thoop] # local", `command = "stale"`},
		},
		{
			name:     "replaces quoted header",
			existing: "[mcp_servers.\"thoop\"]\ncommand = \"quoted\"\n",
			reject:   []string{`"thoop"]`, `command = "quoted"`},
		},
		{
			name:     "creates block in empty file",
			existing: "",
			want:     []string{"[mcp_servers.thoop]", fmt.Sprintf(`command = "%s"`, mcpServerName)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			updated := upsertCodexBlock(tt.existing)
			for _, want := range tt.want {
				if !strings.Contains(updated, want) {
					t.Fatalf("missing %q in:\n%s", want, updated)
				}
			}
			for _, reject := range tt.reject {
				if strings.Contains(updated, reject) {
					t.Fatalf("unexpected %q in:\n%s", reject, updated)
				}
			}
			if count := strings.Count(updated, "[mcp_servers.thoop]"); count != 1 {
				t.Fatalf("thoop block count = %d", count)
			}
		})
	}
}

func TestParseConnectTarget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    ConnectTarget
		wantErr bool
	}{
		{name: "claude aggregate", input: "claude", want: ConnectTargetClaude},
		{name: "trims input", input: " codex-cli ", want: ConnectTargetCodexCLI},
		{name: "rejects unknown", input: "cursor", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ParseConnectTarget(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("target = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestConnectWebReturnsNotImplemented(t *testing.T) {
	t.Parallel()

	_, err := Connect(t.Context(), ConnectTargetWeb)
	if err == nil {
		t.Fatal("expected web not implemented error")
	}
	if !strings.Contains(err.Error(), "not implemented") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCodexConfigPathUsesCodexHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)

	got, err := codexConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "config.toml"); got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}
}

func TestConnectClaudeCodeUsesUserScope(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the claude CLI")
	}

	dir := t.TempDir()
	argsPath := filepath.Join(dir, "args")
	// #nosec G306 -- the fake CLI must be executable.
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho \"$@\" > \"$ARGS_PATH\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARGS_PATH", argsPath)
	t.Setenv("PATH", dir)

	if _, err := ConnectClaudeCode(t.Context()); err != nil {
		t.Fatal(err)
	}
	// #nosec G304 -- path is created by this test under t.TempDir.
	args, err := os.ReadFile(argsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(args), "mcp add-json --scope user thoop {") {
		t.Fatalf("args = %s", args)
	}
}

func writeFile(t *testing.T, path string, contents string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestConnectClaudeCodeWhenAlreadyConnected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the claude CLI")
	}

	dir := t.TempDir()
	// #nosec G306 -- the fake CLI must be executable.
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho 'MCP server thoop already exists in user config'\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	if _, err := ConnectClaudeCode(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestTOMLTableName(t *testing.T) {
	t.Parallel()

	for line, want := range map[string]string{
		`[projects."/w/app/[slug]"]`: "projects./w/app/[slug]",
		`[a."\"]"] # comment`:        `a.\]`,
		`[['a]b']]`:                  "a]b",
	} {
		if got, ok := tomlTableName(line); !ok || got != want {
			t.Errorf("tomlTableName(%s) = %q, %t, want %q", line, got, ok, want)
		}
	}
	for _, line := range []string{`["a"`, `["mcp", "serve"], 1`} {
		if got, ok := tomlTableName(line); ok {
			t.Errorf("tomlTableName(%s) = %q, want no table", line, got)
		}
	}
}
