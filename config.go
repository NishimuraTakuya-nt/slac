package main

import (
	"context"
	"errors"
	"time"

	"github.com/sethvargo/go-envconfig/v2"
)

// config は、slac の設定。すべて環境変数（ふつうは source した .env）から読む。
type config struct {
	SlackAppToken string `env:"SLACK_APP_TOKEN, required"`
	SlackBotToken string `env:"SLACK_BOT_TOKEN, required"`
	OwnerID       string `env:"SLACK_OWNER_ID, required"` // 答える相手

	Claude claudeConfig
}

// claudeConfig は、claude -p の動かし方の設定。どれも書かなければ既定の値になる。
type claudeConfig struct {
	Timeout time.Duration `env:"SLAC_CLAUDE_TIMEOUT, default=10m"` // claude 1回の上限
	// Args は、claude に足す引数（例：--model,opus）。slac が付ける -p などとは別に、その後ろに付ける。
	Args []string `env:"SLAC_CLAUDE_ARGS"`
	// DisallowedTools は、Slack の送るツール（常に拒否する）に足して拒否するツール。
	DisallowedTools []string `env:"SLAC_DISALLOWED_TOOLS"`
}

// loadConfig は、l から設定を読む。main では envconfig.OsLookuper()、テストでは MapLookuper を渡す。
func loadConfig(ctx context.Context, l envconfig.Lookuper) (config, error) {
	var cfg config
	if err := envconfig.ProcessWith(ctx, &envconfig.Config{Target: &cfg, Lookuper: l}); err != nil {
		return config{}, err
	}
	if cfg.Claude.Timeout <= 0 {
		return config{}, errors.New("SLAC_CLAUDE_TIMEOUT must be positive")
	}
	return cfg, nil
}
