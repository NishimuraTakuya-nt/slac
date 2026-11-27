package main

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sethvargo/go-envconfig/v2"
)

// TestLoadConfig は、既定の値、上書き、必須の抜け、おかしな上限を確かめる。環境変数ではなく MapLookuper から読むので、
// テストを動かすシェルの環境変数には左右されない。
func TestLoadConfig(t *testing.T) {
	required := map[string]string{"SLACK_APP_TOKEN": "xapp-1", "SLACK_BOT_TOKEN": "xoxb-1", "SLACK_OWNER_ID": "U1"}
	with := func(extra map[string]string) envconfig.Lookuper {
		m := maps.Clone(required)
		maps.Copy(m, extra)
		return envconfig.MapLookuper(m)
	}

	t.Run("既定の値", func(t *testing.T) {
		cfg, err := loadConfig(t.Context(), with(nil))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.SlackAppToken != "xapp-1" || cfg.SlackBotToken != "xoxb-1" || cfg.OwnerID != "U1" {
			t.Errorf("tokens = %+v", cfg)
		}
		if cfg.Claude.Timeout != 10*time.Minute || cfg.Claude.Args != nil || cfg.Claude.DisallowedTools != nil {
			t.Errorf("claude = %+v, want the defaults", cfg.Claude)
		}
	})

	t.Run("上書き", func(t *testing.T) {
		cfg, err := loadConfig(t.Context(), with(map[string]string{
			"SLAC_CLAUDE_TIMEOUT":   "90s",
			"SLAC_CLAUDE_ARGS":      "--model,opus",
			"SLAC_DISALLOWED_TOOLS": "Bash,Edit",
		}))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Claude.Timeout != 90*time.Second ||
			!slices.Equal(cfg.Claude.Args, []string{"--model", "opus"}) ||
			!slices.Equal(cfg.Claude.DisallowedTools, []string{"Bash", "Edit"}) {
			t.Errorf("claude = %+v", cfg.Claude)
		}
	})

	for _, tt := range []struct{ name, key, value, wantErr string }{
		{name: "必須が空", key: "SLACK_OWNER_ID", value: "", wantErr: "SLACK_OWNER_ID"},
		{name: "上限が読めない", key: "SLAC_CLAUDE_TIMEOUT", value: "abc", wantErr: `Timeout: time: invalid duration "abc"`}, // 読めないときは、環境変数の名前ではなく項目の名前で出る
		{name: "上限が0", key: "SLAC_CLAUDE_TIMEOUT", value: "0s", wantErr: "SLAC_CLAUDE_TIMEOUT"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := maps.Clone(required)
			if tt.value == "" {
				delete(m, tt.key)
			} else {
				m[tt.key] = tt.value
			}
			_, err := loadConfig(t.Context(), envconfig.MapLookuper(m))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("err = %v, want it to mention %s", err, tt.wantErr)
			}
		})
	}
}
