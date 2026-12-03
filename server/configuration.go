package main

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/pkg/errors"
)

// defaultMaxDoneTodos is used when MaxDoneTodosPerChannel is unset or not a positive number.
const defaultMaxDoneTodos = 500

// configuration is the plugin's System Console configuration. Fields are raw because the server
// may hand over settings the admin never saved (absent) or number settings as strings.
type configuration struct {
	NotifyAssignee         *bool           `json:"NotifyAssignee"`
	MaxDoneTodosPerChannel json.RawMessage `json:"MaxDoneTodosPerChannel"`
}

// notifyAssignee defaults to true when the setting was never saved.
func (c *configuration) notifyAssignee() bool {
	return c == nil || c.NotifyAssignee == nil || *c.NotifyAssignee
}

// maxDoneTodos accepts the setting as a JSON number or string; anything else yields the default.
func (c *configuration) maxDoneTodos() int {
	if c == nil || len(c.MaxDoneTodosPerChannel) == 0 {
		return defaultMaxDoneTodos
	}
	raw := strings.Trim(strings.TrimSpace(string(c.MaxDoneTodosPerChannel)), `"`)
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return defaultMaxDoneTodos
	}
	return n
}

// getConfiguration returns the active configuration; never nil.
func (p *Plugin) getConfiguration() *configuration {
	p.configurationLock.RLock()
	defer p.configurationLock.RUnlock()
	if p.configuration == nil {
		return &configuration{}
	}
	return p.configuration
}

// OnConfigurationChange is invoked when configuration changes may have been made.
func (p *Plugin) OnConfigurationChange() error {
	cfg := new(configuration)
	if err := p.API.LoadPluginConfiguration(cfg); err != nil {
		return errors.Wrap(err, "failed to load plugin configuration")
	}
	p.configurationLock.Lock()
	p.configuration = cfg
	p.configurationLock.Unlock()
	return nil
}
