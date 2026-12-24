package config

import "testing"

func TestNormalizeConfigReplacesUpstreamBrand(t *testing.T) {
	config := &Config{}
	config.App.Name = "Ant Browser"
	config.Update.Repo = "black-ant/Ant-Browser"
	normalizeConfig(config)
	if config.App.Name != DefaultAppName || config.Update.Repo != DefaultUpdateRepo {
		t.Fatalf("name=%q repo=%q", config.App.Name, config.Update.Repo)
	}

	custom := &Config{}
	custom.App.Name = "My Browser"
	custom.Update.Repo = "someone/fork"
	normalizeConfig(custom)
	if custom.App.Name != "My Browser" || custom.Update.Repo != "someone/fork" {
		t.Fatalf("custom values must be kept: name=%q repo=%q", custom.App.Name, custom.Update.Repo)
	}
}
