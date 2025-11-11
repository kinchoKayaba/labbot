package main

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config はroutes.yamlの構造を表す
type Config struct {
	Links []LinkEntry `yaml:"links"`
}

// LinkEntry はキーワードとURLのマッピング
type LinkEntry struct {
	Keywords []string `yaml:"keywords"`
	URL      string   `yaml:"url"`
	Note     string   `yaml:"note"`
}

// loadRoutes はroutes.yamlを読み込む
// エラー時は起動を中断すべき重要な処理
func loadRoutes(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("failed to read routes file: %w", err)
	}

	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("failed to parse routes YAML: %w", err)
	}

	// バリデーション：最低1つのリンクが必要
	if len(c.Links) == 0 {
		return Config{}, fmt.Errorf("routes.yaml must contain at least one link")
	}

	return c, nil
}


