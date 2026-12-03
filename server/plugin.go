package main

import (
	"net/http"
	"sync"

	"github.com/gorilla/mux"
	"github.com/mattermost/mattermost/server/public/model"
	"github.com/mattermost/mattermost/server/public/plugin"
	"github.com/mattermost/mattermost/server/public/pluginapi"
	"github.com/pkg/errors"
)

// Plugin implements the interface expected by the Mattermost server.
type Plugin struct {
	plugin.MattermostPlugin

	configurationLock sync.RWMutex
	configuration     *configuration

	botIDLock sync.RWMutex
	botID     string

	store    *Store
	notifier *Notifier
	service  *Service
	router   *mux.Router
}

func (p *Plugin) getBotID() string {
	p.botIDLock.RLock()
	defer p.botIDLock.RUnlock()
	return p.botID
}

// OnActivate creates the bot, the services, the HTTP router and the slash command.
func (p *Plugin) OnActivate() error {
	client := pluginapi.NewClient(p.API, p.Driver)
	botID, err := client.Bot.EnsureBot(&model.Bot{
		Username:    "shared-todo",
		DisplayName: "Shared Todo",
		Description: "Created by the Shared Todo plugin.",
	})
	if err != nil {
		return errors.Wrap(err, "failed to ensure the bot")
	}
	p.botIDLock.Lock()
	p.botID = botID
	p.botIDLock.Unlock()

	p.store = NewStore(p.API)
	p.notifier = NewNotifier(p.API, p.getBotID)
	p.service = NewService(p.API, p.store, p.notifier, p.getConfiguration)
	p.router = newRouter(p.API, p.service, p.store, p.notifier)

	if err := p.API.RegisterCommand(getCommand()); err != nil {
		return errors.Wrap(err, "failed to register the /todo command")
	}
	return nil
}

// ServeHTTP handles the plugin's REST API.
func (p *Plugin) ServeHTTP(_ *plugin.Context, w http.ResponseWriter, r *http.Request) {
	p.router.ServeHTTP(w, r)
}
