package main

import (
	"log"
	"path/filepath"
	"time"

	"harness/service/api"
	"harness/service/loop"
	"harness/service/tools"
	"harness/service/tui"
	"harness/types"
)

func main() {
	cfg, err := types.LoadConfig(filepath.Join(types.HarnessHome(), "config.toml"))
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	apiObj := api.NewApi(cfg.LlamaServerURL)
	toolsObj := tools.NewTools(cfg.ToolsDir, time.Duration(cfg.ToolTimeoutSeconds)*time.Second)
	loopObj := loop.NewLoop(apiObj, toolsObj, cfg)
	tuiObj := tui.NewTui(loopObj, cfg)

	if err := tuiObj.Start(); err != nil {
		log.Fatalf("tui: %v", err)
	}
}
